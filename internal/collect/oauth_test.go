package collect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/maltehedderich/mailarkiv/internal/oauth"
	"github.com/maltehedderich/mailarkiv/internal/passwordkey"
	"github.com/maltehedderich/mailarkiv/internal/testkit/googletest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
)

const (
	testClientID     = "1234" + googleClientSuffix
	testClientSecret = "MARKER-SECRET-7d20"
	testRedirect     = "https://mail.example.test/sources/google"
	// testOwner is the session that signs in at Google.
	testOwner = "session-1"
	allMail   = "[Gmail]/Alle Nachrichten"
)

var testAccount = googletest.Account{Subject: "10769150350006150715113082367", Email: testUser}

// oauthFixture is a fixture with Google's stand-ins: the sign-in service and
// testUser's mailbox. The clock moves only when a test moves it.
type oauthFixture struct {
	*fixture
	google    *googletest.Server
	mail      *imaptest.Server
	provider  oauth.Provider
	collector *Collector
	// dailyBytes is the daily limit from the next open on, instead of the
	// production one.
	dailyBytes int64
}

// newOAuthFixture starts a collector with a saved client.
func newOAuthFixture(t *testing.T) *oauthFixture {
	t.Helper()
	o := &oauthFixture{}
	var err error
	o.google, err = googletest.New(googletest.Options{
		ClientID: testClientID, ClientSecret: testClientSecret, Account: testAccount,
		// The fixture's clock exists once the mailbox does.
		Now: func() time.Time { return o.clock.Now() },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := o.google.Close(); err != nil {
			t.Error(err)
		}
	})
	o.mail, err = imaptest.New(imaptest.Options{Security: imaptest.ImplicitTLS, User: testUser, Bearer: o.google.Accepts})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := o.mail.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := o.mail.AddFolder(allMail); err != nil {
		t.Fatal(err)
	}
	o.mail.SetSpecialUse(allMail, imap.MailboxAttrAll)
	o.fixture = newFixture(t, o.mail)

	host, port, err := net.SplitHostPort(o.mail.Addr())
	if err != nil {
		t.Fatal(err)
	}
	o.provider = o.google.Provider()
	o.provider.IMAPHost = host
	if o.provider.IMAPPort, err = strconv.Atoi(port); err != nil {
		t.Fatal(err)
	}
	o.open(t)
	if err := o.collector.SaveOAuthClient(context.Background(), OAuthClientInput{testClientID, testClientSecret}); err != nil {
		t.Fatal(err)
	}
	return o
}

// open starts a collector whose loops wait for the fake clock.
func (o *oauthFixture) open(t *testing.T) {
	t.Helper()
	deps := o.deps()
	deps.Google = o.provider
	cfg := productionConfig()
	cfg.after = o.clock.After
	if o.dailyBytes != 0 {
		cfg.googleDailyBytes = o.dailyBytes
	}
	var err error
	if o.collector, err = open(context.Background(), deps, cfg); err != nil {
		t.Fatal(err)
	}
	o.collector.Start()
	t.Cleanup(o.collector.Stop)
}

// reopen restarts the collector, as a restart of serve does.
func (o *oauthFixture) reopen(t *testing.T) {
	t.Helper()
	o.collector.Stop()
	o.open(t)
}

// signIn goes to Google and back, and returns the state and the code.
func (o *oauthFixture) signIn(t *testing.T, sourceID int64, choice googletest.Choice) (state, code string) {
	t.Helper()
	page, err := o.collector.StartOAuth(context.Background(), testOwner, testRedirect, sourceID)
	if err != nil {
		t.Fatal(err)
	}
	back, err := o.google.SignIn(page, choice)
	if err != nil {
		t.Fatal(err)
	}
	if got := back.Scheme + "://" + back.Host + back.Path; got != testRedirect {
		t.Fatalf("Google sends the browser to %s, want %s", got, testRedirect)
	}
	return back.Query().Get("state"), back.Query().Get("code")
}

