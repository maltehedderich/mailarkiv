package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/identity"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/web"
)

// extendedEnv makes this test binary run as a server with extendForTest, the
// way a program built outside this repository does.
const extendedEnv = "MAILARKIV_TEST_EXTENDED"

// extensionFails, as extendedEnv's value, makes the hook return an error.
const extensionFails = "fails"

// extensionRefusesPasswords, as extendedEnv's value, turns password sign-in off.
const extensionRefusesPasswords = "no-passwords"

// extensionBadLog and extensionNoDays, as extendedEnv's value, give the access
// log a setting that the hook refuses, or that serve does.
const (
	extensionBadLog = "bad-access-log"
	extensionNoDays = "no-days"
)

func extendForTest(logger *slog.Logger, accounts *identity.Identity) (Additions, error) {
	days := 30
	switch os.Getenv(extendedEnv) {
	case extensionFails:
		return Additions{}, errors.New("TEST_PROVIDER_NAME is missing")
	case extensionBadLog:
		return Additions{}, fmt.Errorf("%w: TEST_DAYS isn't a number", ErrAccessLog)
	case extensionNoDays:
		days = 0
	}
	logger.Info("extended")
	signIn := func(w http.ResponseWriter, r *http.Request) {
		who := identity.ProviderIdentity{Issuer: "https://provider.example.test", Subject: "1"}
		token, err := accounts.LinkAndSignIn(r.Context(), who, adminAddress)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		web.SetSessionCookie(w, token)
	}
	return Additions{
		Provider: &web.ProviderSignIn{
			Passwords: os.Getenv(extendedEnv) != extensionRefusesPasswords,
			Offer:     func() (web.ProviderOffer, bool) { return web.ProviderOffer{}, false },
			Routes:    []web.PublicRoute{{Path: "/api/test-sign-in", Handler: http.HandlerFunc(signIn)}},
		},
		License: func() web.LicenseStatus {
			return web.LicenseStatus{State: web.LicenseValid, Expires: "2027-12-31"}
		},
		AccessLog: &AccessLog{Days: days, Open: func() bool { return true }},
		Background: func(ctx context.Context) {
			logger.Info("background started")
			<-ctx.Done()
			// Long enough for a server that doesn't wait to be gone by then.
			time.Sleep(100 * time.Millisecond)
			logger.Info("background ended")
		},
	}, nil
}

// startExtendedServer runs the server with extendForTest.
func startExtendedServer(t *testing.T, dataDir string) *serverProcess {
	t.Helper()
	return startExtendedServerAs(t, dataDir, "1")
}

// startExtendedServerAs is startExtendedServer with extendedEnv's value.
func startExtendedServerAs(t *testing.T, dataDir, value string) *serverProcess {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, "serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0")
	cmd.Env = append(os.Environ(), extendedEnv+"="+value)
	return startProcess(t, cmd)
}

// An extension's route signs someone in without a password, and the session it
// starts opens the archive and shows the extension's license.
func TestExtensionSignsIn(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startExtendedServer(t, dataDir)
	server.waitForLogLine("extended")

	response, body := server.get("/api/test-sign-in")
	if response.StatusCode != http.StatusOK || len(response.Cookies()) != 1 {
		t.Fatalf("the extension's route = %d %q with %d cookies, want 200 with the session", response.StatusCode, body, len(response.Cookies()))
	}
	token := response.Cookies()[0].Value

	if response, body := server.request(http.MethodGet, "/api/messages", "", token); response.StatusCode != http.StatusOK {
		t.Errorf("GET /api/messages with the session = %d %s, want 200", response.StatusCode, body)
	}
	if response, _ := server.get("/api/messages"); response.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /api/messages without a session = %d, want 401", response.StatusCode)
	}

	response, body = server.request(http.MethodGet, "/api/status", "", token)
	var status struct{ License map[string]any }
	if err := json.Unmarshal([]byte(body), &status); err != nil {
		t.Fatalf("GET /api/status = %d %s: %v", response.StatusCode, body, err)
	}
	if want := map[string]any{"state": "valid", "expires": "2027-12-31"}; !maps.Equal(status.License, want) {
		t.Errorf("license = %v, want %v", status.License, want)
	}
}

// An extension turns the access log on. A later start without it turns recording
// off, so the account commands don't go on adding records, and says so in the
// log. Neither start says it twice.
func TestExtensionTurnsOnTheAccessLog(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startExtendedServer(t, dataDir)
	response, _ := server.get("/api/test-sign-in")
	token := response.Cookies()[0].Value
	id := server.importMail(token, faultMail("recorded"))
	if response, body := server.request(http.MethodGet, fmt.Sprintf("/api/messages/%d/original", id), "", token); response.StatusCode != http.StatusOK {
		t.Fatalf("the download = %d %s, want 200", response.StatusCode, body)
	}
	assertActions(t, server, token, "access_log_open", "original_download", "message_import", "sign_in_provider", "recording_on")
	// An account command knows from the catalog that it has to leave a record.
	const second = "second@example.test"
	runAccount(t, dataDir, "create", "--no-password", second)
	runAccount(t, dataDir, "set-password", second)
	runAccount(t, dataDir, "disable", second)
	runAccount(t, dataDir, "enable", second)
	commands := []string{"account_enable", "account_disable", "account_set_password", "account_create"}
	first := append(slices.Clone(commands),
		"access_log_open", "original_download", "message_import", "sign_in_provider", "recording_on")
	stopServer(t, server)

	server = startServer(t, dataDir)
	if response, body := server.request(http.MethodGet, fmt.Sprintf("/api/messages/%d/original", id), "", token); response.StatusCode != http.StatusOK {
		t.Fatalf("the download without the extension = %d %s, want 200", response.StatusCode, body)
	}
	if response, body := server.request(http.MethodGet, "/api/access-log", "", token); response.StatusCode != http.StatusNotFound {
		t.Errorf("the access log without the extension = %d %s, want 404", response.StatusCode, body)
	}
	runAccount(t, dataDir, "disable", second)
	stopServer(t, server)
	stopServer(t, startServer(t, dataDir))
	stopServer(t, startExtendedServer(t, dataDir))

	server = startExtendedServer(t, dataDir)
	assertActions(t, server, token, append([]string{"access_log_open", "recording_on", "recording_off"}, first...)...)
}

