package identity

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	issuer      = "https://provider.example.test"
	otherIssuer = "https://other-provider.example.test"
)

func person(subject string) ProviderIdentity {
	return ProviderIdentity{Issuer: issuer, Subject: subject}
}

func (f *fixture) link(t *testing.T, who ProviderIdentity, address string) string {
	t.Helper()
	token, err := f.identity.LinkAndSignIn(context.Background(), who, address)
	if err != nil {
		t.Fatalf("LinkAndSignIn(%v, %q) = %v", who, address, err)
	}
	return token
}

type storedLink struct {
	email, issuer, subject string
}

func (f *fixture) links(t *testing.T) []storedLink {
	t.Helper()
	rows, err := f.db.Reader.Query(
		`SELECT account.email, account_link.issuer, account_link.subject
		 FROM account_link JOIN account ON account.id = account_link.account_id ORDER BY account.email`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var links []storedLink
	for rows.Next() {
		var link storedLink
		if err := rows.Scan(&link.email, &link.issuer, &link.subject); err != nil {
			t.Fatal(err)
		}
		links = append(links, link)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return links
}

func (f *fixture) assertLinks(t *testing.T, want ...storedLink) {
	t.Helper()
	if got := f.links(t); !slices.Equal(got, want) {
		t.Errorf("links = %v, want %v", got, want)
	}
}

// The first sign-in links the account by address. After that the identity opens
// it, whatever address comes along, even one that now belongs to someone else.
func TestALinkedIdentityOpensItsAccountWhateverTheAddress(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.seedAccount(t, "other@example.test")

	if token, err := f.identity.SignInLinked(context.Background(), person("1")); !errors.Is(err, ErrNotLinked) || token != "" {
		t.Fatalf("SignInLinked before the link = %q, %v, want ErrNotLinked", token, err)
	}
	f.assertSession(t, f.link(t, person("1"), "admin@example.test"), "admin@example.test")
	f.assertLinks(t, storedLink{"admin@example.test", issuer, "1"})

	token, err := f.identity.SignInLinked(context.Background(), person("1"))
	if err != nil {
		t.Fatalf("SignInLinked = %v", err)
	}
	f.assertSession(t, token, "admin@example.test")
	for _, address := range []string{"other@example.test", "nobody@example.test", "not an address", ""} {
		f.assertSession(t, f.link(t, person("1"), address), "admin@example.test")
	}
	f.assertLinks(t, storedLink{"admin@example.test", issuer, "1"})
}

func TestLinkingIgnoresCapitalLetters(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "Admin@example.test")
	f.assertSession(t, f.link(t, person("1"), "ADMIN@Example.Test"), "admin@example.test")
}

// User IDs are the provider's, so two that look alike are two people.
func TestUserIDsAreComparedExactly(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.link(t, person("Abc"), "admin@example.test")

	for _, who := range []ProviderIdentity{
		person("abc"), person("Abc "), person(" Abc"), person("Ab"),
		{Issuer: otherIssuer, Subject: "Abc"},
		{Issuer: issuer + "/", Subject: "Abc"},
	} {
		if token, err := f.identity.SignInLinked(context.Background(), who); !errors.Is(err, ErrNotLinked) || token != "" {
			t.Errorf("SignInLinked(%q) = %q, %v, want ErrNotLinked", who, token, err)
		}
	}
}

// Each refusal leaves the catalog as it was: no session, link, or account.
func TestRefusedLinksWriteNothing(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		who     ProviderIdentity
		address string
		want    error
	}{
		{"an unknown address", person("new"), "nobody@example.test", ErrNoAccount},
		{"no address", person("new"), "", ErrNoAccount},
		{"a malformed address", person("new"), "admin.example.test", ErrNoAccount},
		{"an address that is too long", person("new"), strings.Repeat("a", MaxAddressBytes) + "@example.test", ErrNoAccount},
		// U+212A, the Kelvin sign, has k as its lowercase form.
		{"the Kelvin sign for k", person("new"), "\u212Aim@example.test", ErrNoAccount},
		{"the Kelvin sign beside a letter that stays outside ASCII", person("new"), "\u212Aim@münchen.example.test", ErrNoAccount},
		// U+0130 has i as its lowercase form.
		{"a dotted capital I for i", person("new"), "k\u0130m@example.test", ErrNoAccount},
		{"a disabled account", person("new"), "disabled@example.test", ErrDisabled},
		{"a disabled account linked to this identity", person("disabled"), "disabled-linked@example.test", ErrDisabled},
		{"a disabled account linked to another identity", person("new"), "disabled-linked@example.test", ErrDisabled},
		{"an account linked to another identity", person("new"), "linked@example.test", ErrLinkedElsewhere},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			for _, address := range []string{
				"kim@example.test", "kim@münchen.example.test", "linked@example.test",
				"disabled@example.test", "disabled-linked@example.test",
			} {
				f.seedAccount(t, address)
			}
			f.link(t, person("linked"), "linked@example.test")
			f.link(t, person("disabled"), "disabled-linked@example.test")
			f.disable(t, "disabled@example.test")
			f.disable(t, "disabled-linked@example.test")
			accounts, links, sessions := f.storedAccounts(t), f.links(t), len(f.sessions(t))

			token, err := f.identity.LinkAndSignIn(context.Background(), tt.who, tt.address)
			if !errors.Is(err, tt.want) || token != "" {
				t.Fatalf("LinkAndSignIn = %q, %v, want %v", token, err, tt.want)
			}

			if got := len(f.storedAccounts(t)); got != len(accounts) {
				t.Errorf("accounts went from %d to %d", len(accounts), got)
			}
			f.assertLinks(t, links...)
			if got := len(f.sessions(t)); got != sessions {
				t.Errorf("sessions went from %d to %d", sessions, got)
			}
		})
	}
}