// connect signs in at Google and finishes it.
func (o *oauthFixture) connect(t *testing.T, sourceID int64) (OAuthMailbox, error) {
	t.Helper()
	state, code := o.signIn(t, sourceID, googletest.Allow)
	return o.collector.FinishOAuth(context.Background(), testOwner, state, code)
}

// add adds a source for folders and returns its ID.
func (o *oauthFixture) add(t *testing.T, folders ...string) int64 {
	t.Helper()
	mailbox, err := o.connect(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	source, err := o.collector.AddOAuth(context.Background(), testOwner, OAuthSourceInput{
		SignIn: mailbox.SignIn, Name: "Anna", Folders: folders,
	})
	if err != nil {
		t.Fatal(err)
	}
	return source.ID
}

func (o *oauthFixture) addMessages(t *testing.T, folder string, n int) (uids []imap.UID, bodies [][]byte) {
	t.Helper()
	for i := range n {
		body := fmt.Appendf(nil, "Subject: Message %d in %s\r\n\r\nText\r\n", i+1, folder)
		uid, err := o.mail.AddMessage(folder, body, testNow)
		if err != nil {
			t.Fatal(err)
		}
		uids, bodies = append(uids, uid), append(bodies, body)
	}
	return uids, bodies
}

// waitForState waits until no sync runs and the source is in state.
func (o *oauthFixture) waitForState(t *testing.T, id int64, state State) Source {
	t.Helper()
	var source Source
	waitFor(t, "the source to be "+state.String(), func() bool {
		source = o.get(t, o.collector, id)
		return source.State == state
	})
	return source
}

// assertNoSecrets checks that neither the log nor the catalog's files hold a
// code, a token, or the client secret.
func (o *oauthFixture) assertNoSecrets(t *testing.T) {
	t.Helper()
	places := map[string][]byte{"the log": []byte(o.log.String())}
	files, err := filepath.Glob(filepath.Join(o.dataDir, "catalog.db*"))
	if err != nil || len(files) == 0 {
		t.Fatalf("catalog files = %v, %v", files, err)
	}
	for _, file := range files {
		if places[file], err = os.ReadFile(file); err != nil {
			t.Fatal(err)
		}
	}
	for place, content := range places {
		for _, secret := range o.google.Secrets() {
			if bytes.Contains(content, []byte(secret)) {
				t.Errorf("%s holds the secret %q", place, secret)
			}
		}
	}
}

func TestOAuthMailboxSyncs(t *testing.T) {
	o := newOAuthFixture(t)
	_, bodies := o.addMessages(t, allMail, 3)

	mailbox, err := o.connect(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	if mailbox.UserName != testUser || mailbox.Reconnected != nil {
		t.Errorf("mailbox = %+v, want a new one of %s", mailbox, testUser)
	}
	count := func(n int) *int { return &n }
	assertFolders(t, mailbox.Folders, []ServerFolder{
		{Name: "INBOX", Messages: count(0)}, {Name: allMail, Messages: count(3), AllMail: true},
	})
	if sources, err := o.collector.List(context.Background()); err != nil || len(sources) != 0 {
		t.Fatalf("before the folders are chosen, sources = %v, %v, want none", sources, err)
	}

	source, err := o.collector.AddOAuth(context.Background(), testOwner, OAuthSourceInput{
		SignIn: mailbox.SignIn, Name: "Anna", Folders: []string{allMail},
	})
	if err != nil {
		t.Fatal(err)
	}
	if source.SignIn != WithGoogle || source.State != Syncing || source.Host != o.provider.IMAPHost {
		t.Errorf("source = %+v", source)
	}
	source = waitForSuccess(t, o.collector, source.ID, o.clock)
	if source.SignIn != WithGoogle || source.UserName != testUser || source.Collected != 3 {
		t.Errorf("after the sync, source = %+v", source)
	}
	if got, want := o.listed(t), hashesOf(bodies...); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("listed %v, want %v", got, want)
	}

	// The sign-in at Google is used up.
	if _, err := o.collector.AddOAuth(context.Background(), testOwner, OAuthSourceInput{
		SignIn: mailbox.SignIn, Name: "Again", Folders: []string{allMail},
	}); !errors.Is(err, ErrOAuthSignInOver) {
		t.Errorf("a second Add = %v, want ErrOAuthSignInOver", err)
	}

	// The stored access outlives a restart.
	o.clock.Advance(time.Minute)
	o.reopen(t)
	waitForSuccess(t, o.collector, source.ID, o.clock)
	o.assertNoSecrets(t)
	if n := logins(o.mail); n != 0 {
		t.Errorf("%d LOGIN commands, want none", n)
	}
}

// Only the session that started a sign-in can finish it, once, in time.
func TestOAuthSignInFinishesOnce(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name   string
		finish func(o *oauthFixture, state, code string) error
	}{
		{"an unknown state", func(o *oauthFixture, _, code string) error {
			_, err := o.collector.FinishOAuth(ctx, testOwner, "unknown", code)
			return err
		}},
		{"another session", func(o *oauthFixture, state, code string) error {
			_, err := o.collector.FinishOAuth(ctx, "session-2", state, code)
			return err
		}},
		{"a used state", func(o *oauthFixture, state, code string) error {
			if _, err := o.collector.FinishOAuth(ctx, testOwner, state, code); err != nil {
				return err
			}
			_, err := o.collector.FinishOAuth(ctx, testOwner, state, code)
			return err
		}},
		{"after 15 minutes", func(o *oauthFixture, state, code string) error {
			o.clock.Advance(15 * time.Minute)
			_, err := o.collector.FinishOAuth(ctx, testOwner, state, code)
			return err
		}},
		{"adding from another session", func(o *oauthFixture, state, code string) error {
			mailbox, err := o.collector.FinishOAuth(ctx, testOwner, state, code)
			if err != nil {
				return err
			}
			_, err = o.collector.AddOAuth(ctx, "session-2", OAuthSourceInput{SignIn: mailbox.SignIn, Name: "Anna", Folders: []string{"INBOX"}})
			return err
		}},
		{"adding after 15 minutes", func(o *oauthFixture, state, code string) error {
			mailbox, err := o.collector.FinishOAuth(ctx, testOwner, state, code)
			if err != nil {
				return err
			}
			o.clock.Advance(15 * time.Minute)
			_, err = o.collector.AddOAuth(ctx, testOwner, OAuthSourceInput{SignIn: mailbox.SignIn, Name: "Anna", Folders: []string{"INBOX"}})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := newOAuthFixture(t)
			state, code := o.signIn(t, 0, googletest.Allow)

			if err := tt.finish(o, state, code); !errors.Is(err, ErrOAuthSignInOver) {
				t.Fatalf("error = %v, want ErrOAuthSignInOver", err)
			}
			if sources, err := o.collector.List(ctx); err != nil || len(sources) != 0 {
				t.Fatalf("sources = %v, %v, want none", sources, err)
			}
		})
	}
}

