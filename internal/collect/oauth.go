package collect

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/maltehedderich/mailarkiv/internal/oauth"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

const (
	// oauthSignInLimit is how long a sign-in at the provider may take, and how
	// long its result then waits for the folders to be chosen.
	oauthSignInLimit = 15 * time.Minute
	// renewBefore is how long before its access token ends a session signs in
	// again. It leaves time to finish a large message.
	renewBefore = 5 * time.Minute
	// googleClientSuffix ends every client ID that Google gives out.
	googleClientSuffix = ".apps.googleusercontent.com"
)

var (
	// ErrNoOAuthClient means no administrator has saved a client, or its
	// secret doesn't open with the key.
	ErrNoOAuthClient = errors.New("no OAuth client is set up")
	// ErrOAuthSignInOver means a sign-in at the provider is unknown, was used
	// already, took too long, or belongs to another session.
	ErrOAuthSignInOver = errors.New("the OAuth sign-in is over")
	// ErrNoMailAccess means the person signed in and didn't allow access to
	// the mailbox.
	ErrNoMailAccess = errors.New("the OAuth sign-in gave no access to the mailbox")
)

// OtherAccountError means someone else signed in at the provider than the
// source's own account.
type OtherAccountError struct{ UserName string }

func (e *OtherAccountError) Error() string { return "another account signed in" }

// OAuthClientInput is an OAuth client as an administrator entered it. Nothing
// in it has been checked.
type OAuthClientInput struct {
	ClientID     string
	ClientSecret string
}

// OAuthSourceInput is a new source as an administrator entered it after a
// sign-in at the provider. Nothing in it has been checked.
type OAuthSourceInput struct {
	// SignIn is the OAuthMailbox's.
	SignIn         string
	Name           string
	Folders        []string
	JournalMailbox bool
}

// OAuthMailbox is what a finished sign-in at the provider opened.
type OAuthMailbox struct {
	// Reconnected is the source that was connected again. Nil means that the
	// mailbox is new, and that AddOAuth can save it with the other fields.
	Reconnected *Source
	SignIn      string
	UserName    string
	Folders     []ServerFolder
}

// OAuthClientID returns the saved client's ID, or "" when there is none or
// its secret doesn't open with the key.
func (c *Collector) OAuthClientID(ctx context.Context) (string, error) {
	client, err := c.oauthClient(ctx)
	if errors.Is(err, ErrNoOAuthClient) {
		return "", nil
	}
	return client.ID, err
}

// oauthClient returns the saved client, or ErrNoOAuthClient.
func (c *Collector) oauthClient(ctx context.Context) (oauth.Client, error) {
	var client oauth.Client
	var sealed []byte
	err := c.deps.DB.Reader.QueryRowContext(ctx, "SELECT client_id, sealed_secret FROM oauth_client WHERE provider = ?", WithGoogle.String()).Scan(&client.ID, &sealed)
	if errors.Is(err, sql.ErrNoRows) || err == nil && c.deps.Key == nil {
		return oauth.Client{}, ErrNoOAuthClient
	}
	if err != nil {
		return oauth.Client{}, fmt.Errorf("read the OAuth client: %w", err)
	}
	if client.Secret, err = c.deps.Key.OpenClientSecret(sealed, client.ID); err != nil {
		return oauth.Client{}, ErrNoOAuthClient
	}
	return client, nil
}

