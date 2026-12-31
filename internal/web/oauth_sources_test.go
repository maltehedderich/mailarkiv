package web

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"

	"github.com/maltehedderich/mailarkiv/internal/oauth"
	"github.com/maltehedderich/mailarkiv/internal/testkit/googletest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
)

const (
	oauthClientID     = "1234.apps.googleusercontent.com"
	oauthClientSecret = "MARKER-SECRET-7d20"
	oauthClientBody   = `{"client_id":"` + oauthClientID + `","client_secret":"` + oauthClientSecret + `"}`
	googleUser        = "ben@example.test"
	// browserOrigin is the address the browser has the interface open at.
	browserOrigin = "https://mail.example.test"
)

// googleMailbox stands in for Google: its sign-in service and googleUser's
// mailbox.
type googleMailbox struct {
	signIn *googletest.Server
	mail   *imaptest.Server
}

func newGoogleMailbox(t *testing.T) *googleMailbox {
	t.Helper()
	signIn, err := googletest.New(googletest.Options{
		ClientID: oauthClientID, ClientSecret: oauthClientSecret,
		Account: googletest.Account{Subject: "10769150350006150715113082367", Email: googleUser},
	})
	if err != nil {
		t.Fatal(err)
	}
	mail, err := imaptest.New(imaptest.Options{Security: imaptest.ImplicitTLS, User: googleUser, Bearer: signIn.Accepts})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mail.Close(); err != nil {
			t.Error(err)
		}
		if err := signIn.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := mail.AddFolder("[Gmail]/All Mail"); err != nil {
		t.Fatal(err)
	}
	mail.SetSpecialUse("[Gmail]/All Mail", imap.MailboxAttrAll)
	return &googleMailbox{signIn: signIn, mail: mail}
}

// provider is Google with both stand-ins.
func (g *googleMailbox) provider(t *testing.T) oauth.Provider {
	t.Helper()
	provider := g.signIn.Provider()
	host, port, err := net.SplitHostPort(g.mail.Addr())
	if err != nil {
		t.Fatal(err)
	}
	provider.IMAPHost = host
	if provider.IMAPPort, err = strconv.Atoi(port); err != nil {
		t.Fatal(err)
	}
	return provider
}

// finishBody allows the access that Google's page asks for, and returns the
// request the return page then sends.
func (g *googleMailbox) finishBody(t *testing.T, page string) string {
	t.Helper()
	return finishBody(g.returned(t, page, googletest.Allow))
}

// returned answers Google's page and returns the address the browser comes
// back to.
func (g *googleMailbox) returned(t *testing.T, page string, choice googletest.Choice) *url.URL {
	t.Helper()
	back, err := g.signIn.SignIn(page, choice)
	if err != nil {
		t.Fatal(err)
	}
	return back
}

func finishBody(back *url.URL) string {
	return fmt.Sprintf(`{"state":%q,"code":%q}`, back.Query().Get("state"), back.Query().Get("code"))
}

func googleSourceBody(signInID string) string {
	return fmt.Sprintf(`{"sign_in_id":%q,"name":"Ben","folders":["[Gmail]/All Mail"]}`, signInID)
}

// fromBrowser adds the Origin header a browser sends to a request with session.
func fromBrowser(session func(*http.Request)) func(*http.Request) {
	return func(r *http.Request) {
		session(r)
		r.Header.Set("Origin", browserOrigin)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	}
}

// stringField returns the first string named field in body, at any depth.
func stringField(t *testing.T, body, field string) string {
	t.Helper()
	_, rest, found := strings.Cut(body, `"`+field+`":`)
	var value string
	if !found || json.NewDecoder(strings.NewReader(rest)).Decode(&value) != nil || value == "" {
		t.Fatalf("no %s in %s", field, body)
	}
	return value
}

// googleHarness is a signed-in administrator beside Google's stand-ins. ID 1 is
// the first source.
type googleHarness struct {
	*harness
	google  *googleMailbox
	session func(*http.Request)
}

