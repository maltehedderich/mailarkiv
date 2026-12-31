package identity

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const goodSetupCode = "setup-code-marker-x7"

func noMail(context.Context) (bool, error) { return false, nil }

// allowSetup opens setup, with a code unless it's empty.
func (f *fixture) allowSetup(t *testing.T, code string) {
	t.Helper()
	given := &code
	if code == "" {
		given = nil
	}
	if err := f.identity.AllowSetup(given, noMail); err != nil {
		t.Fatalf("AllowSetup: %v", err)
	}
}

func (f *fixture) setUp(code, address, password string) (string, error) {
	return f.identity.SetUp(context.Background(), code, address, password)
}

func (f *fixture) assertSetupState(t *testing.T, want SetupState) {
	t.Helper()
	if got, err := f.identity.SetupState(context.Background()); err != nil || got != want {
		t.Fatalf("SetupState = %q, %v, want %q", got, err, want)
	}
}

func TestSetUpCreatesTheFirstAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.allowSetup(t, "")
	f.assertSetupState(t, SetupOpen)

	token, err := f.setUp("", "Admin@example.test", goodPassword)
	if err != nil {
		t.Fatalf("SetUp: %v", err)
	}

	session, err := f.identity.LookupSession(context.Background(), token)
	if err != nil || session.Account.Email != "admin@example.test" {
		t.Fatalf("LookupSession = %+v, %v, want admin@example.test", session, err)
	}
	if err := f.signIn("admin@example.test", goodPassword); err != nil {
		t.Errorf("SignIn with the password from setup: %v", err)
	}
	f.assertSetupState(t, SetupClosed)
	if _, err := f.setUp("", "second@example.test", goodPassword); !errors.Is(err, ErrSetupClosed) {
		t.Errorf("a second SetUp = %v, want ErrSetupClosed", err)
	}
	if accounts := f.storedAccounts(t); len(accounts) != 1 {
		t.Errorf("stored accounts = %v, want one", accounts)
	}
}

// Whatever leaves setup closed refuses even a right request, and no account
// appears.
func TestSetupIsClosed(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		prepare func(t *testing.T, f *fixture)
	}{
		{"until it's allowed", func(*testing.T, *fixture) {}},
		{"with an account", func(t *testing.T, f *fixture) {
			f.allowSetup(t, "")
			f.seedAccount(t, "admin@example.test")
		}},
		{"with only a disabled account", func(t *testing.T, f *fixture) {
			f.allowSetup(t, "")
			f.seedAccount(t, "admin@example.test")
			if err := f.identity.Disable(context.Background(), "admin@example.test"); err != nil {
				t.Fatal(err)
			}
		}},
		{"with an account that has no password", func(t *testing.T, f *fixture) {
			f.allowSetup(t, "")
			f.createWithoutPassword(t, "admin@example.test")
		}},
		{"with mail", func(t *testing.T, f *fixture) {
			if err := f.identity.AllowSetup(nil, func(context.Context) (bool, error) { return true, nil }); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			tt.prepare(t, f)

			f.assertSetupState(t, SetupClosed)
			if _, err := f.setUp("", "intruder@example.test", goodPassword); !errors.Is(err, ErrSetupClosed) {
				t.Errorf("SetUp = %v, want ErrSetupClosed", err)
			}
			var found int
			err := f.db.Reader.QueryRow("SELECT 1 FROM account WHERE email = 'intruder@example.test'").Scan(&found)
			if !errors.Is(err, sql.ErrNoRows) {
				t.Errorf("the refused account: %v, want no row", err)
			}
		})
	}
}

// Not knowing whether there is mail isn't the same as knowing there is none.
func TestSetupFailsWhenMailCantBeRead(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	broken := errors.New("the disk is gone")
	if err := f.identity.AllowSetup(nil, func(context.Context) (bool, error) { return false, broken }); err != nil {
		t.Fatal(err)
	}
	if _, err := f.setUp("", "admin@example.test", goodPassword); !errors.Is(err, broken) {
		t.Errorf("SetUp = %v, want the error from reading mail", err)
	}
	if accounts := f.storedAccounts(t); len(accounts) != 0 {
		t.Errorf("stored accounts = %v, want none", accounts)
	}
}

