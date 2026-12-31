package cli

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// storedAccounts reads the account table: address to password hash.
func storedAccounts(t *testing.T, dataDir string) map[string]string {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Reader.QueryContext(context.Background(), "SELECT email, password_hash FROM account")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	accounts := map[string]string{}
	for rows.Next() {
		var email, hash string
		if err := rows.Scan(&email, &hash); err != nil {
			t.Fatal(err)
		}
		accounts[email] = hash
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return accounts
}

func TestAccountCreate(t *testing.T) {
	t.Parallel()
	dataDir := filepath.Join(t.TempDir(), "new", "archive")

	t.Run("creates the data directory, the catalog, and the account", func(t *testing.T) {
		res := runCLI(t, cliOpts{
			stdin: accountPassword + "\n",
			args:  []string{"account", "create", "--data-dir", dataDir, "Admin@example.test"},
		})

		if res.code != 0 {
			t.Fatalf("exit = %d, want 0; stderr %q", res.code, res.stderr)
		}
		if res.stderr != "" {
			t.Errorf("stderr = %q, want nothing", res.stderr)
		}
		if strings.Count(res.stdout, "\n") != 1 || !strings.HasSuffix(res.stdout, "\n") || strings.TrimSpace(res.stdout) == "" {
			t.Errorf("stdout = %q, want one line", res.stdout)
		}
		info, err := os.Stat(dataDir)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Errorf("data directory mode = %o, want 700", got)
		}
		accounts := storedAccounts(t, dataDir)
		if len(accounts) != 1 || accounts["admin@example.test"] == "" {
			t.Fatalf("accounts = %v, want only admin@example.test", accounts)
		}
	})

	before := storedAccounts(t, dataDir)
	refusals := []struct {
		name    string
		stdin   string
		address string
		stderr  string
	}{
		{"invalid address", accountPassword + "\n", "admin.example.test", "That email address isn't valid.\n"},
		{"existing address with other capital letters", "another password here\n", "ADMIN@Example.TEST", "An account with that email address already exists.\n"},
		{"11-character password", "elevenchars\n", "new@example.test", "Passwords must have at least 12 characters.\n"},
		{"oversize password", strings.Repeat("a", 4097) + "\n", "new@example.test", "Passwords must be at most 4096 bytes.\n"},
		{"invalid UTF-8 password", accountPassword + "\xff\n", "new@example.test", "Passwords must contain valid UTF-8 text.\n"},
		{"oversize address", accountPassword + "\n", strings.Repeat("a", 1012) + "@example.test", "Email addresses must be at most 1024 bytes.\n"},
		{"no password", "", "new@example.test", "Passwords must have at least 12 characters.\n"},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			res := runCLI(t, cliOpts{
				stdin: tt.stdin,
				args:  []string{"account", "create", "--data-dir", dataDir, tt.address},
			})

			if res.code != 1 {
				t.Errorf("exit = %d, want 1", res.code)
			}
			if res.stderr != tt.stderr {
				t.Errorf("stderr = %q, want %q", res.stderr, tt.stderr)
			}
			if res.stdout != "" {
				t.Errorf("stdout = %q, want nothing", res.stdout)
			}
			after := storedAccounts(t, dataDir)
			if len(after) != len(before) || after["admin@example.test"] != before["admin@example.test"] {
				t.Fatalf("accounts changed: %v, then %v", before, after)
			}
		})
	}

	t.Run("a 12-character password is enough", func(t *testing.T) {
		res := runCLI(t, cliOpts{
			stdin: "twelve chars\n",
			args:  []string{"account", "create", "--data-dir", dataDir, "twelve@example.test"},
		})
		if res.code != 0 {
			t.Fatalf("exit = %d, want 0; stderr %q", res.code, res.stderr)
		}
	})
}

