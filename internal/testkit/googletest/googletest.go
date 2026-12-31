// Package googletest stands in for Google's sign-in service in tests: the page
// that asks for consent, the token endpoint, and the check of an access token
// that Google's IMAP server makes. It answers as Google documents it, on plain
// HTTP on 127.0.0.1.
//
// Only tests and the test server under cmd/ import this package.
package googletest

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/oauth"
)

// Lifetime is how long an access token works.
const Lifetime = time.Hour

// Account is a Google Account.
type Account struct {
	Subject string
	Email   string
}

// Options configure a server. ClientID, ClientSecret, and Account are
// required.
type Options struct {
	ClientID     string
	ClientSecret string
	// Account is who signs in on the consent page.
	Account Account
	// Now is the clock access tokens expire by. Nil means time.Now.
	Now func() time.Time
}

// Server is the stand-in. It is safe for concurrent use.
type Server struct {
	origin string
	http   *http.Server
	served chan error
	now    func() time.Time

	closeOnce sync.Once
	closeErr  error

	mu           sync.Mutex
	clientID     string
	clientSecret string
	account      Account
	down         int
	secrets      []string
	codes        map[string]grant
	refresh      map[string]Account
	access       map[string]accessToken
}

// grant is what a code can be exchanged for, once.
type grant struct {
	account   Account
	redirect  string
	challenge string
	scope     string
}

type accessToken struct {
	email   string
	expires time.Time
}

// New starts a server.
func New(options Options) (*Server, error) {
	if options.ClientID == "" || options.ClientSecret == "" || options.Account == (Account{}) {
		return nil, errors.New("googletest: a client and an account are required")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Server{
		origin:       "http://" + listener.Addr().String(),
		served:       make(chan error, 1),
		now:          options.Now,
		clientID:     options.ClientID,
		clientSecret: options.ClientSecret,
		account:      options.Account,
		codes:        map[string]grant{},
		refresh:      map[string]Account{},
		access:       map[string]accessToken{},
	}
	if s.now == nil {
		s.now = time.Now
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /authorize", s.authorize)
	mux.HandleFunc("POST /token", s.token)
	mux.HandleFunc("POST /withdraw", func(w http.ResponseWriter, _ *http.Request) {
		s.Withdraw()
		w.WriteHeader(http.StatusNoContent)
	})
	s.http = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { s.served <- s.http.Serve(listener) }()
	return s, nil
}

// Close stops the server, so a new connection is refused.
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		s.closeErr = s.http.Close()
		if served := <-s.served; !errors.Is(served, http.ErrServerClosed) {
			s.closeErr = errors.Join(s.closeErr, served)
		}
	})
	return s.closeErr
}

// Provider is Google with its sign-in service at the stand-in. Its mail server
// is still Google's.
func (s *Server) Provider() oauth.Provider {
	provider := oauth.Google
	provider.Authorize = s.origin + "/authorize"
	provider.Token = s.origin + "/token"
	return provider
}

// SetAccount changes who signs in on the consent page from now on.
func (s *Server) SetAccount(account Account) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.account = account
}

// SetClientSecret changes the secret the token endpoint takes from now on.
func (s *Server) SetClientSecret(secret string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clientSecret = secret
}

// SetDown makes the token endpoint answer every request with status, which
// isn't an OAuth error. Zero lets it work again.
func (s *Server) SetDown(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = status
}

// Withdraw ends every access granted so far, as a new password at Google does.
func (s *Server) Withdraw() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.refresh)
	clear(s.access)
}

// Accepts reports whether token opens userName's mailbox now, as Google's IMAP
// server decides it.
func (s *Server) Accepts(userName, token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	access, ok := s.access[token]
	return ok && access.email == userName && s.now().Before(access.expires)
}

// Secrets returns the client secret and every code and token given so far, for
// a test that looks for leaks.
func (s *Server) Secrets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{s.clientSecret}, s.secrets...)
}

// give makes a secret for a client and keeps it for Secrets. The caller holds
// mu.
func (s *Server) give(kind string) string {
	secret := kind + "-" + rand.Text()
	s.secrets = append(s.secrets, secret)
	return secret
}

// Choice is what the person picks on the consent page.
type Choice string

const (
	Allow Choice = "Allow"
	// AllowWithoutMail leaves the mailbox permission unticked.
	AllowWithoutMail Choice = "Allow without mail"
	Cancel           Choice = "Cancel"
)

// SignIn answers the consent page at authorizeURL with choice, and returns the
// address Google then sends the browser to.
func (s *Server) SignIn(authorizeURL string, choice Choice) (*url.URL, error) {
	address, err := url.Parse(authorizeURL)
	if err != nil {
		return nil, err
	}
	return s.consent(address.Query(), choice)
}