func newGoogleHarness(t *testing.T) *googleHarness {
	t.Helper()
	google := newGoogleMailbox(t)
	h := newHarnessWith(t, routes(), harnessOptions{
		key: true, roots: trusting(t, google.mail), google: google.provider(t), start: true,
	})
	h.createAccount(t, "admin@example.test")
	return &googleHarness{harness: h, google: google, session: fromBrowser(h.signIn(t, "admin@example.test"))}
}

func (g *googleHarness) post(t *testing.T, path, body string) (*http.Response, string) {
	t.Helper()
	return g.send(t, http.MethodPost, "/api/sources/google"+path, strings.NewReader(body), g.session)
}

func (g *googleHarness) saveClient(t *testing.T) {
	t.Helper()
	if response, answer := g.post(t, "/client", oauthClientBody); response.StatusCode != http.StatusOK {
		t.Fatalf("save the client = %d %s", response.StatusCode, answer)
	}
}

// page starts a sign-in and returns Google's page.
func (g *googleHarness) page(t *testing.T, body string) string {
	t.Helper()
	response, answer := g.post(t, "/sign-in", body)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("start a sign-in = %d %s", response.StatusCode, answer)
	}
	return stringField(t, answer, "url")
}

func (g *googleHarness) add(t *testing.T) {
	t.Helper()
	_, answer := g.post(t, "/finish", g.google.finishBody(t, g.page(t, `{}`)))
	response, answer := g.post(t, "", googleSourceBody(stringField(t, answer, "sign_in_id")))
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("add the mailbox = %d %s", response.StatusCode, answer)
	}
	g.waitUntilWaiting(t, g.session, 1)
}

// Contract: the whole way from the client to a source that syncs.
func TestAddGoogleSource(t *testing.T) {
	t.Parallel()
	g := newGoogleHarness(t)

	response, answer := g.do(t, http.MethodGet, "/api/sources/google", g.session)
	assertJSONResponse(t, response, answer, http.StatusOK, `{"client_id":null}`)
	response, answer = g.post(t, "/sign-in", `{}`)
	assertJSONResponse(t, response, answer, http.StatusConflict, `{"error":"no_oauth_client"}`)
	response, answer = g.post(t, "/client", oauthClientBody)
	assertJSONResponse(t, response, answer, http.StatusOK, `{"client_id":"`+oauthClientID+`"}`)
	response, answer = g.do(t, http.MethodGet, "/api/sources/google", g.session)
	assertJSONResponse(t, response, answer, http.StatusOK, `{"client_id":"`+oauthClientID+`"}`)

	back := g.google.returned(t, g.page(t, `{}`), googletest.Allow)
	if got := back.Scheme + "://" + back.Host + back.Path; got != browserOrigin+"/sources/google" {
		t.Errorf("Google sends the browser to %s", got)
	}
	response, answer = g.post(t, "/finish", finishBody(back))
	signInID := stringField(t, answer, "sign_in_id")
	assertJSONResponse(t, response, answer, http.StatusOK, fmt.Sprintf(`{"reconnected":null,"mailbox":{"sign_in_id":%q,"user_name":%q,`+
		`"folders":[{"name":"INBOX","messages":0},{"name":"[Gmail]/All Mail","messages":0,"all_mail":true}]}}`, signInID, googleUser))

	response, answer = g.post(t, "", googleSourceBody(signInID))
	if response.StatusCode != http.StatusCreated || !strings.Contains(answer, `"sign_in":"google"`) ||
		!strings.Contains(answer, `"user_name":"`+googleUser+`"`) {
		t.Fatalf("add = %d %s", response.StatusCode, answer)
	}
	g.waitUntilWaiting(t, g.session, createdID(t, answer))

	response, answer = g.post(t, "/finish", finishBody(back))
	assertJSONResponse(t, response, answer, http.StatusConflict, `{"error":"sign_in_over"}`)
	response, answer = g.post(t, "/finish", g.google.finishBody(t, g.page(t, `{}`)))
	assertJSONResponse(t, response, answer, http.StatusConflict, `{"error":"source_exists","source_id":1}`)
}

