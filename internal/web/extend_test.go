package web

import (
	"io"
	"net/http"
	"testing"
)

// A route from outside runs without a session behind the headers every
// response carries, answers GET only, and opens nothing else.
func TestPublicRouteFromOutside(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t, &ProviderSignIn{
		Offer: func() (ProviderOffer, bool) { return ProviderOffer{}, false },
		Routes: []PublicRoute{{
			Path: "/api/outside",
			Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, "outside")
			}),
		}},
	})

	response, body := h.do(t, http.MethodGet, "/api/outside", nil)
	if response.StatusCode != http.StatusOK || body != "outside" {
		t.Fatalf("GET = %d %q, want 200", response.StatusCode, body)
	}
	for name, want := range map[string]string{
		"MailArkiv-Response":     "1",
		"Cache-Control":          "no-store",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := response.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	response, body = h.do(t, http.MethodPost, "/api/outside", nil)
	assertJSONResponse(t, response, body, http.StatusUnauthorized, noSession)
	response, body = h.do(t, http.MethodGet, "/api/messages", nil)
	assertJSONResponse(t, response, body, http.StatusUnauthorized, noSession)
}