// Both fields can be wrong at once, and the caller learns about both.
func TestSetUpRefusesWhatCreateAccountRefuses(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.allowSetup(t, "")
	for _, tt := range []struct {
		name, address, password string
		want                    []error
	}{
		{"address", "admin.example.test", goodPassword, []error{ErrInvalidAddress}},
		{"long address", strings.Repeat("a", MaxAddressBytes) + "@example.test", goodPassword, []error{ErrAddressTooLong}},
		{"short password", "admin@example.test", "eleven char", []error{ErrPasswordTooShort}},
		{"long password", "admin@example.test", strings.Repeat("a", MaxPasswordBytes+1), []error{ErrPasswordTooLong}},
		{"both", "", "", []error{ErrInvalidAddress, ErrPasswordTooShort}},
	} {
		_, err := f.setUp("", tt.address, tt.password)
		for _, want := range tt.want {
			if !errors.Is(err, want) {
				t.Errorf("%s: SetUp = %v, want %v", tt.name, err, want)
			}
		}
	}
	if accounts := f.storedAccounts(t); len(accounts) != 0 {
		t.Fatalf("stored accounts = %v, want none", accounts)
	}
	f.assertSetupState(t, SetupOpen)
}

// Setups sent at once make one account. The others find setup closed, or find
// both password slots taken.
func TestSetUpAtOnceCreatesOneAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.allowSetup(t, goodSetupCode)

	addresses := []string{"a@example.test", "b@example.test", "c@example.test", "d@example.test"}
	failures := make([]error, len(addresses))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, address := range addresses {
		wg.Go(func() {
			<-start
			_, failures[i] = f.setUp(goodSetupCode, address, goodPassword)
		})
	}
	close(start)
	wg.Wait()

	var created int
	for i, err := range failures {
		switch {
		case err == nil:
			created++
		case errors.Is(err, ErrSetupClosed), errors.Is(err, ErrSignInUnavailable):
		default:
			t.Errorf("SetUp for %s = %v, want success, ErrSetupClosed, or ErrSignInUnavailable", addresses[i], err)
		}
	}
	if accounts := f.storedAccounts(t); created != 1 || len(accounts) != 1 {
		t.Errorf("%d setups succeeded and %d accounts are stored, want one of each", created, len(accounts))
	}
}

// The check and the write are one statement: an account made after setup looked
// and before it writes still closes it. Holding the writer puts the command's
// account in between.
func TestSetUpLosesToAnAccountMadeMeanwhile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.allowSetup(t, "")
	tx, err := f.db.Writer.Begin()
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := f.setUp("", "browser@example.test", goodPassword)
		result <- err
	}()
	// Setup has passed its first look once it waits for the one writer.
	for f.db.Writer.Stats().WaitCount == 0 {
		time.Sleep(time.Millisecond)
	}
	if _, err := tx.Exec("INSERT INTO account (email, password_hash, created_at) VALUES ('command@example.test', 'x', 1)"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	if err := <-result; !errors.Is(err, ErrSetupClosed) {
		t.Errorf("SetUp = %v, want ErrSetupClosed", err)
	}
	if accounts := f.storedAccounts(t); len(accounts) != 1 || accounts["command@example.test"] == "" {
		t.Errorf("stored accounts = %v, want only command@example.test", accounts)
	}
}

