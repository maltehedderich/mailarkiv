package identity

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
)

func (f *fixture) disable(t *testing.T, address string) {
	t.Helper()
	if err := f.identity.Disable(context.Background(), address); err != nil {
		t.Fatalf("Disable(%q) = %v", address, err)
	}
}

func (f *fixture) enable(t *testing.T, address string) {
	t.Helper()
	if err := f.identity.Enable(context.Background(), address); err != nil {
		t.Fatalf("Enable(%q) = %v", address, err)
	}
}

// Disabling ends every session of the account and no other, and a second time
// changes nothing.
func TestDisableEndsTheAccountsSessions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.seedAccount(t, "other@example.test")
	first := f.startSession(t, "admin@example.test", goodPassword)
	second := f.startSession(t, "admin@example.test", goodPassword)
	secondKey := f.keyOfToken(t, second)
	other := f.startSession(t, "other@example.test", goodPassword)

	for _, when := range []string{"after Disable", "after a second Disable"} {
		f.disable(t, "ADMIN@Example.test")

		f.assertNoSession(t, first, when)
		f.assertNoSession(t, second, when)
		f.assertActive(t, secondKey, false, when)
		f.assertSession(t, other, "other@example.test")
		if err := f.signIn("admin@example.test", goodPassword); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("SignIn %s = %v, want ErrInvalidCredentials", when, err)
		}
	}
	if err := f.signIn("other@example.test", goodPassword); err != nil {
		t.Errorf("SignIn to the other account = %v, want success", err)
	}
}

// The right password for a disabled account, and any password for an account
// without one, fail as a wrong password does: the same error, counted, and
// blocked after the tenth.
func TestClosedAccountsAnswerLikeAWrongPassword(t *testing.T) {
	for _, tt := range []struct {
		name   string
		create func(t *testing.T, f *fixture)
	}{
		{"disabled", func(t *testing.T, f *fixture) {
			f.seedAccount(t, "admin@example.test")
			f.disable(t, "admin@example.test")
		}},
		{"without a password", func(t *testing.T, f *fixture) { f.createWithoutPassword(t, "admin@example.test") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			tt.create(t, f)

			// The whole text counts, not only the error it wraps.
			unknown := f.signIn("nobody@example.test", goodPassword)
			if err := f.signIn("admin@example.test", goodPassword); !errors.Is(err, ErrInvalidCredentials) || err.Error() != unknown.Error() {
				t.Fatalf("SignIn = %v, want %v as for an unknown address", err, unknown)
			}
			if got := f.failureCount(t, "admin@example.test"); got != 1 {
				t.Fatalf("failures = %d, want 1", got)
			}

			f.seedFailures(t, "admin@example.test", 8, f.clock.Now())
			if err := f.signIn("admin@example.test", goodPassword); !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("the tenth SignIn = %v, want ErrInvalidCredentials", err)
			}
			if err := f.signIn("admin@example.test", goodPassword); !errors.Is(err, ErrSignInBlocked) {
				t.Fatalf("SignIn after ten failures = %v, want ErrSignInBlocked", err)
			}
			if sessions := f.sessions(t); len(sessions) != 0 {
				t.Errorf("sessions = %d, want none", len(sessions))
			}
		})
	}
}

// Every refused password costs one full hash, so the time an answer takes
// doesn't reveal which accounts exist, are disabled, or have no password. A
// full hash allocates its 64 MiB anew, and a skipped or cheaper one doesn't.
//
// It isn't parallel, because the count covers the whole process.
func TestRefusedPasswordsCostTheSame(t *testing.T) {
	f := newFixture(t)
	f.create(t, "admin@example.test", goodPassword)
	f.create(t, "disabled@example.test", goodPassword)
	f.disable(t, "disabled@example.test")
	f.createWithoutPassword(t, "passwordless@example.test")

	for _, tt := range []struct {
		name     string
		address  string
		password string
	}{
		{"wrong password", "admin@example.test", wrongPassword},
		{"unknown address", "nobody@example.test", goodPassword},
		{"right password for a disabled account", "disabled@example.test", goodPassword},
		{"wrong password for a disabled account", "disabled@example.test", wrongPassword},
		{"account without a password", "passwordless@example.test", goodPassword},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		err := f.signIn(tt.address, tt.password)
		runtime.ReadMemStats(&after)

		if !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("%s: SignIn = %v, want ErrInvalidCredentials", tt.name, err)
		}
		const oneHash = 64 << 20
		if got := after.TotalAlloc - before.TotalAlloc; got < oneHash || got >= 2*oneHash {
			t.Errorf("%s: allocated %d bytes, want the %d of one full hash and little more", tt.name, got, oneHash)
		}
	}
}

// A sign-in that checked the password while the account was being disabled
// can't start a session that outlives the command.
func TestSessionCantStartOnceDisabled(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	var accountID int64
	var checkedHash string
	err := f.db.Reader.QueryRow("SELECT id, password_hash FROM account").Scan(&accountID, &checkedHash)
	if err != nil {
		t.Fatal(err)
	}
	f.disable(t, "admin@example.test")

	_, err = f.identity.startSession(context.Background(), accountID, checkedHash, keyOf("admin@example.test"))
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("startSession after Disable = %v, want ErrInvalidCredentials", err)
	}
	if sessions := f.sessions(t); len(sessions) != 0 {
		t.Fatalf("sessions = %d, want none", len(sessions))
	}
}