// What Add refuses can be corrected without going to Google again.
func TestAddOAuthInput(t *testing.T) {
	o := newOAuthFixture(t)
	mailbox, err := o.connect(t, 0)
	if err != nil {
		t.Fatal(err)
	}

	_, err = o.collector.AddOAuth(context.Background(), testOwner, OAuthSourceInput{SignIn: mailbox.SignIn})
	if invalid, ok := errors.AsType[*InvalidFieldsError](err); !ok || fmt.Sprint(invalid.Fields) != "[name folders]" {
		t.Fatalf("error = %v, want name and folders", err)
	}
	if _, err = o.collector.AddOAuth(context.Background(), testOwner, OAuthSourceInput{
		SignIn: mailbox.SignIn, Name: "Anna", Folders: []string{"INBOX"},
	}); err != nil {
		t.Fatalf("after the correction: %v", err)
	}
}

func TestFinishOAuthRefused(t *testing.T) {
	t.Run("no access to the mailbox", func(t *testing.T) {
		o := newOAuthFixture(t)
		state, code := o.signIn(t, 0, googletest.AllowWithoutMail)
		if _, err := o.collector.FinishOAuth(context.Background(), testOwner, state, code); !errors.Is(err, ErrNoMailAccess) {
			t.Fatalf("error = %v, want ErrNoMailAccess", err)
		}
	})

	t.Run("a mailbox that is a source already", func(t *testing.T) {
		o := newOAuthFixture(t)
		id := o.add(t, "INBOX")
		_, err := o.connect(t, 0)
		if exists, ok := errors.AsType[*SourceExistsError](err); !ok || exists.ID != id {
			t.Fatalf("error = %v, want source %d", err, id)
		}
	})

	t.Run("a wrong client secret", func(t *testing.T) {
		o := newOAuthFixture(t)
		o.google.SetClientSecret("changed")
		_, err := o.connect(t, 0)
		assertCheckFailed(t, err, SignInRejected, "invalid_client: Unauthorized")
	})

	t.Run("the token endpoint is down", func(t *testing.T) {
		o := newOAuthFixture(t)
		o.google.SetDown(http.StatusServiceUnavailable)
		_, err := o.connect(t, 0)
		assertCheckFailed(t, err, ServerError, "")
	})

	t.Run("IMAP is off for the account", func(t *testing.T) {
		o := newOAuthFixture(t)
		const reply = "Your account is not enabled for IMAP use."
		o.mail.SetHook(func(command imaptest.Command) error {
			if command.Name == "AUTHENTICATE" {
				return imaptest.No("ALERT", reply)
			}
			return nil
		})
		_, err := o.connect(t, 0)
		assertCheckFailed(t, err, ServerError, "[ALERT] "+reply)
	})
}

