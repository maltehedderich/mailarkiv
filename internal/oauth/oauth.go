// Package oauth signs people in to a mail provider with the administrator's own
// OAuth client, and turns the refresh token the provider gives into access
// tokens. Google is the only provider so far. It stores nothing, and imports no
// other module.
package oauth

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	requestTimeout = 30 * time.Second
	maxAnswer      = 1 << 20
)

// Provider is a mail provider that people sign in to with OAuth.
type Provider struct {
	Authorize string
	Token     string
	Issuer    string
	// MailScope is the access that the provider's IMAP server takes.
	MailScope string
	IMAPHost  string
	// IMAPAlias is another name for the server at IMAPHost, which a mailbox
	// that signs in with a password can have.
	IMAPAlias string
	IMAPPort  int
}

// HasIMAPServer reports whether host is a name of the provider's IMAP server.
func (p Provider) HasIMAPServer(host string) bool {
	return host == p.IMAPHost || host == p.IMAPAlias
}

// Google's IMAP server takes only a scope that also allows changing and
// sending mail, which MailArkiv never does.
var Google = Provider{
	Authorize: "https://accounts.google.com/o/oauth2/v2/auth",
	Token:     "https://oauth2.googleapis.com/token",
	Issuer:    "https://accounts.google.com",
	MailScope: "https://mail.google.com/",
	IMAPHost:  "imap.gmail.com",
	IMAPAlias: "imap.googlemail.com",
	IMAPPort:  993,
}

// Client is the OAuth client an administrator created at the provider.
type Client struct {
	ID     string
	Secret string
}

// Request is one sign-in as the provider's page sees it.
type Request struct {
	// Redirect is where the provider sends the browser. It must be registered
	// for the client exactly as it is here.
	Redirect string
	// State comes back with the browser.
	State string
	// Verifier is the PKCE secret, which only the code's exchange reveals.
	Verifier string
	// Account is the address to suggest, or empty.
	Account string
}

// Access is a token that signs in to the mailbox until it expires.
type Access struct {
	Token     string
	ExpiresIn time.Duration
}

// Grant is what a completed sign-in gives.
type Grant struct {
	// Refresh gets a new access token until the access is withdrawn.
	Refresh string
	// Subject identifies the account for good. Its address can change.
	Subject string
	Email   string
}

// ErrNoMailAccess means the person signed in and left the mailbox permission
// unticked on the provider's page.
var ErrNoMailAccess = errors.New("the provider granted no access to the mailbox")

// RefusedError is the provider's refusal of a code, a refresh token, or the client.
// Asking again gets the same answer until someone acts.
type RefusedError struct {
	// Code is OAuth's error code, such as invalid_grant.
	Code string
	// Description is the provider's own text, which may be empty.
	Description string
}

func (e *RefusedError) Error() string {
	if e.Description == "" {
		return e.Code
	}
	return e.Code + ": " + e.Description
}

// Service talks to a provider's sign-in service. It is safe for concurrent use.
type Service struct {
	provider Provider
	http     *http.Client
}