// consent checks the request as Google does and answers it.
func (s *Server) consent(query url.Values, choice Choice) (*url.URL, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for parameter, want := range map[string]string{
		"client_id": s.clientID, "response_type": "code", "access_type": "offline", "code_challenge_method": "S256",
	} {
		if got := query.Get(parameter); got != want {
			return nil, fmt.Errorf("googletest: %s = %q, want %q", parameter, got, want)
		}
	}
	redirect, err := url.Parse(query.Get("redirect_uri"))
	if err != nil || redirect.Host == "" {
		return nil, fmt.Errorf("googletest: redirect_uri = %q", query.Get("redirect_uri"))
	}
	answer := url.Values{"state": {query.Get("state")}}
	if choice == Cancel {
		answer.Set("error", "access_denied")
	} else {
		scopes := strings.Fields(query.Get("scope"))
		if choice == AllowWithoutMail {
			scopes = slices.DeleteFunc(scopes, func(scope string) bool { return scope == oauth.Google.MailScope })
		}
		code := s.give("code")
		s.codes[code] = grant{
			account: s.account, redirect: query.Get("redirect_uri"),
			challenge: query.Get("code_challenge"), scope: strings.Join(scopes, " "),
		}
		answer.Set("code", code)
		answer.Set("scope", strings.Join(scopes, " "))
	}
	redirect.RawQuery = answer.Encode()
	return redirect, nil
}

var consentPage = template.Must(template.New("consent").Parse(`<!doctype html>
<html lang="en"><title>Example Google sign-in</title>
<h1>{{.Email}} wants to give MailArkiv access</h1>
{{range .Choices}}<p><a href="{{.Address}}">{{.Name}}</a></p>
{{end}}</html>
`))

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	type link struct {
		Name    Choice
		Address string
	}
	s.mu.Lock()
	page := struct {
		Email   string
		Choices []link
	}{Email: s.account.Email}
	s.mu.Unlock()
	for _, choice := range []Choice{Allow, AllowWithoutMail, Cancel} {
		address, err := s.consent(r.URL.Query(), choice)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		page.Choices = append(page.Choices, link{choice, address.String()})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = consentPage.Execute(w, page)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down != 0 {
		http.Error(w, "the token endpoint is down", s.down)
		return
	}
	if r.PostFormValue("client_id") != s.clientID || r.PostFormValue("client_secret") != s.clientSecret {
		refuse(w, http.StatusUnauthorized, "invalid_client", "Unauthorized")
		return
	}
	answer := map[string]any{"token_type": "Bearer", "expires_in": int(Lifetime.Seconds())}
	var account Account
	switch r.PostFormValue("grant_type") {
	case "authorization_code":
		code := r.PostFormValue("code")
		granted, ok := s.codes[code]
		delete(s.codes, code)
		challenge := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		if !ok || granted.redirect != r.PostFormValue("redirect_uri") ||
			granted.challenge != base64.RawURLEncoding.EncodeToString(challenge[:]) {
			refuse(w, http.StatusBadRequest, "invalid_grant", "Malformed auth code.")
			return
		}
		account = granted.account
		refresh := s.give("refresh")
		s.refresh[refresh] = account
		answer["refresh_token"] = refresh
		answer["scope"] = granted.scope
		answer["id_token"] = idToken(s.clientID, account)
	case "refresh_token":
		var ok bool
		if account, ok = s.refresh[r.PostFormValue("refresh_token")]; !ok {
			refuse(w, http.StatusBadRequest, "invalid_grant", "Token has been expired or revoked.")
			return
		}
		answer["scope"] = "openid email " + oauth.Google.MailScope
	default:
		refuse(w, http.StatusBadRequest, "unsupported_grant_type", "Invalid grant_type")
		return
	}
	token := s.give("access")
	s.access[token] = accessToken{email: account.Email, expires: s.now().Add(Lifetime)}
	answer["access_token"] = token
	writeJSON(w, http.StatusOK, answer)
}

// idToken is unsigned, which MailArkiv accepts from the token endpoint only.
func idToken(clientID string, account Account) string {
	encode := func(value any) string {
		body, err := json.Marshal(value)
		if err != nil {
			panic(err)
		}
		return base64.RawURLEncoding.EncodeToString(body)
	}
	return encode(map[string]string{"alg": "none"}) + "." + encode(map[string]any{
		"iss": "https://accounts.google.com", "aud": clientID, "sub": account.Subject,
		"email": account.Email, "email_verified": true,
	}) + ".unsigned"
}

func refuse(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