func TestStartOAuthRefused(t *testing.T) {
	ctx := context.Background()

	t.Run("no client", func(t *testing.T) {
		double := newDouble(t, imaptest.ImplicitTLS)
		collector := newFixture(t, double).start(t)
		if id, err := collector.OAuthClientID(ctx); err != nil || id != "" {
			t.Errorf("client ID = %q, %v, want none", id, err)
		}
		if _, err := collector.StartOAuth(ctx, testOwner, testRedirect, 0); !errors.Is(err, ErrNoOAuthClient) {
			t.Fatalf("error = %v, want ErrNoOAuthClient", err)
		}
	})

	t.Run("a source with a password", func(t *testing.T) {
		o := newOAuthFixture(t)
		double := newDouble(t, imaptest.ImplicitTLS)
		if !o.roots.AppendCertsFromPEM(double.CAPEM()) {
			t.Fatal("the double's CA isn't PEM")
		}
		id := addSource(t, o.fixture, o.collector, sourceFor(t, double, "tls", "INBOX"))
		for _, sourceID := range []int64{id, id + 1} {
			if _, err := o.collector.StartOAuth(ctx, testOwner, testRedirect, sourceID); !errors.Is(err, ErrNotFound) {
				t.Errorf("source %d: error = %v, want ErrNotFound", sourceID, err)
			}
		}
	})
}

func TestSaveOAuthClientInput(t *testing.T) {
	o := newOAuthFixture(t)
	tests := []struct {
		name   string
		in     OAuthClientInput
		fields string
	}{
		{"nothing", OAuthClientInput{}, "[client_id client_secret]"},
		{"an ID that isn't Google's", OAuthClientInput{"1234", "secret"}, "[client_id]"},
		{"a secret in two parts", OAuthClientInput{testClientID, "two parts"}, "[client_secret]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := o.collector.SaveOAuthClient(context.Background(), tt.in)
			if invalid, ok := errors.AsType[*InvalidFieldsError](err); !ok || fmt.Sprint(invalid.Fields) != tt.fields {
				t.Fatalf("error = %v, want %s", err, tt.fields)
			}
		})
	}

	padded := OAuthClientInput{ClientID: " 5678" + googleClientSuffix + "\n", ClientSecret: "\tsecret "}
	if err := o.collector.SaveOAuthClient(context.Background(), padded); err != nil {
		t.Fatal(err)
	}
	if id, err := o.collector.OAuthClientID(context.Background()); err != nil || id != "5678"+googleClientSuffix {
		t.Errorf("client ID = %q, %v, want it without the padding", id, err)
	}
}