// Letters outside ASCII that stay so are ordinary letters.
func TestAnAddressOutsideASCIICanBeLinked(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "jörg@example.test")
	f.assertSession(t, f.link(t, person("1"), "JÖRG@example.test"), "jörg@example.test")
}

func TestALinkedIdentityOfADisabledAccountIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.link(t, person("1"), "admin@example.test")
	f.disable(t, "admin@example.test")

	if token, err := f.identity.SignInLinked(context.Background(), person("1")); !errors.Is(err, ErrDisabled) || token != "" {
		t.Fatalf("SignInLinked = %q, %v, want ErrDisabled", token, err)
	}
	if sessions := f.sessions(t); len(sessions) != 0 {
		t.Errorf("sessions = %d, want none", len(sessions))
	}
}

// After a change of provider, the old link neither opens the account nor keeps
// the person out.
func TestALinkFromAnotherIssuerIsReplaced(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.link(t, ProviderIdentity{Issuer: otherIssuer, Subject: "1"}, "admin@example.test")

	if _, err := f.identity.SignInLinked(context.Background(), person("1")); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("SignInLinked at the new issuer = %v, want ErrNotLinked", err)
	}
	f.assertSession(t, f.link(t, person("2"), "admin@example.test"), "admin@example.test")
	f.assertLinks(t, storedLink{"admin@example.test", issuer, "2"})
}

// Two tabs that return from the provider together make one link and both get
// in. Of two people who claim one address together, only one does.
func TestSignInsAtOnceMakeOneLink(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		people  [2]ProviderIdentity
		refused int
	}{
		{"one person in two tabs", [2]ProviderIdentity{person("1"), person("1")}, 0},
		{"two people", [2]ProviderIdentity{person("1"), person("2")}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.seedAccount(t, "admin@example.test")

			var signIns sync.WaitGroup
			errs := make([]error, len(tt.people))
			for i, who := range tt.people {
				signIns.Go(func() {
					_, errs[i] = f.identity.LinkAndSignIn(context.Background(), who, "admin@example.test")
				})
			}
			signIns.Wait()

			refused := 0
			for _, err := range errs {
				if err != nil && !errors.Is(err, ErrLinkedElsewhere) {
					t.Errorf("LinkAndSignIn = %v, want success or ErrLinkedElsewhere", err)
				}
				if err != nil {
					refused++
				}
			}
			if refused != tt.refused {
				t.Errorf("%d sign-ins were refused, want %d: %v", refused, tt.refused, errs)
			}
			if links := f.links(t); len(links) != 1 {
				t.Errorf("links = %v, want one", links)
			}
			if got, want := len(f.sessions(t)), len(tt.people)-tt.refused; got != want {
				t.Errorf("sessions = %d, want %d", got, want)
			}
		})
	}
}