// SaveOAuthClient replaces the client that every Google mailbox signs in with.
// It returns an *InvalidFieldsError or ErrNoKey. Those that needed attention
// try again at once, because the old client may have been the reason.
func (c *Collector) SaveOAuthClient(ctx context.Context, in OAuthClientInput) error {
	client := oauth.Client{ID: trimSourceField(in.ClientID), Secret: trimSourceField(in.ClientSecret)}
	var r rules
	r.check(validClientField(client.ID) && strings.HasSuffix(client.ID, googleClientSuffix), "client_id")
	r.check(validClientField(client.Secret), "client_secret")
	if err := r.err(); err != nil {
		return err
	}
	if c.deps.Key == nil {
		return ErrNoKey
	}

	c.manage.Lock()
	defer c.manage.Unlock()
	stopped := map[int64]adminRow{}
	err := sqlitedb.InTx(ctx, c.deps.DB.Writer, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO oauth_client (provider, client_id, sealed_secret) VALUES (?, ?, ?)
ON CONFLICT (provider) DO UPDATE SET client_id = excluded.client_id, sealed_secret = excluded.sealed_secret`,
			WithGoogle.String(), client.ID, c.deps.Key.SealClientSecret(client.Secret, client.ID)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE imap_source SET sign_in_rejected_at = NULL WHERE sign_in = ? AND removed_at IS NULL",
			WithGoogle.String()); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `
SELECT id, paused_at IS NOT NULL, failed_attempts FROM imap_source
WHERE sign_in = ? AND removed_at IS NULL`, WithGoogle.String())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var row adminRow
			if err := rows.Scan(&id, &row.paused, &row.failedAttempts); err != nil {
				return err
			}
			stopped[id] = row
		}
		return rows.Err()
	})
	if err != nil {
		return fmt.Errorf("save the OAuth client: %w", err)
	}
	for id, row := range stopped {
		if !c.hasRunner(id) {
			c.clearUnreadable(id)
			c.syncChanged(id, row)()
		}
	}
	return nil
}

func (c *Collector) hasRunner(id int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, running := c.runners[id]
	return running
}

// validClientField accepts the characters RFC 6749 allows, except the space.
func validClientField(value string) bool {
	return between(len(value), 1, 1024) &&
		!strings.ContainsFunc(value, func(r rune) bool { return r >= utf8.RuneSelf || !unicode.IsGraphic(r) || r == ' ' })
}

// oauthSignIns holds the sign-ins at the provider that aren't saved as sources yet.
// They stay in memory only, so a restart ends them.
type oauthSignIns struct {
	mu       sync.Mutex
	started  map[string]startedSignIn
	finished map[string]finishedSignIn
}

// startedSignIn waits for the browser to come back from the provider.
type startedSignIn struct {
	owner   string
	until   time.Time
	client  oauth.Client
	request oauth.Request
	// sourceID is the source to connect again, or 0 for a new one.
	sourceID int64
}

// finishedSignIn waits for its folders to be chosen.
type finishedSignIn struct {
	owner string
	until time.Time
	grant oauth.Grant
}

func (g *oauthSignIns) start(state string, signIn startedSignIn, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.dropOver(now)
	if g.started == nil {
		g.started = map[string]startedSignIn{}
	}
	g.started[state] = signIn
}

// take returns the sign-in that owner started with state, once.
func (g *oauthSignIns) take(owner, state string, now time.Time) (startedSignIn, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.dropOver(now)
	signIn, ok := g.started[state]
	if !ok || signIn.owner != owner {
		return startedSignIn{}, false
	}
	delete(g.started, state)
	return signIn, true
}

func (g *oauthSignIns) finish(id string, signIn finishedSignIn, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.dropOver(now)
	if g.finished == nil {
		g.finished = map[string]finishedSignIn{}
	}
	g.finished[id] = signIn
}

// find returns owner's finished sign-in, which stays until forget, so an
// administrator can correct what they entered.
func (g *oauthSignIns) find(owner, id string, now time.Time) (oauth.Grant, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.dropOver(now)
	signIn, ok := g.finished[id]
	return signIn.grant, ok && signIn.owner == owner
}

func (g *oauthSignIns) forget(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.finished, id)
}

// dropOver forgets each sign-in whose time is up. The caller holds mu.
func (g *oauthSignIns) dropOver(now time.Time) {
	for state, signIn := range g.started {
		if !now.Before(signIn.until) {
			delete(g.started, state)
		}
	}
	for id, signIn := range g.finished {
		if !now.Before(signIn.until) {
			delete(g.finished, id)
		}
	}
}

// StartOAuth starts a sign-in at Google for owner, the caller's session, and
// returns the page at Google to open, which sends the browser back to
// redirect. sourceID is a source to connect again, or 0 for a new mailbox. It
// returns ErrNoKey, ErrNoOAuthClient, or ErrNotFound.
func (c *Collector) StartOAuth(ctx context.Context, owner, redirect string, sourceID int64) (string, error) {
	if c.deps.Key == nil {
		return "", ErrNoKey
	}
	client, err := c.oauthClient(ctx)
	if err != nil {
		return "", err
	}
	// rand.Text has 26 characters, and a verifier needs at least 43.
	request := oauth.Request{Redirect: redirect, State: rand.Text(), Verifier: rand.Text() + rand.Text()}
	if sourceID != 0 {
		stored, err := c.loadStored(ctx, sourceID)
		if err != nil {
			return "", err
		}
		if stored.box.signIn != WithGoogle {
			return "", ErrNotFound
		}
		request.Account = stored.box.userName
	}
	now := c.deps.Now()
	c.oauthSignIns.start(request.State, startedSignIn{
		owner: owner, until: now.Add(oauthSignInLimit), client: client, request: request, sourceID: sourceID,
	}, now)
	return c.google.AuthorizeURL(client.ID, request), nil
}

// FinishOAuth completes the sign-in that owner started with state, with the
// code the provider sent back. It connects the source again that the sign-in
// was for, or lists a new mailbox's folders for AddOAuth, within the check
// limit. It returns ErrNoKey, ErrOAuthSignInOver, ErrNoMailAccess, an
// *OtherAccountError, a *SourceExistsError, ErrNotFound, or a
// *CheckFailedError. A sign-in can't be finished twice, whatever comes of it.
func (c *Collector) FinishOAuth(ctx context.Context, owner, state, code string) (OAuthMailbox, error) {
	if c.deps.Key == nil {
		return OAuthMailbox{}, ErrNoKey
	}
	started, ok := c.oauthSignIns.take(owner, state, c.deps.Now())
	if !ok {
		return OAuthMailbox{}, ErrOAuthSignInOver
	}
	check, cancel := context.WithTimeout(ctx, c.cfg.check)
	defer cancel()
	grant, err := c.google.Exchange(check, started.client, started.request, code)
	if errors.Is(err, oauth.ErrNoMailAccess) {
		return OAuthMailbox{}, ErrNoMailAccess
	}
	if err != nil {
		return OAuthMailbox{}, checkFailed(classifyOAuth(check, err))
	}
	if started.sourceID != 0 {
		source, err := c.reconnect(ctx, started.sourceID, grant)
		if err != nil {
			return OAuthMailbox{}, err
		}
		return OAuthMailbox{Reconnected: &source}, nil
	}

	box := c.oauthMailbox(grant)
	if err := c.refuseDuplicate(ctx, c.deps.DB.Reader, box.host, strings.ToLower(box.userName)); err != nil {
		return OAuthMailbox{}, err
	}
	folders, err := c.listFolders(check, box)
	if err != nil {
		return OAuthMailbox{}, err
	}
	now := c.deps.Now()
	id := rand.Text()
	c.oauthSignIns.finish(id, finishedSignIn{owner: owner, until: now.Add(oauthSignInLimit), grant: grant}, now)
	return OAuthMailbox{SignIn: id, UserName: grant.Email, Folders: folders}, nil
}

// AddOAuth saves the mailbox of a sign-in that owner finished and starts its
// first sync. It returns an *InvalidFieldsError, ErrNoKey, ErrOAuthSignInOver,
// or a *SourceExistsError.
func (c *Collector) AddOAuth(ctx context.Context, owner string, in OAuthSourceInput) (Source, error) {
	var r rules
	name, ok := parseName(in.Name)
	r.check(ok, "name")
	r.check(validFolders(in.Folders), "folders")
	if err := r.err(); err != nil {
		return Source{}, err
	}
	if c.deps.Key == nil {
		return Source{}, ErrNoKey
	}
	grant, ok := c.oauthSignIns.find(owner, in.SignIn, c.deps.Now())
	if !ok {
		return Source{}, ErrOAuthSignInOver
	}
	box := c.oauthMailbox(grant)
	source, err := c.saveAndStart(ctx, newSource{
		name: name, box: box, userKey: strings.ToLower(box.userName), folders: in.Folders,
		journal: in.JournalMailbox, oauthSubject: grant.Subject,
	})
	if err != nil {
		return Source{}, err
	}
	c.oauthSignIns.forget(in.SignIn)
	return source, nil
}

func (c *Collector) oauthMailbox(grant oauth.Grant) mailbox {
	return mailbox{
		host: c.deps.Google.IMAPHost, port: c.deps.Google.IMAPPort, security: TLS,
		userName: grant.Email, signIn: WithGoogle, refreshToken: grant.Refresh,
	}
}

// reconnect gives a source the access in grant, which must be from the
// source's own account. The account's address may have changed since. It clears
// a rejected sign-in and the unreadable mark, and syncs at once unless the
// source is paused.
func (c *Collector) reconnect(ctx context.Context, id int64, grant oauth.Grant) (Source, error) {
	box := c.oauthMailbox(grant)
	userKey := strings.ToLower(box.userName)
	c.manage.Lock()
	defer c.manage.Unlock()
	var row adminRow
	err := sqlitedb.InTx(ctx, c.deps.DB.Writer, func(tx *sql.Tx) error {
		var subject, storedKey string
		err := tx.QueryRowContext(ctx, `
SELECT oauth_subject, user_key, paused_at IS NOT NULL, failed_attempts
FROM imap_source WHERE id = ? AND sign_in = ? AND removed_at IS NULL`, id, box.signIn.String()).
			Scan(&subject, &storedKey, &row.paused, &row.failedAttempts)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if subject != grant.Subject {
			return &OtherAccountError{UserName: grant.Email}
		}
		// With its old address the source stays, even if another one has the
		// mailbox under the server's other name.
		if userKey != storedKey {
			if err := c.refuseDuplicate(ctx, tx, box.host, userKey); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `
UPDATE imap_source SET user_name = ?, user_key = ?, sealed_password = ?, sign_in_rejected_at = NULL WHERE id = ?`,
			box.userName, userKey, c.seal(box), id)
		return err
	})
	_, other := errors.AsType[*OtherAccountError](err)
	_, exists := errors.AsType[*SourceExistsError](err)
	if other || exists || errors.Is(err, ErrNotFound) {
		return Source{}, err
	}
	if err != nil {
		return Source{}, fmt.Errorf("connect source %d again: %w", id, err)
	}
	c.clearUnreadable(id)
	defer c.syncChanged(id, row)()
	return c.Get(ctx, id)
}

// signIn signs in to box. With OAuth it first gets a new access token,
// which also finds out within one sync that the access was withdrawn.
func (c *Collector) signIn(ctx context.Context, box mailbox) (*session, error) {
	if box.signIn == WithPassword {
		return signIn(ctx, c.cfg, c.deps.Roots, box)
	}
	client, err := c.oauthClient(ctx)
	if errors.Is(err, ErrNoOAuthClient) {
		return nil, errPasswordUnreadable
	}
	if err != nil {
		return nil, catalogFailure(err)
	}
	asked := c.deps.Now()
	access, err := c.google.Refresh(ctx, client, box.refreshToken)
	if err != nil {
		return nil, classifyOAuth(ctx, err)
	}
	withToken := box
	withToken.accessToken = access.Token
	s, err := signIn(ctx, c.cfg, c.deps.Roots, withToken)
	if err != nil {
		return nil, err
	}
	s.renewAt = asked.Add(access.ExpiresIn - min(renewBefore, access.ExpiresIn/2))
	s.signInAgain = func() (*session, error) { return c.signIn(ctx, box) }
	return s, nil
}

// renew replaces the connection of a session whose access token is about to
// end. No folder is open afterwards.
func (c *Collector) renew(s *session) error {
	if s.renewAt.IsZero() || c.deps.Now().Before(s.renewAt) {
		return nil
	}
	// The mail so far is archived, so a failed LOGOUT changes nothing.
	_ = s.logout()
	renewed, err := s.signInAgain()
	if err != nil {
		return err
	}
	renewed.allowed = s.allowed
	*s = *renewed
	return nil
}

// renewIn is renew while folder is open. It opens the folder again, so the
// caller goes on with the UIDs it has. A folder renumbered in between ends the
// sync, and the next one starts the folder over.
func (c *Collector) renewIn(s *session, folder string, uidValidity uint32) error {
	before := s.client
	if err := c.renew(s); err != nil || s.client == before {
		return err
	}
	selected, err := s.examine(folder)
	if err != nil {
		return err
	}
	if selected.UIDValidity != uidValidity {
		return &failure{category: ServerError, err: errors.New("the folder was renumbered during the sync")}
	}
	return nil
}

// tokenRefusedError is the mail server's refusal of an access token. reason is
// the JSON it sends with it.
type tokenRefusedError struct{ reason string }

func (e *tokenRefusedError) Error() string { return "the server refused the access token" }

// xoauth2 is the client side of XOAUTH2, the only mechanism Google documents
// for access tokens. go-sasl doesn't have it.
type xoauth2 struct {
	userName string
	token    string
}

func (x xoauth2) Start() (mechanism string, response []byte, err error) {
	return "XOAUTH2", []byte("user=" + x.userName + "\x01auth=Bearer " + x.token + "\x01\x01"), nil
}

// Next gets a challenge only when the server refused the token. The caller
// closes the connection, so nothing answers it.
func (x xoauth2) Next(challenge []byte) ([]byte, error) {
	return nil, &tokenRefusedError{reason: string(challenge)}
}