// Contract: connecting a source again answers with the source, and only its
// own account can.
func TestReconnectGoogleSource(t *testing.T) {
	t.Parallel()
	g := newGoogleHarness(t)
	g.saveClient(t)
	g.add(t)

	own := googletest.Account{Subject: "10769150350006150715113082367", Email: googleUser}
	g.google.signIn.SetAccount(googletest.Account{Subject: "2", Email: "carla@example.test"})
	response, answer := g.post(t, "/finish", g.google.finishBody(t, g.page(t, `{"source_id":1}`)))
	assertJSONResponse(t, response, answer, http.StatusUnprocessableEntity, `{"error":"other_account","user_name":"carla@example.test"}`)

	g.google.signIn.SetAccount(own)
	page := g.page(t, `{"source_id":1}`)
	if address, err := url.Parse(page); err != nil || address.Query().Get("login_hint") != googleUser {
		t.Errorf("Google's page doesn't suggest the account: %s", page)
	}
	response, answer = g.post(t, "/finish", g.google.finishBody(t, page))
	if response.StatusCode != http.StatusOK || !strings.Contains(answer, `"mailbox":null`) || !strings.Contains(answer, `"reconnected":{"type":"imap","id":1,`) {
		t.Fatalf("connect again = %d %s", response.StatusCode, answer)
	}
}

func TestGoogleSourceErrors(t *testing.T) {
	t.Parallel()
	g := newGoogleHarness(t)
	g.saveClient(t)

	withoutMail := finishBody(g.google.returned(t, g.page(t, `{}`), googletest.AllowWithoutMail))
	badCode := strings.Replace(finishBody(g.google.returned(t, g.page(t, `{}`), googletest.Allow)), "code-", "bad-", 1)
	invalid := func(fields string) string { return `{"error":"invalid_fields","fields":[` + fields + `]}` }
	tests := []struct {
		name, path, body string
		status           int
		want             string
	}{
		{"a client with nothing in it", "/client", `{}`, http.StatusBadRequest, invalid(`"client_id","client_secret"`)},
		{"a client field of the wrong type", "/client", `{"client_id":7,"client_secret":"secret"}`, http.StatusBadRequest, invalid(`"client_id"`)},
		{"an unknown source", "/sign-in", `{"source_id":99}`, http.StatusNotFound, `{"error":"not_found"}`},
		{"a source ID of the wrong type", "/sign-in", `{"source_id":"1"}`, http.StatusBadRequest, invalid(`"source_id"`)},
		{"no state or code", "/finish", `{}`, http.StatusBadRequest, invalid(`"state","code"`)},
		{"an unknown state", "/finish", `{"state":"unknown","code":"code"}`, http.StatusConflict, `{"error":"sign_in_over"}`},
		{"no access to the mailbox", "/finish", withoutMail, http.StatusUnprocessableEntity, `{"error":"no_mail_access"}`},
		{
			"a code Google refuses", "/finish", badCode, http.StatusUnprocessableEntity,
			`{"error":"check_failed","category":"sign_in_rejected","reply":"invalid_grant: Malformed auth code."}`,
		},
		{"an unknown sign-in", "", googleSourceBody("unknown"), http.StatusConflict, `{"error":"sign_in_over"}`},
		{"a source with no name or folder", "", `{"sign_in_id":"unknown"}`, http.StatusBadRequest, invalid(`"name","folders"`)},
		{"an unknown field", "", `{"password":"secret"}`, http.StatusBadRequest, invalid("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response, answer := g.post(t, tt.path, tt.body)
			assertJSONResponse(t, response, answer, tt.status, tt.want)
		})
	}
	if n := g.sourceIDs(t); n != 0 {
		t.Errorf("%d sources were saved, want none", n)
	}
}

// The return address comes from the browser's Origin header, so without one
// there is no address to give Google.
func TestGoogleSignInNeedsOrigin(t *testing.T) {
	t.Parallel()
	g := newGoogleHarness(t)
	g.saveClient(t)
	for _, origin := range []string{"", "null", "mail.example.test", "ftp://mail.example.test"} {
		t.Run(origin, func(t *testing.T) {
			response, answer := g.send(t, http.MethodPost, "/api/sources/google/sign-in", strings.NewReader(`{}`), func(r *http.Request) {
				g.session(r)
				r.Header.Set("Origin", origin)
			})
			assertJSONResponse(t, response, answer, http.StatusBadRequest, `{"error":"invalid_fields","fields":[]}`)
		})
	}
}
