package web

import (
	"net/http"
	"net/url"
)

// ProviderSignIn signs people in through an identity provider.
type ProviderSignIn struct {
	// Passwords keeps password sign-in on beside the provider. Without it, the
	// server refuses every password, also while Offer returns false.
	Passwords bool
	// Offer is asked at each GET /api/session, with or without a session, so it
	// answers from memory. False means that the provider can't be used right
	// now, and the sign-in page doesn't show it.
	Offer func() (ProviderOffer, bool)
	// Routes start a sign-in and take the provider's answer.
	Routes []PublicRoute
}

// ProviderOffer is what the sign-in page shows.
type ProviderOffer struct {
	Name string
	// StartURL is absolute, at the server's public address. The page adds the
	// query parameter next.
	StartURL string
	// Automatic sends the browser there without a click.
	Automatic bool
}

// SignInOutcome is how a trip to the provider ended.
type SignInOutcome string

const (
	OutcomeReturned    SignInOutcome = "returned"
	OutcomeRefused     SignInOutcome = "refused"
	OutcomeUnfinished  SignInOutcome = "unfinished"
	OutcomeUnreachable SignInOutcome = "unreachable"
)

// SignInPage is the address that shows an outcome. next is the page the person
// wanted. The sign-in page checks it, so it may be untrusted.
func SignInPage(outcome SignInOutcome, next string) string {
	page := "/sign-in?show=" + url.QueryEscape(string(outcome))
	if next != "" {
		page += "&next=" + url.QueryEscape(next)
	}
	return page
}

// signInJSON is what the sign-in page may offer right now.
type signInJSON struct {
	Passwords bool `json:"passwords"`
	// Provider is null while the provider can't be used.
	Provider *providerJSON `json:"provider"`
}

type providerJSON struct {
	Name      string `json:"name"`
	StartURL  string `json:"start_url"`
	Automatic bool   `json:"automatic"`
}

// signInOffer is nil without a provider, which leaves the field out.
func (s *server) signInOffer() *signInJSON {
	if s.provider == nil {
		return nil
	}
	answer := &signInJSON{Passwords: s.provider.Passwords}
	if offer, ok := s.provider.Offer(); ok {
		answer.Provider = &providerJSON{Name: offer.Name, StartURL: offer.StartURL, Automatic: offer.Automatic}
	}
	return answer
}

// answerNoSessionWithOffer is GET /api/session's 401. It says how to get a
// session, so the sign-in page needs one request to learn both.
func answerNoSessionWithOffer(s *server, w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusUnauthorized, struct {
		Error  string      `json:"error"`
		SignIn *signInJSON `json:"sign_in,omitempty"`
	}{"no_session", s.signInOffer()})
}
