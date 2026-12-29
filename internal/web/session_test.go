package web

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/identity"
)

const invalidCredentials = `{"error":"invalid_credentials"}`

// Contract: POST /api/session answers 204 and sets the session cookie, and the
// cookie opens GET /api/session.
func TestSignIn(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createHashedAccount(t, "Admin@example.test")

	body := `{"email":"admin@example.test","password":"correct horse battery"}`
	response, read := h.send(t, http.MethodPost, "/api/session", strings.NewReader(body), nil)

	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want 204; body %s", response.StatusCode, read)
	}
	if read != "" {
		t.Errorf("body = %q, want none", read)
	}
	cookies := response.Header.Values("Set-Cookie")
	if len(cookies) != 1 {
		t.Fatalf("Set-Cookie = %q, want one cookie", cookies)
	}
	match := sessionCookie.FindStringSubmatch(cookies[0])
	if match == nil {
		t.Fatalf("Set-Cookie = %q, want __Host-mailarkiv_session=<token>; Path=/; Max-Age=43200; HttpOnly; Secure; SameSite=Strict", cookies[0])
	}

	response, read = h.do(t, http.MethodGet, "/api/session", withSession(match[1]))
	// Search never starts in this harness, which counts as one problem.
	assertJSONResponse(t, response, read, http.StatusOK, `{"problem_count":1,"expires_in":43200}`)
}

// Contract: expires_in is the whole seconds left, rounded down, so the page
// never counts on a session that has already ended.
func TestReadSessionRoundsTheTimeLeftDown(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")

	h.clock.Advance(time.Hour + 500*time.Millisecond)
	response, read := h.do(t, http.MethodGet, "/api/session", session)
	// Search never starts in this harness, which counts as one problem.
	assertJSONResponse(t, response, read, http.StatusOK, `{"problem_count":1,"expires_in":39599}`)

	h.clock.Advance(11*time.Hour - time.Second)
	response, read = h.do(t, http.MethodGet, "/api/session", session)
	assertJSONResponse(t, response, read, http.StatusOK, `{"problem_count":1,"expires_in":0}`)
}