// Withdrawn access stops the source, and connecting the same account again
// starts it. The account may have a new address by then.
func TestConnectAgain(t *testing.T) {
	o := newOAuthFixture(t)
	id := o.add(t, "INBOX")
	waitForSuccess(t, o.collector, id, o.clock)

	o.google.Withdraw()
	o.clock.WaitForTimers(t, 1)
	o.clock.Advance(successWait)
	source := o.waitForState(t, id, NeedsAttention)
	if source.Failure == nil || source.Failure.Category != SignInRejected ||
		source.Failure.Reply == nil || *source.Failure.Reply != "invalid_grant: Token has been expired or revoked." {
		t.Fatalf("failure = %+v, want sign_in_rejected with Google's reply", source.Failure)
	}

	o.google.SetAccount(googletest.Account{Subject: "2", Email: "ben@example.test"})
	_, err := o.connect(t, id)
	if other, ok := errors.AsType[*OtherAccountError](err); !ok || other.UserName != "ben@example.test" {
		t.Fatalf("another account: error = %v, want OtherAccountError", err)
	}
	if state := o.get(t, o.collector, id).State; state != NeedsAttention {
		t.Fatalf("after another account, the source is %v", state)
	}

	o.google.SetAccount(testAccount)
	mailbox, err := o.connect(t, id)
	if err != nil {
		t.Fatal(err)
	}
	if mailbox.Reconnected == nil || mailbox.Reconnected.ID != id || mailbox.Reconnected.State != Syncing {
		t.Fatalf("reconnected = %+v, want source %d syncing", mailbox.Reconnected, id)
	}
	waitForSuccess(t, o.collector, id, o.clock)
	o.assertNoSecrets(t)
}

func TestConnectAgainWithNewAddress(t *testing.T) {
	o := newOAuthFixture(t)
	id := o.add(t, "INBOX")
	waitForSuccess(t, o.collector, id, o.clock)
	if _, err := o.collector.Pause(context.Background(), id); err != nil {
		t.Fatal(err)
	}

	o.google.SetAccount(googletest.Account{Subject: testAccount.Subject, Email: "Anna.Berg@example.test"})
	mailbox, err := o.connect(t, id)
	if err != nil {
		t.Fatal(err)
	}
	if got := mailbox.Reconnected; got.UserName != "Anna.Berg@example.test" || got.State != Paused {
		t.Errorf("reconnected = %+v, want the new address, still paused", got)
	}
	// The token opens under the new address.
	o.reopen(t)
	if source := o.get(t, o.collector, id); source.State != Paused {
		t.Errorf("after a restart, state = %v, want paused", source.State)
	}
	stored, err := o.collector.loadStored(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stored.open(o.key); err != nil {
		t.Errorf("open the stored token: %v", err)
	}
}

// A refused client stops the source, and a new secret starts it again.
func TestNewClientRestartsSources(t *testing.T) {
	o := newOAuthFixture(t)
	id := o.add(t, "INBOX")
	waitForSuccess(t, o.collector, id, o.clock)

	o.google.SetClientSecret("MARKER-SECRET-new")
	o.clock.WaitForTimers(t, 1)
	o.clock.Advance(successWait)
	source := o.waitForState(t, id, NeedsAttention)
	if source.Failure.Reply == nil || *source.Failure.Reply != "invalid_client: Unauthorized" {
		t.Fatalf("failure = %+v, want Google's reply", source.Failure)
	}

	if err := o.collector.SaveOAuthClient(context.Background(), OAuthClientInput{testClientID, "MARKER-SECRET-new"}); err != nil {
		t.Fatal(err)
	}
	waitForSuccess(t, o.collector, id, o.clock)
}

// Trouble at Google that may pass is retried.
func TestOAuthOutageRetries(t *testing.T) {
	tests := []struct {
		name     string
		start    func(o *oauthFixture)
		category Category
	}{
		{"the token endpoint is down", func(o *oauthFixture) { o.google.SetDown(http.StatusBadGateway) }, ServerError},
		{"too many connections", func(o *oauthFixture) {
			o.mail.SetHook(func(command imaptest.Command) error {
				if command.Name == "AUTHENTICATE" {
					return imaptest.No("ALERT", "Too many simultaneous connections. (Failure)")
				}
				return nil
			})
		}, ServerError},
		{"the token endpoint can't be reached", func(o *oauthFixture) {
			if err := o.google.Close(); err != nil {
				panic(err)
			}
		}, ServerNotReachable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := newOAuthFixture(t)
			id := o.add(t, "INBOX")
			waitForSuccess(t, o.collector, id, o.clock)

			tt.start(o)
			o.clock.WaitForTimers(t, 1)
			o.clock.Advance(successWait)

			source := o.waitForState(t, id, Retrying)
			if source.Failure == nil || source.Failure.Category != tt.category {
				t.Fatalf("failure = %+v, want %v", source.Failure, tt.category)
			}
		})
	}
}