// A session started through the provider ends when one started with a password
// would.
func TestAProviderSessionEndsLikeAnyOther(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		end  func(t *testing.T, f *fixture, token string)
	}{
		{"after 12 hours", func(t *testing.T, f *fixture, token string) {
			f.clock.Advance(12*time.Hour - time.Millisecond)
			f.assertSession(t, token, "admin@example.test")
			f.clock.Advance(time.Millisecond)
		}},
		{"at sign-out", func(t *testing.T, f *fixture, token string) {
			if err := f.identity.SignOut(context.Background(), token); err != nil {
				t.Fatal(err)
			}
		}},
		{"at a new password", func(t *testing.T, f *fixture, _ string) {
			if _, err := f.identity.SetPassword(context.Background(), "admin@example.test", newPassword); err != nil {
				t.Fatal(err)
			}
		}},
		{"when the account is disabled", func(t *testing.T, f *fixture, _ string) {
			f.disable(t, "admin@example.test")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.seedAccount(t, "admin@example.test")
			linked := f.link(t, person("1"), "admin@example.test")
			f.assertSession(t, linked, "admin@example.test")
			token, err := f.identity.SignInLinked(context.Background(), person("1"))
			if err != nil {
				t.Fatal(err)
			}

			tt.end(t, f, token)
			f.assertNoSession(t, token, tt.name)
		})
	}
}

// Someone who guesses passwords can't lock a person out of the provider. A
// provider sign-in doesn't clear their count either, or each one would give them
// ten new tries.
func TestProviderSignInLeavesTheSignInLimitAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.seedFailures(t, "admin@example.test", 3, f.clock.Now())
	blockEnd := f.clock.Now().Add(15 * time.Minute)
	f.seedBlock(t, "admin@example.test", blockEnd)

	f.assertSession(t, f.link(t, person("1"), "admin@example.test"), "admin@example.test")
	if _, err := f.identity.SignInLinked(context.Background(), person("1")); err != nil {
		t.Fatalf("SignInLinked while blocked = %v", err)
	}

	if got := f.failureCount(t, "admin@example.test"); got != 3 {
		t.Errorf("failures = %d, want 3 still", got)
	}
	if until, found := f.blockedUntil(t, "admin@example.test"); !found || !until.Equal(blockEnd) {
		t.Errorf("the block ends at %v, %t, want %v still", until, found, blockEnd)
	}
}

// An account without a password can still sign in through the provider.
func TestAnAccountWithoutAPasswordCanBeLinked(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.removePassword(t, "admin@example.test")
	f.assertSession(t, f.link(t, person("1"), "admin@example.test"), "admin@example.test")
}

// Everyone whose provider sent no user ID would share one link.
func TestAnIdentityWithoutAUsableUserIDIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.link(t, person(strings.Repeat("s", 255)), "admin@example.test")
	f.seedAccount(t, "other@example.test")

	for _, who := range []ProviderIdentity{person(""), person(strings.Repeat("s", 256)), {Subject: "1"}} {
		if token, err := f.identity.LinkAndSignIn(context.Background(), who, "other@example.test"); err == nil || token != "" {
			t.Errorf("LinkAndSignIn(%q) = %q, %v, want an error", who, token, err)
		}
		if token, err := f.identity.SignInLinked(context.Background(), who); err == nil || errors.Is(err, ErrNotLinked) || token != "" {
			t.Errorf("SignInLinked(%q) = %q, %v, want an error that isn't ErrNotLinked", who, token, err)
		}
	}
	if links := f.links(t); len(links) != 1 {
		t.Errorf("links = %v, want only the first", links)
	}
}