// A wrong password, an unknown address, and a malformed address get the same
// answer, so the answer doesn't reveal which accounts exist.
func TestSignInRefusals(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createHashedAccount(t, "admin@example.test")

	tests := []struct {
		name string
		body string
	}{
		{"wrong password", `{"email":"admin@example.test","password":"wrong horse battery"}`},
		{"unknown address", `{"email":"nobody@example.test","password":"correct horse battery"}`},
		{"malformed address", `{"email":"admin.example.test","password":"correct horse battery"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response, read := h.send(t, http.MethodPost, "/api/session", strings.NewReader(tt.body), nil)

			assertJSONResponse(t, response, read, http.StatusUnauthorized, invalidCredentials)
			if read != invalidCredentials {
				t.Errorf("body = %q, want exactly %q", read, invalidCredentials)
			}
			if cookie := response.Header.Get("Set-Cookie"); cookie != "" {
				t.Errorf("Set-Cookie = %q, want none", cookie)
			}
		})
	}
}

// Hold the real catalog reader so two admitted attempts remain in progress.
// HTTP overload must be an unavailable response, without a session or an
// address block. Releasing an attempt by cancellation restores admission.
func TestSignInOverload(t *testing.T) {
	h := newHarness(t, routes())
	h.db.Reader.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	connection, err := h.db.Reader.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	before := h.db.Reader.Stats().WaitCount
	done := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := h.identity.SignIn(ctx, "admin@example.test", goodPassword)
			done <- err
		}()
	}
	waitFor(t, "two admitted sign-ins waiting on the catalog", func() bool {
		return h.db.Reader.Stats().WaitCount == before+2
	})
	body := `{"email":"other@example.test","password":"correct horse battery"}`
	requestCtx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, h.server.URL+"/api/session", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	response, err := h.server.Client().Do(request)
	if err != nil {
		t.Fatalf("overload did not return promptly: %v", err)
	}
	defer response.Body.Close()
	read, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	assertJSONResponse(t, response, string(read), http.StatusServiceUnavailable, `{"error":"sign_in_unavailable"}`)
	if cookie := response.Header.Get("Set-Cookie"); cookie != "" {
		t.Fatalf("overload set a session cookie: %q", cookie)
	}
	cancel()
	for range 2 {
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("canceled admitted request = %v, want context.Canceled", err)
		}
	}
	if err := connection.Close(); err != nil {
		t.Fatal(err)
	}
	response, result := h.send(t, http.MethodPost, "/api/session", strings.NewReader(body), nil)
	assertJSONResponse(t, response, result, http.StatusUnauthorized, invalidCredentials)
}

// Contract: the request is at most 32 KiB. A body that can't be read as
// credentials answers like wrong credentials and names no address.
func TestSignInBodyLimits(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createHashedAccount(t, "admin@example.test")
	credentials := `{"email":"admin@example.test","password":"correct horse battery"}`
	padTo := func(size int) string {
		return credentials + strings.Repeat(" ", size-len(credentials))
	}

	tests := []struct {
		name   string
		body   string
		status int
	}{
		{"not JSON", `email=admin@example.test&password=correct+horse+battery`, http.StatusUnauthorized},
		{"cut-off JSON", credentials[:len(credentials)-1], http.StatusUnauthorized},
		{"wrong types", `{"email":["admin@example.test"],"password":"correct horse battery"}`, http.StatusUnauthorized},
		{"empty", ``, http.StatusUnauthorized},
		{"correct credentials padded to 32 KiB and 1 byte", padTo(32<<10 + 1), http.StatusUnauthorized},
		{"correct credentials padded to exactly 32 KiB", padTo(32 << 10), http.StatusNoContent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response, read := h.send(t, http.MethodPost, "/api/session", strings.NewReader(tt.body), nil)

			if tt.status == http.StatusNoContent {
				if response.StatusCode != http.StatusNoContent {
					t.Fatalf("status = %d, want 204; body %s", response.StatusCode, read)
				}
				return
			}
			assertJSONResponse(t, response, read, tt.status, invalidCredentials)
		})
	}

	var failures int
	if err := h.db.Reader.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM sign_in_failure").Scan(&failures); err != nil {
		t.Fatal(err)
	}
	if failures != 0 {
		t.Errorf("sign_in_failure has %d rows, want 0: no address was read", failures)
	}
}

// Credentials accepted by the identity module fit the HTTP envelope even
// when JSON escapes each byte. Both creation and replacement remain usable.
func TestSupportedCredentialsSignInOverHTTP(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name     string
		address  string
		password string
	}{
		{"ASCII limits", strings.Repeat("a", 1011) + "@example.test", strings.Repeat("a", 4096)},
		{"JSON escape limits", strings.Repeat("\x01", 1011) + "@example.test", strings.Repeat("\x01", 4096)},
		{"UTF-8 limits", strings.Repeat("ä", 505) + "a@example.test", strings.Repeat("ä", 2048)},
		{"lowercase expands to limit", strings.Repeat("Ⱥ", 337) + "@example.test", strings.Repeat("ä", 2048)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, routes())
			if err := h.identity.CreateAccount(context.Background(), tt.address, tt.password); err != nil {
				t.Fatalf("create supported credentials: %v", err)
			}
			for _, password := range []string{tt.password, strings.Repeat("\x02", 4096)} {
				if password != tt.password {
					if _, err := h.identity.SetPassword(context.Background(), tt.address, password); err != nil {
						t.Fatalf("replace supported password: %v", err)
					}
				}
				body, err := json.Marshal(struct {
					Email    string `json:"email"`
					Password string `json:"password"`
				}{tt.address, password})
				if err != nil {
					t.Fatal(err)
				}
				response, read := h.send(t, http.MethodPost, "/api/session", strings.NewReader(string(body)), nil)
				if response.StatusCode != http.StatusNoContent {
					t.Fatalf("supported credentials: status %d, body %s", response.StatusCode, read)
				}
				if !sessionCookie.MatchString(response.Header.Get("Set-Cookie")) {
					t.Fatal("sign-in did not start a session")
				}
			}
		})
	}
}

// Contract: a failed sign-in or session lookup answers 500. It never answers
// 401, because the credentials or the session may still be valid.
func TestSessionWhenTheCatalogFails(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createHashedAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	if err := h.db.Close(); err != nil {
		t.Fatal(err)
	}

	body := `{"email":"admin@example.test","password":"correct horse battery"}`
	response, read := h.send(t, http.MethodPost, "/api/session", strings.NewReader(body), nil)
	assertJSONResponse(t, response, read, http.StatusInternalServerError, `{"error":"internal_error"}`)

	response, read = h.do(t, http.MethodGet, "/api/session", session)
	assertJSONResponse(t, response, read, http.StatusInternalServerError, `{"error":"internal_error"}`)
}

// answer is what a caller can see of a sign-in attempt.
type answer struct {
	status int
	body   string
	cookie string
}

// A known and an unknown address get byte-identical answers at the first
// failure and when blocked, so the answers don't reveal which accounts exist.
func TestSignInLimitAnswersAlike(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createHashedAccount(t, "admin@example.test")
	const known, unknown = "admin@example.test", "nobody@example.test"

	attempt := func(t *testing.T, address, password string) answer {
		t.Helper()
		body := `{"email":` + quote(address) + `,"password":` + quote(password) + `}`
		response, read := h.send(t, http.MethodPost, "/api/session", strings.NewReader(body), nil)
		return answer{response.StatusCode, read, response.Header.Get("Set-Cookie")}
	}

	var mu sync.Mutex
	firsts := map[string]answer{}
	blocked := map[string]answer{}
	t.Run("attempts", func(t *testing.T) {
		for _, address := range []string{known, unknown} {
			t.Run(address, func(t *testing.T) {
				t.Parallel()
				first := attempt(t, address, "wrong horse battery")
				for i := 2; i <= 10; i++ {
					if got := attempt(t, address, "wrong horse battery"); got.status != http.StatusUnauthorized {
						t.Fatalf("failure %d = %d %s, want 401", i, got.status, got.body)
					}
				}
				refused := attempt(t, address, goodPassword)
				mu.Lock()
				defer mu.Unlock()
				firsts[address], blocked[address] = first, refused
			})
		}
	})
	if t.Failed() {
		return
	}

	if want := (answer{http.StatusUnauthorized, invalidCredentials, ""}); firsts[known] != want || firsts[unknown] != want {
		t.Errorf("first failure: known %+v, unknown %+v, want both %+v", firsts[known], firsts[unknown], want)
	}
	if want := (answer{http.StatusTooManyRequests, `{"error":"sign_in_blocked"}`, ""}); blocked[known] != want || blocked[unknown] != want {
		t.Errorf("blocked: known %+v, unknown %+v, want both %+v", blocked[known], blocked[unknown], want)
	}
}

// Disabling an account ends its open session. After that, the right password
// gets the answers a wrong one gets, up to the block after ten, so a guesser
// learns neither that the account is disabled nor that the password is right.
func TestDisabledAccountAnswersLikeAWrongPassword(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	response, read := h.do(t, http.MethodGet, "/api/session", session)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/session = %d %s, want 200", response.StatusCode, read)
	}

	if err := h.identity.Disable(context.Background(), "admin@example.test"); err != nil {
		t.Fatal(err)
	}

	response, read = h.do(t, http.MethodGet, "/api/session", session)
	assertJSONResponse(t, response, read, http.StatusUnauthorized, `{"error":"no_session"}`)

	attempt := func() answer {
		t.Helper()
		body := `{"email":"admin@example.test","password":` + quote(goodPassword) + `}`
		response, read := h.send(t, http.MethodPost, "/api/session", strings.NewReader(body), nil)
		return answer{response.StatusCode, read, response.Header.Get("Set-Cookie")}
	}
	for i := 1; i <= 10; i++ {
		if got, want := attempt(), (answer{http.StatusUnauthorized, invalidCredentials, ""}); got != want {
			t.Fatalf("sign-in %d = %+v, want %+v", i, got, want)
		}
	}
	if got, want := attempt(), (answer{http.StatusTooManyRequests, `{"error":"sign_in_blocked"}`, ""}); got != want {
		t.Errorf("sign-in 11 = %+v, want %+v", got, want)
	}
}

// Sign-out ends this session and no other, deletes its row, and clears the
// cookie.
func TestSignOut(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	token := h.signInToken(t, "admin@example.test")
	other := h.signIn(t, "admin@example.test")

	response, body := h.do(t, http.MethodDelete, "/api/session", withSession(token))

	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d %q, want 204", response.StatusCode, body)
	}
	if body != "" {
		t.Errorf("body = %q, want none", body)
	}
	const cleared = "__Host-mailarkiv_session=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Strict"
	if cookies := response.Header.Values("Set-Cookie"); len(cookies) != 1 || cookies[0] != cleared {
		t.Errorf("Set-Cookie = %q, want %q", cookies, cleared)
	}

	tokenHash := sha256.Sum256([]byte(token))
	var rows int
	if err := h.db.Reader.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM session WHERE token_hash = ?", tokenHash[:]).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Errorf("session rows for the token = %d, want 0", rows)
	}

	response, body = h.do(t, http.MethodGet, "/api/session", withSession(token))
	assertJSONResponse(t, response, body, http.StatusUnauthorized, `{"error":"no_session"}`)
	response, body = h.do(t, http.MethodGet, "/api/session", other)
	// Search never starts in this harness, which counts as one problem.
	assertJSONResponse(t, response, body, http.StatusOK, `{"problem_count":1,"expires_in":43200}`)
}

// Contract: while a provider is connected, both answers of GET /api/session say
// what the sign-in page may offer.
func TestSessionNamesTheWaysToSignIn(t *testing.T) {
	t.Parallel()
	offer := ProviderOffer{
		Name:      `Zoë's "ID" <Access>`,
		StartURL:  "https://archive.example.test/api/oidc/start",
		Automatic: true,
	}
	const provider = `{"name":"Zoë's \"ID\" <Access>","start_url":"https://archive.example.test/api/oidc/start","automatic":true}`

	for _, tt := range []struct {
		name      string
		passwords bool
		offered   bool
		want      string
	}{
		{"the provider alone", false, true, `{"passwords":false,"provider":` + provider + `}`},
		{"the provider and passwords", true, true, `{"passwords":true,"provider":` + provider + `}`},
		{"a provider that can't be used", false, false, `{"passwords":false,"provider":null}`},
		{"passwords beside a provider that can't be used", true, false, `{"passwords":true,"provider":null}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newProviderHarness(t, &ProviderSignIn{
				Passwords: tt.passwords,
				Offer:     func() (ProviderOffer, bool) { return offer, tt.offered },
			})
			h.createAccount(t, "admin@example.test")
			token, err := h.identity.LinkAndSignIn(t.Context(), identity.ProviderIdentity{Issuer: "https://provider.example.test", Subject: "1"}, "admin@example.test")
			if err != nil {
				t.Fatal(err)
			}

			response, body := h.do(t, http.MethodGet, "/api/session", nil)
			assertJSONResponse(t, response, body, http.StatusUnauthorized, `{"error":"no_session","sign_in":`+tt.want+`}`)
			response, body = h.do(t, http.MethodGet, "/api/session", withSession("unknown"))
			assertJSONResponse(t, response, body, http.StatusUnauthorized, `{"error":"no_session","sign_in":`+tt.want+`}`)
			response, body = h.do(t, http.MethodGet, "/api/session", withSession(token))
			// Search never starts in this harness, which counts as one problem.
			assertJSONResponse(t, response, body, http.StatusOK, `{"problem_count":1,"expires_in":43200,"sign_in":`+tt.want+`}`)

			// Only this address says so.
			response, body = h.do(t, http.MethodGet, "/api/messages", nil)
			assertJSONResponse(t, response, body, http.StatusUnauthorized, noSession)
		})
	}
}

// unreadBody records whether anything read it.
type unreadBody struct{ read bool }

func (b *unreadBody) Read([]byte) (int, error) {
	b.read = true
	return 0, io.EOF
}

// With passwords off, the server refuses every one, not only the page. The
// answer is the same whatever was sent, so it tells nothing about an account,
// and nobody can block an address that only the provider opens.
func TestPasswordsAreRefusedWhileTheyAreOff(t *testing.T) {
	t.Parallel()
	const passwordsOff = `{"error":"password_sign_in_off"}`

	for _, tt := range []struct {
		name    string
		offered bool
	}{
		{"beside a provider", true},
		{"while the provider can't be used", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newProviderHarness(t, &ProviderSignIn{
				Offer: func() (ProviderOffer, bool) { return ProviderOffer{Name: "Example ID"}, tt.offered },
			})
			h.createAccount(t, "admin@example.test")

			for name, body := range map[string]string{
				"the right password": `{"email":"admin@example.test","password":` + quote(goodPassword) + `}`,
				"a wrong password":   `{"email":"admin@example.test","password":"wrong horse battery"}`,
				"an unknown address": `{"email":"nobody@example.test","password":` + quote(goodPassword) + `}`,
				"not JSON":           `email=admin@example.test`,
				"nothing":            ``,
			} {
				response, read := h.send(t, http.MethodPost, "/api/session", strings.NewReader(body), nil)
				got := answer{response.StatusCode, read, response.Header.Get("Set-Cookie")}
				if want := (answer{http.StatusForbidden, passwordsOff, ""}); got != want {
					t.Errorf("%s = %+v, want %+v", name, got, want)
				}
			}

			body := &unreadBody{}
			recorder := httptest.NewRecorder()
			h.server.Config.Handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/session", body))
			if recorder.Code != http.StatusForbidden || body.read {
				t.Errorf("status = %d with the body read %t, want 403 and false", recorder.Code, body.read)
			}

			for _, table := range []string{"session", "sign_in_failure"} {
				if rows := h.rowCount(t, "SELECT COUNT(*) FROM "+table); rows != 0 {
					t.Errorf("%s has %d rows, want 0", table, rows)
				}
			}
		})
	}
}

// Turned on beside a provider, passwords work as they do without one.
func TestPasswordsWorkBesideAProviderWhenTheyAreOn(t *testing.T) {
	t.Parallel()
	for _, offered := range []bool{true, false} {
		h := newProviderHarness(t, &ProviderSignIn{
			Passwords: true,
			Offer:     func() (ProviderOffer, bool) { return ProviderOffer{Name: "Example ID"}, offered },
		})
		h.createAccount(t, "admin@example.test")

		body := `{"email":"admin@example.test","password":"wrong horse battery"}`
		response, read := h.send(t, http.MethodPost, "/api/session", strings.NewReader(body), nil)
		assertJSONResponse(t, response, read, http.StatusUnauthorized, invalidCredentials)
		if rows := h.rowCount(t, "SELECT COUNT(*) FROM sign_in_failure"); rows != 1 {
			t.Errorf("sign_in_failure has %d rows after a wrong password, want 1", rows)
		}

		response, read = h.do(t, http.MethodGet, "/api/messages", h.signIn(t, "admin@example.test"))
		if response.StatusCode != http.StatusOK {
			t.Errorf("GET /api/messages after the right password = %d %s, want 200", response.StatusCode, read)
		}
	}
}

// Without a provider, both answers are byte for byte what they were before
// there was one to connect.
func TestSessionWithoutAProviderSaysNothingMore(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")

	if response, body := h.do(t, http.MethodGet, "/api/session", nil); response.StatusCode != http.StatusUnauthorized || body != noSession {
		t.Errorf("without a session = %d %q, want 401 %q", response.StatusCode, body, noSession)
	}
	const want = `{"problem_count":1,"expires_in":43200}`
	if response, body := h.do(t, http.MethodGet, "/api/session", session); response.StatusCode != http.StatusOK || body != want {
		t.Errorf("with a session = %d %q, want 200 %q", response.StatusCode, body, want)
	}
}