// New returns the service of provider. roots nil means the system's trusted
// certificates.
func New(provider Provider, roots *x509.CertPool) *Service {
	return &Service{
		provider: provider,
		http: &http.Client{
			Timeout: requestTimeout,
			Transport: &http.Transport{
				Proxy:               http.ProxyFromEnvironment,
				TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
				TLSHandshakeTimeout: 10 * time.Second,
				// Requests are minutes apart, so a kept connection would mostly
				// be one the provider has closed.
				DisableKeepAlives: true,
			},
			// A redirect would carry the client secret to another address.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// AuthorizeURL is the provider's page that asks for access to a mailbox. It
// always asks for consent, because Google otherwise leaves out the refresh
// token when the account has granted access before.
func (s *Service) AuthorizeURL(clientID string, request Request) string {
	challenge := sha256.Sum256([]byte(request.Verifier))
	query := url.Values{
		"client_id":     {clientID},
		"redirect_uri":  {request.Redirect},
		"response_type": {"code"},
		// openid and email name the account, so a later sign-in can be compared
		// with it.
		"scope":                 {"openid email " + s.provider.MailScope},
		"state":                 {request.State},
		"access_type":           {"offline"},
		"prompt":                {"consent select_account"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	if request.Account != "" {
		query.Set("login_hint", request.Account)
	}
	return s.provider.Authorize + "?" + query.Encode()
}

// Exchange turns the code that came back with the browser into a grant. It
// returns ErrNoMailAccess, or a *RefusedError.
func (s *Service) Exchange(ctx context.Context, client Client, request Request, code string) (Grant, error) {
	answer, err := s.ask(ctx, client, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {request.Redirect},
		"code_verifier": {request.Verifier},
	})
	if err != nil {
		return Grant{}, fmt.Errorf("exchange the code: %w", err)
	}
	if !slices.Contains(strings.Fields(answer.Scope), s.provider.MailScope) {
		return Grant{}, ErrNoMailAccess
	}
	if answer.RefreshToken == "" {
		return Grant{}, errors.New("exchange the code: the provider sent no refresh token")
	}
	account, err := s.parseIDToken(answer.IDToken, client.ID)
	if err != nil {
		return Grant{}, fmt.Errorf("exchange the code: %w", err)
	}
	return Grant{
		Refresh: answer.RefreshToken,
		Subject: account.Subject,
		Email:   account.Email,
	}, nil
}

// Refresh returns a new access token. A *RefusedError means that the refresh
// token or the client no longer works.
func (s *Service) Refresh(ctx context.Context, client Client, refreshToken string) (Access, error) {
	answer, err := s.ask(ctx, client, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
	})
	if err != nil {
		return Access{}, fmt.Errorf("get an access token: %w", err)
	}
	return Access{Token: answer.AccessToken, ExpiresIn: time.Duration(answer.ExpiresIn) * time.Second}, nil
}

type tokenAnswer struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	IDToken      string `json:"id_token"`
}

// ask sends form to the token endpoint. No error it returns holds the form or
// the answer, which are secret.
func (s *Service) ask(ctx context.Context, client Client, form url.Values) (tokenAnswer, error) {
	form.Set("client_id", client.ID)
	form.Set("client_secret", client.Secret)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.provider.Token, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenAnswer{}, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	response, err := s.http.Do(request)
	if err != nil {
		return tokenAnswer{}, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxAnswer))
	if err != nil {
		return tokenAnswer{}, fmt.Errorf("read the answer: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return tokenAnswer{}, refusal(response, body)
	}
	var answer tokenAnswer
	if err := json.Unmarshal(body, &answer); err != nil {
		return tokenAnswer{}, errors.New("the answer isn't the JSON expected")
	}
	if answer.AccessToken == "" || answer.ExpiresIn <= 0 {
		return tokenAnswer{}, errors.New("the answer has no access token or no lifetime")
	}
	return answer, nil
}

// refusal reads an answer other than 200. Only an OAuth error with a 4xx
// status is final. A proxy's error page or an outage may pass.
func refusal(response *http.Response, body []byte) error {
	unexpected := fmt.Errorf("the provider answered with status %d", response.StatusCode)
	if response.StatusCode < 400 || response.StatusCode >= 500 || response.StatusCode == http.StatusTooManyRequests {
		return unexpected
	}
	if media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type")); err != nil || media != "application/json" {
		return unexpected
	}
	var answer struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.Unmarshal(body, &answer); err != nil || answer.Error == "" {
		return unexpected
	}
	return &RefusedError{Code: answer.Error, Description: answer.Description}
}

type idToken struct {
	Issuer   string `json:"iss"`
	Audience string `json:"aud"`
	Subject  string `json:"sub"`
	Email    string `json:"email"`
}

// parseIDToken reads who signed in. The token came straight from the token
// endpoint over TLS, which OpenID Connect accepts in place of a signature
// check.
func (s *Service) parseIDToken(raw, clientID string) (idToken, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return idToken{}, errors.New("the ID token has no three parts")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return idToken{}, errors.New("the ID token isn't base64")
	}
	var token idToken
	if err := json.Unmarshal(payload, &token); err != nil {
		return idToken{}, errors.New("the ID token isn't the JSON expected")
	}
	// Google documents its issuer with and without https://.
	if "https://"+strings.TrimPrefix(token.Issuer, "https://") != s.provider.Issuer {
		return idToken{}, errors.New("the ID token is from another issuer")
	}
	if token.Audience != clientID {
		return idToken{}, errors.New("the ID token is for another client")
	}
	if token.Subject == "" || token.Email == "" {
		return idToken{}, errors.New("the ID token names no account")
	}
	return token, nil
}