// The mail server refuses the token itself, as Google does when IMAP needs
// another permission.
func TestMailServerRefusesToken(t *testing.T) {
	o := newOAuthFixture(t)
	id := o.add(t, "INBOX")
	waitForSuccess(t, o.collector, id, o.clock)
	o.google.SetAccount(googletest.Account{Subject: testAccount.Subject, Email: "renamed@example.test"})
	if _, err := o.connect(t, id); err != nil {
		t.Fatal(err)
	}

	source := o.waitForState(t, id, NeedsAttention)
	const reply = `{"status":"400","schemes":"Bearer","scope":"https://mail.google.com/"}`
	if source.Failure.Category != SignInRejected || source.Failure.Reply == nil || *source.Failure.Reply != reply {
		t.Fatalf("failure = %+v, want sign_in_rejected with %s", source.Failure, reply)
	}
}

// A sync that outlasts its access token signs in again and goes on. The mail
// server closes a session whose token has ended, as Google does.
func TestSyncOutlastsAccessToken(t *testing.T) {
	o := newOAuthFixture(t)
	uids, first := o.addMessages(t, allMail, 6)
	// UID 2 never comes, so it waits for a retry at the next sync only.
	if err := o.mail.SetFault(allMail, uids[1], imaptest.Fault{Body: imaptest.BodyNil}); err != nil {
		t.Fatal(err)
	}
	_, second := o.addMessages(t, "INBOX", 2)

	var mu sync.Mutex
	signedIn := map[int]time.Time{}
	o.mail.SetHook(func(command imaptest.Command) error {
		mu.Lock()
		defer mu.Unlock()
		if command.Name == "AUTHENTICATE" {
			signedIn[command.Session] = o.clock.Now()
			return nil
		}
		if !o.clock.Now().Before(signedIn[command.Session].Add(googletest.Lifetime)) {
			return imaptest.ErrHangUp
		}
		if command.Name == "UID FETCH" {
			o.clock.Advance(14 * time.Minute)
		}
		return nil
	})
	id := o.add(t, allMail, "INBOX")

	source := waitForSuccess(t, o.collector, id, o.clock)
	want := append(append([][]byte{first[0]}, first[2:]...), second...)
	if got := o.listed(t); fmt.Sprint(got) != fmt.Sprint(hashesOf(want...)) {
		t.Errorf("listed %d messages, want %d once each", len(got), len(want))
	}
	if source.LastSuccess.Archived != len(want) || source.Problems.WaitingForRetry != 1 {
		t.Errorf("success = %+v, problems = %+v, want %d archived and 1 waiting", source.LastSuccess, source.Problems, len(want))
	}
	if n := len(o.logEntries(t, "sync failed")); n != 0 {
		t.Errorf("%d failed syncs: %s", n, o.log.String())
	}
	// One sign-in listed the folders. The sync needed more than one more.
	mu.Lock()
	defer mu.Unlock()
	if len(signedIn) < 3 {
		t.Errorf("%d sign-ins, want the sync to sign in again", len(signedIn))
	}
	for _, uid := range uids {
		if n := o.mail.BodyFetches(allMail, uid); n != 1 {
			t.Errorf("UID %d was fetched %d times, want once", uid, n)
		}
	}
}