// An account without a password starts an archive like any other, takes no
// password, and opens to one that is set later.
func TestAccountCreateWithoutPassword(t *testing.T) {
	t.Parallel()
	const address = "new@example.test"
	dataDir := filepath.Join(t.TempDir(), "new", "archive")
	silent, held, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	defer held.Close()

	// It asks for nothing, so it ends even when stdin stays open and silent.
	ctx, cancel := context.WithTimeout(context.Background(), processTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, serverBinary, "account", "create", "--no-password", "--data-dir", dataDir, "New@example.test")
	// A file goes to the process as it is, so nothing here reads from it.
	cmd.Stdin = silent
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("account create --no-password with a silent stdin: %v\n%s", err, output)
	}
	want := "Created the account " + address + " without a password. Until you set one, it can sign in only through a provider.\n"
	if string(output) != want {
		t.Errorf("output = %q, want %q", output, want)
	}

	run := func(stdin string, args ...string) cliResult {
		t.Helper()
		return runCLI(t, cliOpts{stdin: stdin, args: append([]string{"account"}, args...)})
	}
	run("", "create", "--no-password", "--data-dir", dataDir, address).assertEnded(t, 1, "", msgAccountExists+"\n")
	run("", "create", "--no-password", "--data-dir", dataDir, "new.example.test").assertEnded(t, 1, "", msgInvalidAddress+"\n")

	server := startServer(t, dataDir)
	if status, _ := attemptSignIn(server, address, accountPassword); status != http.StatusUnauthorized {
		t.Errorf("sign in without a password set = %d, want 401", status)
	}
	run(accountPassword+"\n", "set-password", "--data-dir", dataDir, address).
		assertEnded(t, 0, "Set a new password for "+address+".\n", "")
	if status, token := attemptSignIn(server, address, accountPassword); status != http.StatusNoContent || token == "" {
		t.Errorf("sign in after set-password = %d, want 204 with a session", status)
	}
}

