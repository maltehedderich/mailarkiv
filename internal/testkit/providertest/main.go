// Command providertest is the MailArkiv server with a stand-in identity
// provider, a made-up license, and the access log added through the hook, for
// the browser tests.
// It signs in whoever the provider's page names, and checks nothing, so it must
// never run anywhere else.
//
// The provider is served on 127.0.0.1. The server's public address is on
// localhost, which browsers treat as another site, as they would a real
// provider. Its address is logged as "provider listening" before the server
// listens.
//
// It takes the public program's arguments, and three settings of its own from
// the environment: PROVIDERTEST_PUBLIC_URL, such as http://localhost:8080,
// PROVIDERTEST_PASSWORDS, which keeps password sign-in on when it is "true", and
// PROVIDERTEST_ACCESS_LOG, which turns the access log on when it is "true".
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/cli"
	"github.com/maltehedderich/mailarkiv/internal/identity"
	"github.com/maltehedderich/mailarkiv/internal/web"
)

const (
	startPath    = "/api/test-provider/start"
	callbackPath = "/api/test-provider/callback"

	// personCookie names the person a browser is signed in as at the provider,
	// as the callback's user_id and address. The tests set it.
	personCookie = "providertest_person"
)

func main() {
	cli.Main(extend)
}

// offer is what the hook offers right now. The control address replaces it.
type offer struct {
	// Offered is false for a provider that can't be used.
	Offered   bool   `json:"offered"`
	Name      string `json:"name"`
	Automatic bool   `json:"automatic"`
	// Unreachable is true for a provider that is on offer and doesn't answer.
	Unreachable bool `json:"unreachable"`
}

type provider struct {
	accounts  *identity.Identity
	publicURL string
	// origin is the provider's own address, and the issuer of its identities.
	origin string

	mu      sync.Mutex
	offer   offer
	license web.LicenseStatus
	// logClosed keeps the access log from being read.
	logClosed bool
}

func extend(logger *slog.Logger, accounts *identity.Identity) (cli.Additions, error) {
	publicURL := os.Getenv("PROVIDERTEST_PUBLIC_URL")
	if publicURL == "" {
		return cli.Additions{}, errors.New("PROVIDERTEST_PUBLIC_URL is missing")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return cli.Additions{}, fmt.Errorf("listen as the provider: %w", err)
	}
	p := &provider{
		accounts:  accounts,
		publicURL: publicURL,
		origin:    "http://" + listener.Addr().String(),
		offer:     offer{Offered: true, Name: "Example ID"},
		license:   web.LicenseStatus{State: web.LicenseNone},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /authorize", p.authorize)
	mux.HandleFunc("PUT /control", p.replaceOffer)
	mux.HandleFunc("PUT /license", p.replaceLicense)
	mux.HandleFunc("PUT /access-log", p.openOrCloseLog)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	// It ends with the process.
	go func() { _ = server.Serve(listener) }()
	logger.Info("provider listening", "addr", listener.Addr().String())

	var accessLog *cli.AccessLog
	if os.Getenv("PROVIDERTEST_ACCESS_LOG") == "true" {
		accessLog = &cli.AccessLog{Days: 365, Open: p.logOpen}
	}
	return cli.Additions{
		AccessLog: accessLog,
		Provider: &web.ProviderSignIn{
			Passwords: os.Getenv("PROVIDERTEST_PASSWORDS") == "true",
			Offer:     p.currentOffer,
			Routes: []web.PublicRoute{
				{Path: startPath, Handler: http.HandlerFunc(p.start)},
				{Path: callbackPath, Handler: http.HandlerFunc(p.callback)},
			},
		},
		License: p.currentLicense,
	}, nil
}

func (p *provider) currentLicense() web.LicenseStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.license
}

// replaceLicense makes the server show the license in the body, whose keys are
// the fields of web.LicenseStatus. It changes nothing else: a test that wants
// the provider gone as well says so at the control address.
func (p *provider) replaceLicense(w http.ResponseWriter, r *http.Request) {
	var next web.LicenseStatus
	if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.license = next
	w.WriteHeader(http.StatusNoContent)
}

