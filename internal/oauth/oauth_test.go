package oauth_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/oauth"
	"github.com/maltehedderich/mailarkiv/internal/testkit/googletest"
)

var (
	client = oauth.Client{ID: "1234.apps.googleusercontent.com", Secret: "MARKER-SECRET-7d20"}
	anna   = googletest.Account{Subject: "10769150350006150715113082367", Email: "anna@example.test"}
	// request is a sign-in's start. Each test may change its copy.
	request = oauth.Request{
		Redirect: "https://mail.example.test/sources/google", State: "state-1", Verifier: strings.Repeat("v", 43),
	}
)

func newGoogle(t *testing.T) (*googletest.Server, *oauth.Service) {
	t.Helper()
	google, err := googletest.New(googletest.Options{ClientID: client.ID, ClientSecret: client.Secret, Account: anna})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := google.Close(); err != nil {
			t.Error(err)
		}
	})
	return google, oauth.New(google.Provider(), nil)
}

// answeredBy is Google with its token endpoint at address.
func answeredBy(address string) oauth.Provider {
	provider := oauth.Google
	provider.Token = address
	return provider
}

func signIn(t *testing.T, google *googletest.Server, service *oauth.Service, choice googletest.Choice) url.Values {
	t.Helper()
	back, err := google.SignIn(service.AuthorizeURL(client.ID, request), choice)
	if err != nil {
		t.Fatal(err)
	}
	return back.Query()
}

func TestAuthorizeURL(t *testing.T) {
	service := oauth.New(oauth.Google, nil)
	withAccount := request
	withAccount.Account = "anna@example.test"

	address, err := url.Parse(service.AuthorizeURL(client.ID, withAccount))
	if err != nil {
		t.Fatal(err)
	}

	if got := address.Scheme + "://" + address.Host + address.Path; got != "https://accounts.google.com/o/oauth2/v2/auth" {
		t.Errorf("the page is at %s", got)
	}
	query := address.Query()
	for name, want := range map[string]string{
		"client_id":             client.ID,
		"redirect_uri":          request.Redirect,
		"response_type":         "code",
		"scope":                 "openid email https://mail.google.com/",
		"state":                 "state-1",
		"access_type":           "offline",
		"prompt":                "consent select_account",
		"login_hint":            "anna@example.test",
		"code_challenge_method": "S256",
	} {
		if got := query.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	for _, secret := range []string{client.Secret, request.Verifier} {
		if strings.Contains(address.String(), secret) {
			t.Errorf("the address holds %q", secret)
		}
	}
	if address, err := url.Parse(service.AuthorizeURL(client.ID, request)); err != nil || address.Query().Has("login_hint") {
		t.Errorf("without an account, login_hint is sent: %v, %v", address, err)
	}
}

func TestExchangeAndRefresh(t *testing.T) {
	google, service := newGoogle(t)
	back := signIn(t, google, service, googletest.Allow)

	grant, err := service.Exchange(context.Background(), client, request, back.Get("code"))
	if err != nil {
		t.Fatal(err)
	}
	if grant.Subject != anna.Subject || grant.Email != anna.Email {
		t.Errorf("signed in as %q, %q", grant.Subject, grant.Email)
	}

	access, err := service.Refresh(context.Background(), client, grant.Refresh)
	if err != nil {
		t.Fatal(err)
	}
	if access.ExpiresIn != time.Hour || !google.Accepts(anna.Email, access.Token) {
		t.Errorf("the access token lasts %v, or isn't accepted", access.ExpiresIn)
	}
}

// A code works once, and only with the redirect address and verifier of the
// sign-in that asked for it.
func TestExchangeRefused(t *testing.T) {
	otherRedirect, otherVerifier := request, request
	otherRedirect.Redirect = "https://other.example.test/sources/google"
	otherVerifier.Verifier = strings.Repeat("w", 43)
	wrongSecret := client
	wrongSecret.Secret = "another"
	tests := []struct {
		name    string
		client  oauth.Client
		request oauth.Request
		used    bool
		code    string
	}{
		{"another redirect address", client, otherRedirect, false, "invalid_grant"},
		{"another verifier", client, otherVerifier, false, "invalid_grant"},
		{"a used code", client, request, true, "invalid_grant"},
		{"a wrong client secret", wrongSecret, request, false, "invalid_client"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			google, service := newGoogle(t)
			code := signIn(t, google, service, googletest.Allow).Get("code")
			if tt.used {
				if _, err := service.Exchange(context.Background(), client, request, code); err != nil {
					t.Fatal(err)
				}
			}

			_, err := service.Exchange(context.Background(), tt.client, tt.request, code)

			refused, ok := errors.AsType[*oauth.RefusedError](err)
			if !ok || refused.Code != tt.code {
				t.Fatalf("error = %v, want a refusal with %s", err, tt.code)
			}
			assertNoSecrets(t, err, code)
		})
	}
}