// A source that signs in with OAuth has no port, security, or password to
// change. Everything else can change.
func TestEditOAuthSource(t *testing.T) {
	ctx := context.Background()
	o := newOAuthFixture(t)
	id := o.add(t, "INBOX")
	waitForSuccess(t, o.collector, id, o.clock)

	change := MailboxChange{Port: new(int64(143)), Security: new("starttls"), Password: new("secret")}
	_, checkErr := o.collector.CheckSource(ctx, id, change)
	_, editErr := o.collector.Edit(ctx, id, EditInput{MailboxChange: change})
	for _, err := range []error{checkErr, editErr} {
		if invalid, ok := errors.AsType[*InvalidFieldsError](err); !ok || fmt.Sprint(invalid.Fields) != "[port security password]" {
			t.Errorf("error = %v, want port, security, and password", err)
		}
	}

	folders, err := o.collector.CheckSource(ctx, id, MailboxChange{})
	if err != nil || len(folders) != 2 {
		t.Fatalf("CheckSource = %v, %v, want two folders", folders, err)
	}
	edited, err := o.collector.Edit(ctx, id, EditInput{Name: new("Anna Berg"), Folders: &[]string{"INBOX", allMail}})
	if err != nil {
		t.Fatal(err)
	}
	if edited.Name != "Anna Berg" || len(edited.Folders) != 2 || edited.SignIn != WithGoogle {
		t.Errorf("edited = %+v", edited.Source)
	}
	waitForSuccess(t, o.collector, id, o.clock)
}

// With another key, neither the client nor a source opens. Setting up the
// client and connecting again repairs both.
func TestOAuthWithAnotherKey(t *testing.T) {
	ctx := context.Background()
	o := newOAuthFixture(t)
	id := o.add(t, "INBOX")
	waitForSuccess(t, o.collector, id, o.clock)

	o.collector.Stop()
	path := filepath.Join(t.TempDir(), "key")
	if err := passwordkey.Create(path); err != nil {
		t.Fatal(err)
	}
	var err error
	if o.key, err = passwordkey.Load(path); err != nil {
		t.Fatal(err)
	}
	o.open(t)

	if clientID, err := o.collector.OAuthClientID(ctx); err != nil || clientID != "" {
		t.Errorf("client ID = %q, %v, want none", clientID, err)
	}
	source := o.waitForState(t, id, NeedsAttention)
	if source.Failure.Category != PasswordUnreadable {
		t.Errorf("failure = %+v, want password_unreadable", source.Failure)
	}
	_, err = o.collector.CheckSource(ctx, id, MailboxChange{})
	assertCheckFailed(t, err, PasswordUnreadable, "")

	if err := o.collector.SaveOAuthClient(ctx, OAuthClientInput{testClientID, testClientSecret}); err != nil {
		t.Fatal(err)
	}
	if source := o.waitForState(t, id, NeedsAttention); source.Failure.Category != PasswordUnreadable {
		t.Errorf("with the client alone, failure = %+v, want password_unreadable", source.Failure)
	}
	if _, err := o.connect(t, id); err != nil {
		t.Fatal(err)
	}
	waitForSuccess(t, o.collector, id, o.clock)
}

// Removing a source deletes its access and the account's ID, and the mailbox
// can be added again.
func TestRemoveOAuthSource(t *testing.T) {
	o := newOAuthFixture(t)
	id := o.add(t, "INBOX")
	if err := o.collector.Remove(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := o.db.Reader.QueryRow(
		"SELECT COUNT(*) FROM imap_source WHERE sealed_password IS NOT NULL OR oauth_subject IS NOT NULL").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Error("the removed source keeps its access or the account's ID")
	}
	if again := o.add(t, "INBOX"); again == id {
		t.Errorf("the mailbox was added again under the old ID %d", id)
	}
}

