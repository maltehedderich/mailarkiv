package web

import (
	"net/url"
	"testing"
)

func TestSignInPage(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		outcome SignInOutcome
		next    string
		want    string
	}{
		{OutcomeReturned, "", "/sign-in?show=returned"},
		{OutcomeRefused, "/status", "/sign-in?show=refused&next=%2Fstatus"},
		{OutcomeUnfinished, "/?page=3&open=7#top", "/sign-in?show=unfinished&next=%2F%3Fpage%3D3%26open%3D7%23top"},
		// Anyone can write next, so it mustn't add a parameter, end the
		// header, or start a fragment.
		{OutcomeUnreachable, "/a&show=returned", "/sign-in?show=unreachable&next=%2Fa%26show%3Dreturned"},
		{OutcomeReturned, "/a\r\nSet-Cookie: b=c", "/sign-in?show=returned&next=%2Fa%0D%0ASet-Cookie%3A+b%3Dc"},
	} {
		got := SignInPage(tt.outcome, tt.next)
		if got != tt.want {
			t.Errorf("SignInPage(%q, %q) = %q, want %q", tt.outcome, tt.next, got, tt.want)
		}
		page, err := url.Parse(got)
		if err != nil {
			t.Fatal(err)
		}
		if query := page.Query(); query.Get("show") != string(tt.outcome) || query.Get("next") != tt.next {
			t.Errorf("%q reads back as %v, want show %q and next %q", got, query, tt.outcome, tt.next)
		}
	}
}