// runAccount runs an account command, with a password on its input.
func runAccount(t *testing.T, dataDir, command string, args ...string) {
	t.Helper()
	res := runCLI(t, cliOpts{
		stdin: accountPassword + "\n",
		args:  append([]string{"account", command, "--data-dir", dataDir}, args...),
	})
	if res.code != 0 {
		t.Fatalf("account %s = %d: %s", command, res.code, res.stderr)
	}
}

// Old records go when the server starts, by the extension's number of days.
func TestOldAccessRecordsAreRemoved(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, days := range []int{31, 29} {
		if _, err := db.Writer.Exec(
			"INSERT INTO access_record (recorded_at, actor, account_id, action, outcome) VALUES (?, 'person', 1, ?, 'done')",
			time.Now().AddDate(0, 0, -days).UnixMilli(), fmt.Sprintf("%d days ago", days)); err != nil {
			t.Fatal(err)
		}
	}

	stopServer(t, startServer(t, dataDir))
	count := func() (count int) {
		t.Helper()
		if err := db.Reader.QueryRow("SELECT COUNT(*) FROM access_record WHERE action LIKE '%ago'").Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	if got := count(); got != 2 {
		t.Fatalf("%d old records after a start without the extension, want both", got)
	}

	server := startExtendedServer(t, dataDir)
	deadline := time.Now().Add(processTimeout)
	for count() != 1 {
		if time.Now().After(deadline) {
			t.Fatal("the oldest record is still there")
		}
		time.Sleep(10 * time.Millisecond)
	}
	response, _ := server.get("/api/test-sign-in")
	assertActions(t, server, response.Cookies()[0].Value, "access_log_open", "sign_in_provider", "recording_on", "29 days ago")
}

// assertActions checks what the access log shows, newest first.
func assertActions(t *testing.T, server *serverProcess, token string, want ...string) {
	t.Helper()
	response, body := server.request(http.MethodGet, "/api/access-log", "", token)
	var page struct{ Items []struct{ Action string } }
	if err := json.Unmarshal([]byte(body), &page); err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/access-log = %d %s: %v", response.StatusCode, body, err)
	}
	var got []string
	for _, item := range page.Items {
		got = append(got, item.Action)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the access log shows %v, want %v", got, want)
	}
}

// The background task runs as long as the server, which waits for it to end.
// Otherwise its last line could be lost.
func TestExtensionRunsInTheBackground(t *testing.T) {
	t.Parallel()
	server := startExtendedServer(t, t.TempDir())
	server.waitForLogLine("background started")
	if lines := server.logLines("background ended"); len(lines) != 0 {
		t.Fatalf("the task ended while the server runs: %v", lines)
	}
	stopServer(t, server)
	if lines := server.logLines("background ended"); len(lines) != 1 {
		t.Errorf("the server ended before the task did:\n%s", server.stderr())
	}
}

// An error from the hook stops the start before the server listens, and the log
// says what to look at. A number of days that no log can have does too.
func TestExtensionErrorStopsTheStart(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ value, cause, message string }{
		{extensionFails, "sign_in", "TEST_PROVIDER_NAME is missing"},
		{extensionBadLog, "access_log", "the access log's settings can't be used: TEST_DAYS isn't a number"},
		{extensionNoDays, "access_log", "the access log's settings can't be used: records can stay from 1 to 3650 days, not 0"},
	} {
		t.Run(tt.value, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), processTimeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, executable, "serve", "--data-dir", t.TempDir(), "--listen", "127.0.0.1:0")
			cmd.Env = append(os.Environ(), extendedEnv+"="+tt.value)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != exitFailed {
				t.Fatalf("serve = %v, want exit code %d:\n%s", err, exitFailed, output)
			}

			var last struct{ Level, Msg, Cause, Error string }
			lines := bytes.Split(bytes.TrimSpace(output), []byte("\n"))
			if err := json.Unmarshal(lines[len(lines)-1], &last); err != nil {
				t.Fatalf("the last log line isn't JSON: %v\n%s", err, output)
			}
			if last.Level != "ERROR" || last.Msg != "startup failed" || last.Cause != tt.cause || last.Error != tt.message {
				t.Errorf("the last log line = %+v, want startup failed with cause %s and %q", last, tt.cause, tt.message)
			}
			if bytes.Contains(output, []byte(`"`+msgListening+`"`)) {
				t.Errorf("the server listened:\n%s", output)
			}
		})
	}
}

// The public program has no route from outside.
func TestPublicProgramHasNoExtension(t *testing.T) {
	server := startServer(t, t.TempDir())
	if response, body := server.get("/api/test-sign-in"); response.StatusCode != http.StatusUnauthorized {
		t.Errorf("an extension's path = %d %s, want 401", response.StatusCode, body)
	}
	if lines := server.logLines("extended"); len(lines) != 0 {
		t.Errorf("the public program ran an extension: %v", lines)
	}
}