func TestSetupCode(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// A secret file's line ending, and what a paste brings along, don't count.
	f.allowSetup(t, goodSetupCode+"\n")
	f.assertSetupState(t, SetupNeedsCode)

	for _, code := range []string{"", " ", "wrong", strings.ToUpper(goodSetupCode), goodSetupCode + "x"} {
		if _, err := f.setUp(code, "admin@example.test", goodPassword); !errors.Is(err, ErrSetupCode) {
			t.Errorf("SetUp with the code %q = %v, want ErrSetupCode", code, err)
		}
	}
	// A wrong code is all the answer says, whatever else is wrong.
	if _, err := f.setUp("wrong", "", ""); !errors.Is(err, ErrSetupCode) || errors.Is(err, ErrInvalidAddress) {
		t.Errorf("SetUp with everything wrong = %v, want only ErrSetupCode", err)
	}
	if accounts := f.storedAccounts(t); len(accounts) != 0 {
		t.Fatalf("stored accounts = %v, want none", accounts)
	}

	// A refused password doesn't use the code up.
	if _, err := f.setUp(goodSetupCode, "admin@example.test", "too short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("SetUp with a short password = %v, want ErrPasswordTooShort", err)
	}
	if _, err := f.setUp("  "+goodSetupCode+" ", "admin@example.test", goodPassword); err != nil {
		t.Fatalf("SetUp with the right code: %v", err)
	}
}

// An empty code would leave setup open to everyone while the operator believes
// it's locked.
func TestAllowSetupRefusesAnEmptyCode(t *testing.T) {
	t.Parallel()
	for _, code := range []string{"", " \n"} {
		f := newFixture(t)
		if err := f.identity.AllowSetup(&code, noMail); err == nil {
			t.Errorf("AllowSetup accepted the code %q", code)
		}
		f.assertSetupState(t, SetupClosed)
	}
}

func TestSetupCodeLimit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.allowSetup(t, goodSetupCode)
	wrong := func(n int) {
		t.Helper()
		for i := range n {
			if _, err := f.setUp("wrong", "admin@example.test", goodPassword); !errors.Is(err, ErrSetupCode) {
				t.Fatalf("wrong code %d: SetUp = %v, want ErrSetupCode", i+1, err)
			}
		}
	}

	// Sign-in failures, whatever address they name, leave setup alone.
	f.seedBlock(t, string(setupKey), f.clock.Now().Add(time.Hour))
	wrong(9)
	f.clock.Advance(14 * time.Minute)
	wrong(1)

	if _, err := f.setUp(goodSetupCode, "admin@example.test", goodPassword); !errors.Is(err, ErrSetupBlocked) {
		t.Fatalf("SetUp with the right code after ten wrong ones = %v, want ErrSetupBlocked", err)
	}
	f.clock.Advance(15*time.Minute - time.Millisecond)
	if _, err := f.setUp(goodSetupCode, "admin@example.test", goodPassword); !errors.Is(err, ErrSetupBlocked) {
		t.Fatalf("SetUp 1 ms before the block ends = %v, want ErrSetupBlocked", err)
	}
	f.clock.Advance(time.Millisecond)
	if _, err := f.setUp(goodSetupCode, "admin@example.test", goodPassword); err != nil {
		t.Fatalf("SetUp after the block = %v, want success", err)
	}
}

// Neither the code nor its hash reaches the catalog's files.
func TestSetupCodeIsntStored(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.allowSetup(t, goodSetupCode)
	if _, err := f.setUp("wrong-marker-q4", "admin@example.test", goodPassword); !errors.Is(err, ErrSetupCode) {
		t.Fatal(err)
	}
	if _, err := f.setUp(goodSetupCode, "admin@example.test", goodPassword); err != nil {
		t.Fatal(err)
	}

	var file string
	if err := f.db.Reader.QueryRow("SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&file); err != nil {
		t.Fatal(err)
	}
	names, err := filepath.Glob(file + "*")
	if err != nil {
		t.Fatal(err)
	}
	var content []byte
	for _, name := range names {
		part, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		content = append(content, part...)
	}
	if !bytes.Contains(content, []byte("admin@example.test")) {
		t.Fatalf("%q don't hold the account, so the check below proves nothing", names)
	}
	for _, secret := range [][]byte{[]byte(goodSetupCode), []byte("wrong-marker-q4"), hashSetupCode(goodSetupCode), hashSetupCode("wrong-marker-q4")} {
		if bytes.Contains(content, secret) {
			t.Errorf("the catalog holds %q", secret)
		}
	}
}