// The password is never an argument (contract). Each of these is a usage
// error, and none creates an account.
func TestAccountCreateBadArguments(t *testing.T) {
	dataDir := t.TempDir()
	tests := []struct {
		name string
		args []string
	}{
		{"password as an extra argument", []string{"account", "create", "--data-dir", dataDir, "admin@example.test", accountPassword}},
		{"no address", []string{"account", "create", "--data-dir", dataDir}},
		{"no data directory", []string{"account", "create", "admin@example.test"}},
		{"no subcommand", []string{"account"}},
		{"unknown subcommand", []string{"account", "delete", "--data-dir", dataDir, "admin@example.test"}},
		{"a password beside --no-password", []string{"account", "create", "--no-password", "--data-dir", dataDir, "admin@example.test", accountPassword}},
		{"--no-password without a data directory", []string{"account", "create", "--no-password", "admin@example.test"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := runCLI(t, cliOpts{stdin: accountPassword + "\n", args: tt.args})
			if res.code != 2 {
				t.Errorf("exit = %d, want 2", res.code)
			}
			if !strings.Contains(res.stderr, "mailarkiv account create --data-dir DIR EMAIL") {
				t.Errorf("stderr = %q, want the usage text", res.stderr)
			}
			if res.stdout != "" {
				t.Errorf("stdout = %q, want nothing", res.stdout)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(dataDir, "catalog.db")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a usage error created the catalog: %v", err)
	}
}

// Contract: the command refuses to run for anyone but the data directory's
// owner, so sudo can't leave root-owned catalog files behind.
func TestCheckOwner(t *testing.T) {
	tests := []struct {
		name       string
		dirUID     uint32
		currentUID int
		allowed    bool
	}{
		{"the owner", 1000, 1000, true},
		{"root on a user's directory", 1000, 0, false},
		{"a user on root's directory", 0, 1000, false},
		{"another user", 1000, 1001, false},
		{"root on root's directory", 0, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkOwner(tt.dirUID, tt.currentUID)
			if tt.allowed && err != nil {
				t.Fatalf("checkOwner(%d, %d) = %v, want nil", tt.dirUID, tt.currentUID, err)
			}
			if !tt.allowed && err == nil {
				t.Fatalf("checkOwner(%d, %d) = nil, want an error", tt.dirUID, tt.currentUID)
			}
		})
	}
}

// set-password works while the server runs, ends the account's sessions at
// once, and lifts a sign-in block.
func TestAccountSetPassword(t *testing.T) {
	t.Parallel()
	dataDir := filepath.Join(t.TempDir(), "archive")
	if res := runCLI(t, cliOpts{
		stdin: accountPassword + "\n",
		args:  []string{"account", "create", "--data-dir", dataDir, "Admin@example.test"},
	}); res.code != 0 {
		t.Fatalf("account create: exit %d, stderr %q", res.code, res.stderr)
	}
	server := startServer(t, dataDir)

	setPassword := func(t *testing.T, password, address string) {
		t.Helper()
		res := runCLI(t, cliOpts{
			stdin: password + "\n",
			args:  []string{"account", "set-password", "--data-dir", dataDir, address},
		})
		if res.code != 0 {
			t.Fatalf("exit = %d, want 0; stderr %q", res.code, res.stderr)
		}
		if res.stderr != "" {
			t.Errorf("stderr = %q, want nothing", res.stderr)
		}
		if strings.Count(res.stdout, "\n") != 1 || !strings.HasSuffix(res.stdout, "\n") || strings.TrimSpace(res.stdout) == "" {
			t.Errorf("stdout = %q, want one line", res.stdout)
		}
	}

	t.Run("ends the account's session at once", func(t *testing.T) {
		status, token := attemptSignIn(server, "admin@example.test", accountPassword)
		if status != http.StatusNoContent || token == "" {
			t.Fatalf("sign in = %d, want 204 with a session", status)
		}
		if response, body := server.request(http.MethodGet, "/api/session", "", token); response.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/session = %d %s, want 200", response.StatusCode, body)
		}

		setPassword(t, "a brand new password", "ADMIN@example.test")

		response, body := server.request(http.MethodGet, "/api/session", "", token)
		if response.StatusCode != http.StatusUnauthorized || body != `{"error":"no_session"}` {
			t.Fatalf("GET /api/session after set-password = %d %q, want 401 no_session", response.StatusCode, body)
		}
		if status, _ := attemptSignIn(server, "admin@example.test", accountPassword); status != http.StatusUnauthorized {
			t.Errorf("sign in with the old password = %d, want 401", status)
		}
		if status, _ := attemptSignIn(server, "admin@example.test", "a brand new password"); status != http.StatusNoContent {
			t.Errorf("sign in with the new password = %d, want 204", status)
		}
	})

	t.Run("lets a blocked address sign in at once", func(t *testing.T) {
		for i := 1; i <= 10; i++ {
			if status, _ := attemptSignIn(server, "admin@example.test", "wrong horse battery"); status != http.StatusUnauthorized {
				t.Fatalf("failure %d = %d, want 401", i, status)
			}
		}
		if status, _ := attemptSignIn(server, "admin@example.test", "a brand new password"); status != http.StatusTooManyRequests {
			t.Fatalf("sign in when blocked = %d, want 429", status)
		}

		setPassword(t, "a third password here", "admin@example.test")

		if status, token := attemptSignIn(server, "admin@example.test", "a third password here"); status != http.StatusNoContent || token == "" {
			t.Fatalf("sign in after set-password = %d, want 204 with a session", status)
		}
	})

	before := storedAccounts(t, dataDir)
	refusals := []struct {
		name    string
		stdin   string
		address string
		stderr  string
	}{
		{"no account", "a valid long password\n", "nobody@example.test", "No account has that email address.\n"},
		{"11-character password", "elevenchars\n", "admin@example.test", "Passwords must have at least 12 characters.\n"},
		{"oversize password", strings.Repeat("a", 4097) + "\n", "admin@example.test", "Passwords must be at most 4096 bytes.\n"},
		{"invalid UTF-8 password", accountPassword + "\xff\n", "admin@example.test", "Passwords must contain valid UTF-8 text.\n"},
		{"oversize address", accountPassword + "\n", strings.Repeat("a", 1012) + "@example.test", "Email addresses must be at most 1024 bytes.\n"},
		{"no password", "", "admin@example.test", "Passwords must have at least 12 characters.\n"},
		{"invalid address", "a valid long password\n", "admin.example.test", "That email address isn't valid.\n"},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			res := runCLI(t, cliOpts{
				stdin: tt.stdin,
				args:  []string{"account", "set-password", "--data-dir", dataDir, tt.address},
			})

			if res.code != 1 {
				t.Errorf("exit = %d, want 1", res.code)
			}
			if res.stderr != tt.stderr {
				t.Errorf("stderr = %q, want %q", res.stderr, tt.stderr)
			}
			if res.stdout != "" {
				t.Errorf("stdout = %q, want nothing", res.stdout)
			}
			after := storedAccounts(t, dataDir)
			if len(after) != len(before) || after["admin@example.test"] != before["admin@example.test"] {
				t.Fatalf("accounts changed: %v, then %v", before, after)
			}
		})
	}

	if status, _ := attemptSignIn(server, "admin@example.test", "a third password here"); status != http.StatusNoContent {
		t.Errorf("sign in after the refusals = %d, want 204: a refusal changed the password", status)
	}
}