func (p *provider) logOpen() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.logClosed
}

// openOrCloseLog lets the access log be read when the body is true, and closes
// it when it is false.
func (p *provider) openOrCloseLog(w http.ResponseWriter, r *http.Request) {
	var open bool
	if err := json.NewDecoder(r.Body).Decode(&open); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.logClosed = !open
	w.WriteHeader(http.StatusNoContent)
}

func (p *provider) currentOffer() (web.ProviderOffer, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return web.ProviderOffer{
		Name:      p.offer.Name,
		StartURL:  p.publicURL + startPath,
		Automatic: p.offer.Automatic,
	}, p.offer.Offered
}

// replaceOffer is the control address: the body replaces the whole offer.
func (p *provider) replaceOffer(w http.ResponseWriter, r *http.Request) {
	var next offer
	if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.offer = next
	w.WriteHeader(http.StatusNoContent)
}

// start sends the browser to the provider's page, or back to the sign-in page if
// that can't work.
func (p *provider) start(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	current := p.offer
	p.mu.Unlock()
	next := r.URL.Query().Get("next")
	address := p.origin + "/authorize?" + url.Values{"next": {next}}.Encode()
	switch {
	case !current.Offered:
		address = "/sign-in"
	case current.Unreachable:
		address = web.SignInPage(web.OutcomeUnreachable, next)
	}
	http.Redirect(w, r, address, http.StatusSeeOther)
}

// page lets a test choose who comes back, and how the trip ends. A real
// provider wouldn't see next. This one carries it to keep no state.
var page = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en">
<title>Example ID</title>
<h1>Example ID</h1>
<form action="{{.Callback}}">
  <input type="hidden" name="next" value="{{.Next}}">
  <p><label>User ID <input name="user_id" value="1"></label></p>
  <p><label>Email address <input name="address" value="admin@example.test"></label></p>
  <p><label>Outcome <select name="outcome">
    {{range .Outcomes}}<option>{{.}}</option>{{end}}
  </select></label></p>
  <button>Continue</button>
</form>
`))

// authorize shows the page, or sends a browser the provider remembers straight
// back.
func (p *provider) authorize(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(personCookie); err == nil {
		person, err := url.ParseQuery(cookie.Value)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		person.Set("outcome", string(web.OutcomeReturned))
		person.Set("next", r.URL.Query().Get("next"))
		http.Redirect(w, r, p.publicURL+callbackPath+"?"+person.Encode(), http.StatusSeeOther)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, map[string]any{
		"Callback": p.publicURL + callbackPath,
		"Next":     r.URL.Query().Get("next"),
		"Outcomes": []web.SignInOutcome{
			web.OutcomeReturned, web.OutcomeRefused, web.OutcomeUnfinished, web.OutcomeUnreachable,
		},
	})
}

// callback signs in whoever the page named, unless the test chose another
// outcome. An account that can't be opened is refused, as a real provider
// sign-in would be.
func (p *provider) callback(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	outcome := web.SignInOutcome(query.Get("outcome"))
	if outcome == web.OutcomeReturned {
		who := identity.ProviderIdentity{Issuer: p.origin, Subject: query.Get("user_id")}
		token, err := p.signIn(r, who, query.Get("address"))
		if err != nil {
			outcome = web.OutcomeRefused
		} else {
			web.SetSessionCookie(w, token)
		}
	}
	http.Redirect(w, r, web.SignInPage(outcome, query.Get("next")), http.StatusSeeOther)
}

func (p *provider) signIn(r *http.Request, who identity.ProviderIdentity, address string) (string, error) {
	token, err := p.accounts.SignInLinked(r.Context(), who)
	if errors.Is(err, identity.ErrNotLinked) {
		return p.accounts.LinkAndSignIn(r.Context(), who, address)
	}
	return token, err
}