func TestOAuthNeedsKey(t *testing.T) {
	ctx := context.Background()
	o := newOAuthFixture(t)
	o.collector.Stop()
	o.key = nil
	o.open(t)

	_, startErr := o.collector.StartOAuth(ctx, testOwner, testRedirect, 0)
	_, finishErr := o.collector.FinishOAuth(ctx, testOwner, "state", "code")
	_, addErr := o.collector.AddOAuth(ctx, testOwner, OAuthSourceInput{Name: "Anna", Folders: []string{"INBOX"}})
	saveErr := o.collector.SaveOAuthClient(ctx, OAuthClientInput{testClientID, testClientSecret})
	for _, err := range []error{startErr, finishErr, addErr, saveErr} {
		if !errors.Is(err, ErrNoKey) {
			t.Errorf("error = %v, want ErrNoKey", err)
		}
	}
	if id, err := o.collector.OAuthClientID(ctx); err != nil || id != "" {
		t.Errorf("client ID = %q, %v, want none", id, err)
	}
	if strings.Contains(o.log.String(), "request failed") {
		t.Error("a missing key was logged as a failure")
	}
}

// useTwoNames restarts the collector with a second name for the mail server.
func (o *oauthFixture) useTwoNames(t *testing.T) {
	t.Helper()
	o.provider.IMAPAlias = "localhost"
	o.reopen(t)
}

func TestSignInToMailboxUnderTheOtherName(t *testing.T) {
	assertExists := func(t *testing.T, err error, id int64) {
		t.Helper()
		if exists, ok := errors.AsType[*SourceExistsError](err); !ok || exists.ID != id {
			t.Errorf("error = %v, want source %d", err, id)
		}
	}

	t.Run("saved before the sign-in", func(t *testing.T) {
		o := newOAuthFixture(t)
		id := insertNamed(t, o.fixture, o.mail, "localhost")
		o.useTwoNames(t)
		_, err := o.connect(t, 0)
		assertExists(t, err, id)
	})

	t.Run("saved during the sign-in", func(t *testing.T) {
		o := newOAuthFixture(t)
		o.useTwoNames(t)
		mailbox, err := o.connect(t, 0)
		if err != nil {
			t.Fatal(err)
		}
		id := insertNamed(t, o.fixture, o.mail, "localhost")
		_, err = o.collector.AddOAuth(context.Background(), testOwner, OAuthSourceInput{
			SignIn: mailbox.SignIn, Name: "Anna", Folders: []string{"INBOX"},
		})
		assertExists(t, err, id)
	})

	t.Run("saved under the account's new address", func(t *testing.T) {
		o := newOAuthFixture(t)
		o.useTwoNames(t)
		id := o.add(t, "INBOX")
		input := sourceFor(t, o.mail, "tls", "INBOX")
		input.Host, input.UserName = "localhost", "berg@example.test"
		other := insertSource(t, o.deps(), input)
		o.google.SetAccount(googletest.Account{Subject: testAccount.Subject, Email: "Berg@example.test"})
		_, err := o.connect(t, id)
		assertExists(t, err, other)
	})
}

// Whoever has a mailbox under both names from an earlier release keeps both.
func TestMailboxUnderBothNamesStays(t *testing.T) {
	ctx := context.Background()
	o := newOAuthFixture(t)
	password := insertNamed(t, o.fixture, o.mail, "localhost")
	google := o.add(t, "INBOX")
	o.useTwoNames(t)

	mailbox, err := o.connect(t, google)
	if err != nil || mailbox.Reconnected == nil || mailbox.Reconnected.ID != google {
		t.Fatalf("Connect again = %+v, %v, want source %d", mailbox.Reconnected, err, google)
	}
	for _, id := range []int64{google, password} {
		if _, err := o.collector.Pause(ctx, id); err != nil {
			t.Errorf("Pause %d: %v", id, err)
		}
		if _, err := o.collector.Edit(ctx, id, EditInput{Name: new("Neu")}); err != nil {
			t.Errorf("Edit %d: %v", id, err)
		}
		if _, err := o.collector.Resume(ctx, id); err != nil {
			t.Errorf("Resume %d: %v", id, err)
		}
	}
	for _, id := range []int64{password, google} {
		if err := o.collector.Remove(ctx, id); err != nil {
			t.Errorf("Remove %d: %v", id, err)
		}
	}
}