// disable and enable work while the server runs, and a new password in between
// opens nothing.
func TestAccountDisableAndEnable(t *testing.T) {
	t.Parallel()
	const newPassword = "a brand new password"
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServer(t, dataDir)
	status, token := attemptSignIn(server, adminAddress, accountPassword)
	if status != http.StatusNoContent || token == "" {
		t.Fatalf("sign in = %d, want 204 with a session", status)
	}
	if response, body := server.request(http.MethodGet, "/api/session", "", token); response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/session = %d %s, want 200", response.StatusCode, body)
	}
	run := func(command, address, stdin string) cliResult {
		t.Helper()
		return runCLI(t, cliOpts{stdin: stdin, args: []string{"account", command, "--data-dir", dataDir, address}})
	}
	assertSignIn := func(password string, want int) {
		t.Helper()
		if status, _ := attemptSignIn(server, adminAddress, password); status != want {
			t.Errorf("sign in = %d, want %d", status, want)
		}
	}
	const (
		disabled    = "Disabled the account " + adminAddress + ". Its sessions have ended.\n"
		enabled     = "Enabled the account " + adminAddress + ". Its next provider sign-in is matched by address again.\n"
		notDisabled = "That account isn't disabled. Nothing changed.\n"
		noAccount   = "No account has that email address.\n"
		passwordSet = "Set a new password for " + adminAddress + ".\n"
		stillClosed = "The account is still disabled. To undo that, run mailarkiv account enable.\n"
	)

	run("enable", adminAddress, "").assertEnded(t, 1, "", notDisabled)
	run("disable", "nobody@example.test", "").assertEnded(t, 1, "", noAccount)
	run("enable", "nobody@example.test", "").assertEnded(t, 1, "", noAccount)
	if response, body := server.request(http.MethodGet, "/api/session", "", token); response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/session after the refusals = %d %s, want 200", response.StatusCode, body)
	}

	run("disable", "Admin@Example.test", "").assertEnded(t, 0, disabled, "")
	response, body := server.request(http.MethodGet, "/api/session", "", token)
	if response.StatusCode != http.StatusUnauthorized || body != `{"error":"no_session"}` {
		t.Errorf("GET /api/session after disable = %d %q, want 401 no_session", response.StatusCode, body)
	}
	assertSignIn(accountPassword, http.StatusUnauthorized)
	run("disable", adminAddress, "").assertEnded(t, 0, disabled, "")

	run("set-password", adminAddress, newPassword+"\n").assertEnded(t, 0, passwordSet+stillClosed, "")
	assertSignIn(newPassword, http.StatusUnauthorized)

	run("enable", "Admin@Example.test", "").assertEnded(t, 0, enabled, "")
	assertSignIn(newPassword, http.StatusNoContent)
	run("set-password", adminAddress, accountPassword+"\n").assertEnded(t, 0, passwordSet, "")
}