func assertNoSecrets(t *testing.T, err error, more ...string) {
	t.Helper()
	for _, secret := range append(more, client.Secret, request.Verifier) {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error holds %q: %v", secret, err)
		}
	}
}

func TestExchangeWithoutMailAccess(t *testing.T) {
	google, service := newGoogle(t)
	code := signIn(t, google, service, googletest.AllowWithoutMail).Get("code")

	if _, err := service.Exchange(context.Background(), client, request, code); !errors.Is(err, oauth.ErrNoMailAccess) {
		t.Fatalf("error = %v, want ErrNoMailAccess", err)
	}
}

func TestRefreshAfterAccessEnds(t *testing.T) {
	google, service := newGoogle(t)
	grant, err := service.Exchange(context.Background(), client, request, signIn(t, google, service, googletest.Allow).Get("code"))
	if err != nil {
		t.Fatal(err)
	}
	google.Withdraw()

	_, err = service.Refresh(context.Background(), client, grant.Refresh)

	refused, ok := errors.AsType[*oauth.RefusedError](err)
	if !ok || refused.Error() != "invalid_grant: Token has been expired or revoked." {
		t.Fatalf("error = %v, want Google's refusal", err)
	}
	assertNoSecrets(t, err, grant.Refresh)
}

// Only an OAuth error from Google is a refusal. Anything else may pass, so a
// caller can try again.
func TestAnswersThatMayPass(t *testing.T) {
	const refusal = `{"error":"invalid_grant"}`
	tests := []struct {
		name        string
		status      int
		contentType string
		body        string
	}{
		{"an outage", http.StatusServiceUnavailable, "application/json", refusal},
		{"too many requests", http.StatusTooManyRequests, "application/json", refusal},
		{"a proxy's error page", http.StatusForbidden, "text/html", refusal},
		{"a 400 with no error", http.StatusBadRequest, "application/json", `{}`},
		{"a redirect", http.StatusTemporaryRedirect, "application/json", refusal},
		{"no JSON", http.StatusOK, "text/html", "<html>"},
		{"no access token", http.StatusOK, "application/json", `{"expires_in":3600}`},
		{"no lifetime", http.StatusOK, "application/json", `{"access_token":"MARKER-ACCESS"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests++
				w.Header().Set("Content-Type", tt.contentType)
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			service := oauth.New(answeredBy(server.URL), nil)

			_, err := service.Refresh(context.Background(), client, "MARKER-REFRESH")

			if _, refused := errors.AsType[*oauth.RefusedError](err); err == nil || refused {
				t.Fatalf("error = %v, want one that isn't a refusal", err)
			}
			assertNoSecrets(t, err, "MARKER-REFRESH", "MARKER-ACCESS")
			if requests != 1 {
				t.Errorf("%d requests, want 1", requests)
			}
		})
	}
}

// The ID token must come from Google, for this client, and name an account.
func TestExchangeChecksIDToken(t *testing.T) {
	good := map[string]string{
		"iss": "https://accounts.google.com", "aud": client.ID, "sub": anna.Subject, "email": anna.Email,
	}
	with := func(name, value string) map[string]string {
		claims := map[string]string{name: value}
		for key, old := range good {
			if key != name {
				claims[key] = old
			}
		}
		return claims
	}
	tests := []struct {
		name   string
		claims map[string]string
		ok     bool
	}{
		{"Google's issuer", good, true},
		{"Google's issuer without https", with("iss", "accounts.google.com"), true},
		{"another issuer", with("iss", "https://accounts.example.test"), false},
		{"another client", with("aud", "5678.apps.googleusercontent.com"), false},
		{"no subject", with("sub", ""), false},
		{"no address", with("email", ""), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claims, err := json.Marshal(tt.claims)
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token": "access", "expires_in": 3600, "refresh_token": "refresh",
					"scope": oauth.Google.MailScope, "id_token": "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".x",
				})
			}))
			defer server.Close()
			service := oauth.New(answeredBy(server.URL), nil)

			_, err = service.Exchange(context.Background(), client, request, "code")

			if (err == nil) != tt.ok {
				t.Fatalf("error = %v, want success %t", err, tt.ok)
			}
		})
	}
}
