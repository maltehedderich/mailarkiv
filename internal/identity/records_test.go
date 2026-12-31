package identity

import (
	"context"
	"slices"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
)

func (f *fixture) startRecording(t *testing.T) {
	t.Helper()
	if err := accesslog.New(f.db, f.clock.Now).SetRecording(t.Context(), true); err != nil {
		t.Fatal(err)
	}
}

// assertRecords checks the access log, oldest first, such as
// "person 1 sign_in_password -" or "host - account_disable 1".
func (f *fixture) assertRecords(t *testing.T, want ...string) {
	t.Helper()
	rows, err := f.db.Reader.Query(
		`SELECT actor || ' ' || COALESCE(account_id, '-') || ' ' || action || ' ' || COALESCE(about_account_id, '-')
		 FROM access_record WHERE outcome = 'done' AND action <> 'recording_on' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var record string
		if err := rows.Scan(&record); err != nil {
			t.Fatal(err)
		}
		got = append(got, record)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("records = %q, want %q", got, want)
	}
}

func TestAccountCommandsLeaveRecords(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.startRecording(t)
	f.create(t, "admin@example.test", goodPassword)
	f.createWithoutPassword(t, "second@example.test")
	if err := f.identity.CreateAccount(t.Context(), "admin@example.test", goodPassword); err == nil {
		t.Fatal("the account was created twice")
	}
	if _, err := f.identity.SetPassword(t.Context(), "second@example.test", goodPassword); err != nil {
		t.Fatal(err)
	}
	f.disable(t, "second@example.test")
	f.enable(t, "second@example.test")
	if err := f.identity.Disable(t.Context(), "nobody@example.test"); err == nil {
		t.Fatal("an unknown account was disabled")
	}
	f.assertRecords(t,
		"host - account_create 1",
		"host - account_create 2",
		"host - account_set_password 2",
		"host - account_disable 2",
		"host - account_enable 2")
}

func TestSignInsLeaveRecords(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.startRecording(t)
	f.startSession(t, "admin@example.test", goodPassword)
	f.fail(t, "admin@example.test", 1)
	f.link(t, person("1"), "admin@example.test")
	if _, err := f.identity.SignInLinked(t.Context(), person("1")); err != nil {
		t.Fatal(err)
	}
	f.assertRecords(t,
		"person 1 sign_in_password -",
		"person 1 sign_in_provider -",
		"person 1 sign_in_provider -")
}

// Whoever sets the archive up acts without an account until they have one.
func TestSetupLeavesRecords(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.startRecording(t)
	f.allowSetup(t, "")
	if _, err := f.setUp("", "admin@example.test", goodPassword); err != nil {
		t.Fatal(err)
	}
	f.assertRecords(t, "person 1 account_create 1", "person 1 sign_in_password -")
}

// Only the block of an account is recorded. The others would let strangers fill
// the log, and tell its readers nothing about an account.
func TestBlocksLeaveRecords(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.seedAccount(t, "left@example.test")
	f.disable(t, "left@example.test")
	f.startRecording(t)
	f.fail(t, "nobody@example.test", maxFailures)
	f.fail(t, "admin@example.test", maxFailures-1)
	f.assertRecords(t)
	f.fail(t, "admin@example.test", 1)
	f.fail(t, "Left@Example.test", maxFailures)
	f.assertRecords(t, "server - account_blocked 1", "server - account_blocked 2")

	setup := newFixture(t)
	setup.startRecording(t)
	setup.allowSetup(t, "the setup code")
	for range maxFailures {
		if _, err := setup.setUp("wrong", "admin@example.test", goodPassword); err == nil {
			t.Fatal("a wrong code was accepted")
		}
	}
	setup.assertRecords(t)
}

func TestNothingIsRecordedWhileOff(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.create(t, "admin@example.test", goodPassword)
	f.startSession(t, "admin@example.test", goodPassword)
	f.fail(t, "admin@example.test", maxFailures)
	f.disable(t, "admin@example.test")
	f.assertRecords(t)
}

// A change that can't be recorded isn't made.
func TestNoRecordNoChange(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.seedAccount(t, "disabled@example.test")
	f.disable(t, "disabled@example.test")
	token := f.startSession(t, "admin@example.test", goodPassword)
	f.startRecording(t)
	f.fail(t, "admin@example.test", maxFailures-1)
	if _, err := f.db.Writer.Exec(
		"CREATE TRIGGER no_space BEFORE INSERT ON access_record BEGIN SELECT RAISE(ABORT, 'no space'); END"); err != nil {
		t.Fatal(err)
	}

	for name, change := range map[string]func(context.Context) error{
		"create": func(ctx context.Context) error {
			return f.identity.CreateAccountWithoutPassword(ctx, "new@example.test")
		},
		"set a password": func(ctx context.Context) error {
			_, err := f.identity.SetPassword(ctx, "admin@example.test", "another good password")
			return err
		},
		"disable": func(ctx context.Context) error { return f.identity.Disable(ctx, "admin@example.test") },
		"enable":  func(ctx context.Context) error { return f.identity.Enable(ctx, "disabled@example.test") },
		"sign in": func(ctx context.Context) error {
			_, err := f.identity.SignIn(ctx, "admin@example.test", goodPassword)
			return err
		},
		"sign in through a provider": func(ctx context.Context) error {
			_, err := f.identity.LinkAndSignIn(ctx, person("1"), "admin@example.test")
			return err
		},
		"block": func(ctx context.Context) error {
			_, err := f.identity.SignIn(ctx, "admin@example.test", "a wrong password")
			return err
		},
	} {
		if err := change(t.Context()); err == nil {
			t.Errorf("%s succeeded without a record", name)
		}
	}

	if _, err := f.db.Writer.Exec("DROP TRIGGER no_space"); err != nil {
		t.Fatal(err)
	}
	f.assertSession(t, token, "admin@example.test")
	if got := len(f.sessions(t)); got != 1 {
		t.Errorf("%d sessions, want the 1 from before", got)
	}
	f.assertLinks(t)
	if got := f.failureCount(t, "admin@example.test"); got != maxFailures-1 {
		t.Errorf("%d failures, want the %d from before", got, maxFailures-1)
	}
	if _, blocked := f.blockedUntil(t, "admin@example.test"); blocked {
		t.Error("the address is blocked")
	}
	if got := len(f.storedAccounts(t)); got != 2 {
		t.Errorf("%d accounts, want the 2 from before", got)
	}
	if err := f.signIn("disabled@example.test", goodPassword); err == nil {
		t.Error("the disabled account was enabled")
	}
	f.startSession(t, "admin@example.test", goodPassword)
}

func TestAddresses(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.seedAccount(t, "admin@example.test")
	f.seedAccount(t, "second@example.test")
	for _, tt := range []struct {
		ids  []int64
		want map[int64]string
	}{
		{nil, map[int64]string{}},
		{[]int64{2, 7}, map[int64]string{2: "second@example.test"}},
		{[]int64{1, 2}, map[int64]string{1: "admin@example.test", 2: "second@example.test"}},
	} {
		got, err := f.identity.Addresses(t.Context(), tt.ids)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(tt.want) || got[1] != tt.want[1] || got[2] != tt.want[2] {
			t.Errorf("Addresses(%v) = %v, want %v", tt.ids, got, tt.want)
		}
	}
}