// disable and enable ask for nothing, so they end even when stdin stays open
// and silent.
func TestAccountDisableAndEnableReadNoInput(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	silent, held, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	defer held.Close()

	for _, command := range []string{"disable", "enable"} {
		ctx, cancel := context.WithTimeout(context.Background(), processTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, serverBinary, "account", command, "--data-dir", dataDir, adminAddress)
		// A file goes to the process as it is, so nothing here reads from it.
		cmd.Stdin = silent
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("account %s with a silent stdin: %v\n%s", command, err, output)
		}
	}
}

// Each of these ends before the catalog opens, so none creates one.
func TestAccountDisableAndEnableRefusals(t *testing.T) {
	for _, command := range []string{"disable", "enable"} {
		t.Run(command, func(t *testing.T) {
			dataDir := t.TempDir()
			missing := filepath.Join(dataDir, "missing")
			for _, tt := range []struct {
				name string
				args []string
			}{
				{"password as an extra argument", []string{"--data-dir", dataDir, adminAddress, accountPassword}},
				{"no address", []string{"--data-dir", dataDir}},
				{"no data directory", []string{adminAddress}},
				{"unknown flag", []string{"--force", "--data-dir", dataDir, adminAddress}},
			} {
				res := runCLI(t, cliOpts{args: append([]string{"account", command}, tt.args...)})
				if res.code != 2 || res.stdout != "" {
					t.Errorf("%s: exit = %d with stdout %q, want 2 and nothing", tt.name, res.code, res.stdout)
				}
				if !strings.Contains(res.stderr, "mailarkiv account "+command+" --data-dir DIR EMAIL") {
					t.Errorf("%s: stderr = %q, want the usage text", tt.name, res.stderr)
				}
			}

			run := func(dir, address string) cliResult {
				return runCLI(t, cliOpts{args: []string{"account", command, "--data-dir", dir, address}})
			}
			run(dataDir, "admin.example.test").assertEnded(t, 1, "", "That email address isn't valid.\n")
			run(otherUsersDir(t), adminAddress).assertEnded(t, 1, "", msgNotOwner+"\n")
			if res := run(missing, adminAddress); res.code != 1 || res.stdout != "" {
				t.Errorf("a missing data directory: exit = %d with stdout %q, want 1 and nothing", res.code, res.stdout)
			}
			if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
				t.Errorf("the refusals left %v, %v in the data directory, want nothing", entries, err)
			}
		})
	}
}

// Contract: the password is never an argument, and set-password doesn't create
// a data directory.
func TestAccountSetPasswordBadArguments(t *testing.T) {
	dataDir := t.TempDir()
	tests := []struct {
		name string
		args []string
	}{
		{"password as an extra argument", []string{"account", "set-password", "--data-dir", dataDir, "admin@example.test", accountPassword}},
		{"no address", []string{"account", "set-password", "--data-dir", dataDir}},
		{"no data directory", []string{"account", "set-password", "admin@example.test"}},
		{"--no-password", []string{"account", "set-password", "--no-password", "--data-dir", dataDir, "admin@example.test"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := runCLI(t, cliOpts{stdin: accountPassword + "\n", args: tt.args})
			if res.code != 2 {
				t.Errorf("exit = %d, want 2", res.code)
			}
			if !strings.Contains(res.stderr, "mailarkiv account set-password --data-dir DIR EMAIL") {
				t.Errorf("stderr = %q, want the usage text", res.stderr)
			}
			if res.stdout != "" {
				t.Errorf("stdout = %q, want nothing", res.stdout)
			}
		})
	}

	t.Run("a missing data directory", func(t *testing.T) {
		missing := filepath.Join(dataDir, "missing")
		res := runCLI(t, cliOpts{
			stdin: accountPassword + "\n",
			args:  []string{"account", "set-password", "--data-dir", missing, "admin@example.test"},
		})
		if res.code != 1 {
			t.Errorf("exit = %d, want 1; stderr %q", res.code, res.stderr)
		}
		if res.stdout != "" {
			t.Errorf("stdout = %q, want nothing", res.stdout)
		}
		if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("set-password created the data directory: %v", err)
		}
	})
}