// A new password doesn't open a disabled account. It works once the account is
// enabled.
func TestSetPasswordLeavesTheAccountDisabled(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	setPassword := func() bool {
		t.Helper()
		disabled, err := f.identity.SetPassword(context.Background(), "Admin@example.test", newPassword)
		if err != nil {
			t.Fatalf("SetPassword = %v", err)
		}
		return disabled
	}

	if setPassword() {
		t.Error("SetPassword reports an enabled account as disabled")
	}
	f.disable(t, "admin@example.test")
	if !setPassword() {
		t.Error("SetPassword reports a disabled account as enabled")
	}
	if err := f.signIn("admin@example.test", newPassword); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("SignIn with the new password = %v, want ErrInvalidCredentials", err)
	}

	f.enable(t, "admin@example.test")
	if err := f.signIn("admin@example.test", newPassword); err != nil {
		t.Fatalf("SignIn after Enable = %v, want success", err)
	}
}

// The person may have tried their password while the account was disabled, so
// enabling it also lets them in at once.
func TestEnableLiftsTheBlockAndFailures(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.disable(t, "admin@example.test")
	f.seedBlock(t, "admin@example.test", f.clock.Now().Add(15*time.Minute))
	f.seedFailures(t, "admin@example.test", 3, f.clock.Now())
	f.seedFailures(t, "other@example.test", 1, f.clock.Now())

	f.enable(t, "ADMIN@Example.test")

	if _, found := f.blockedUntil(t, "admin@example.test"); found {
		t.Error("the block is still stored")
	}
	if got := f.failureCount(t, "admin@example.test"); got != 0 {
		t.Errorf("failures = %d, want 0", got)
	}
	if got := f.failureCount(t, "other@example.test"); got != 1 {
		t.Errorf("failures for another address = %d, want 1", got)
	}
	f.assertSession(t, f.startSession(t, "admin@example.test", goodPassword), "admin@example.test")
}

// A provider can give someone it removed and added again a new user ID, which
// the old link would keep out. Disabling the account and enabling it again lets
// the new one in by address. No other account loses its link.
func TestEnableClearsTheLink(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.seedAccount(t, "other@example.test")
	f.link(t, person("old"), "admin@example.test")
	f.link(t, person("other"), "other@example.test")
	other := storedLink{"other@example.test", issuer, "other"}

	f.disable(t, "admin@example.test")
	f.assertLinks(t, storedLink{"admin@example.test", issuer, "old"}, other)

	f.enable(t, "ADMIN@Example.test")
	f.assertLinks(t, other)
	if token, err := f.identity.SignInLinked(context.Background(), person("old")); !errors.Is(err, ErrNotLinked) || token != "" {
		t.Errorf("SignInLinked with the old identity = %q, %v, want ErrNotLinked", token, err)
	}

	f.assertSession(t, f.link(t, person("new"), "admin@example.test"), "admin@example.test")
	f.assertLinks(t, storedLink{"admin@example.test", issuer, "new"}, other)
	if token, err := f.identity.LinkAndSignIn(context.Background(), person("old"), "admin@example.test"); !errors.Is(err, ErrLinkedElsewhere) || token != "" {
		t.Errorf("LinkAndSignIn with the old identity = %q, %v, want ErrLinkedElsewhere", token, err)
	}
}

// Enabling an account that isn't disabled is refused, so it can't serve to
// lift a block, or clear a link by accident.
func TestEnableRefusesAnEnabledAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.link(t, person("1"), "admin@example.test")
	session := f.startSession(t, "admin@example.test", goodPassword)
	f.seedFailures(t, "admin@example.test", 3, f.clock.Now())
	blockEnd := f.clock.Now().Add(15 * time.Minute)
	f.seedBlock(t, "admin@example.test", blockEnd)

	if err := f.identity.Enable(context.Background(), "admin@example.test"); !errors.Is(err, ErrNotDisabled) {
		t.Fatalf("Enable = %v, want ErrNotDisabled", err)
	}

	f.assertSession(t, session, "admin@example.test")
	f.assertLinks(t, storedLink{"admin@example.test", issuer, "1"})
	if got := f.failureCount(t, "admin@example.test"); got != 3 {
		t.Errorf("failures = %d, want 3 still", got)
	}
	if until, found := f.blockedUntil(t, "admin@example.test"); !found || !until.Equal(blockEnd) {
		t.Errorf("the block ends at %v, %t, want %v still", until, found, blockEnd)
	}
}

func TestDisableAndEnableRefuseAnUnknownAddress(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	session := f.startSession(t, "admin@example.test", goodPassword)

	if err := f.identity.Disable(context.Background(), "nobody@example.test"); !errors.Is(err, ErrNoAccount) {
		t.Errorf("Disable = %v, want ErrNoAccount", err)
	}
	if err := f.identity.Enable(context.Background(), "nobody@example.test"); !errors.Is(err, ErrNoAccount) {
		t.Errorf("Enable = %v, want ErrNoAccount", err)
	}

	f.assertSession(t, session, "admin@example.test")
	if accounts := f.storedAccounts(t); len(accounts) != 1 {
		t.Errorf("accounts = %v, want only admin", accounts)
	}
}
