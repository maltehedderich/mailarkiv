package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const setupRequest = `{"email":"` + adminAddress + `","password":"` + accountPassword + `"}`

// Setup needs nothing but the running server, and stays closed after a restart.
func TestSetupInTheBrowser(t *testing.T) {
	dataDir := t.TempDir()
	server := startServer(t, dataDir)
	if response, body := server.get("/api/session"); response.StatusCode != http.StatusUnauthorized || body != `{"error":"no_session","setup":"open"}` {
		t.Fatalf("GET /api/session on a new archive = %d %s, want 401 with setup open", response.StatusCode, body)
	}
	response, body := server.request(http.MethodPost, "/api/setup", setupRequest, "")
	if response.StatusCode != http.StatusNoContent || len(response.Cookies()) != 1 {
		t.Fatalf("POST /api/setup = %d %s with %d cookies, want 204 with the session", response.StatusCode, body, len(response.Cookies()))
	}
	token := response.Cookies()[0].Value
	stopServer(t, server)

	server = startServer(t, dataDir)
	if response, body := server.request(http.MethodGet, "/api/messages", "", token); response.StatusCode != http.StatusOK {
		t.Errorf("GET /api/messages with setup's session = %d %s, want 200", response.StatusCode, body)
	}
	assertSetupClosed(t, server)
}

func assertSetupClosed(t *testing.T, server *serverProcess) {
	t.Helper()
	if response, body := server.get("/api/session"); response.StatusCode != http.StatusUnauthorized || strings.Contains(body, "setup") {
		t.Errorf("GET /api/session = %d %s, want 401 without setup", response.StatusCode, body)
	}
	if response, body := server.request(http.MethodPost, "/api/setup", setupRequest, ""); response.StatusCode != http.StatusForbidden || body != `{"error":"setup_closed"}` {
		t.Errorf("POST /api/setup = %d %s, want 403 setup_closed", response.StatusCode, body)
	}
}

// The account command closes setup on a running server too.
func TestAccountCreateClosesSetup(t *testing.T) {
	dataDir := t.TempDir()
	server := startServer(t, dataDir)
	createAdmin(t, dataDir)
	assertSetupClosed(t, server)
}

// Mail imported before the first account keeps setup closed.
func TestImportClosesSetup(t *testing.T) {
	dataDir := t.TempDir()
	server := startServer(t, dataDir)
	path := filepath.Join(t.TempDir(), "export.zip")
	if err := os.WriteFile(path, zipFile(t, "1.eml", faultMail("already here")), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := runCLI(t, cliOpts{args: []string{"import", "--data-dir", dataDir, "--source", "Old server", path}}); res.code != 0 {
		t.Fatalf("import = %d: %s", res.code, res.stderr)
	}
	assertSetupClosed(t, server)
}

// Setup makes an account with a password, so a server that refuses every
// password doesn't offer it.
func TestSetupNeedsPasswordSignIn(t *testing.T) {
	assertSetupClosed(t, startExtendedServerAs(t, t.TempDir(), extensionRefusesPasswords))

	server := startExtendedServer(t, t.TempDir())
	if response, body := server.request(http.MethodPost, "/api/setup", setupRequest, ""); response.StatusCode != http.StatusNoContent {
		t.Errorf("POST /api/setup beside a provider with passwords on = %d %s, want 204", response.StatusCode, body)
	}
}

func TestSetupCodeEnv(t *testing.T) {
	const code = "setup-code-marker-x7"
	t.Run("asks for the code and never logs it", func(t *testing.T) {
		server := startServerWith(t, serverOpts{dataDir: t.TempDir(), env: []string{setupCodeEnv + "=" + code}})
		if _, body := server.get("/api/session"); body != `{"error":"no_session","setup":"code_required"}` {
			t.Errorf("GET /api/session = %s, want setup with a code", body)
		}
		if response, body := server.request(http.MethodPost, "/api/setup", setupRequest, ""); response.StatusCode != http.StatusUnauthorized || body != `{"error":"invalid_code"}` {
			t.Errorf("POST /api/setup without the code = %d %s, want 401 invalid_code", response.StatusCode, body)
		}
		withCode := `{"code":"` + code + `",` + strings.TrimPrefix(setupRequest, "{")
		if response, body := server.request(http.MethodPost, "/api/setup", withCode, ""); response.StatusCode != http.StatusNoContent {
			t.Errorf("POST /api/setup with the code = %d %s, want 204", response.StatusCode, body)
		}
		stopServer(t, server)
		if strings.Contains(server.stderr(), code) {
			t.Errorf("the log has the code:\n%s", server.stderr())
		}
	})

	t.Run("stops the start when it's empty", func(t *testing.T) {
		for _, empty := range []string{"", " "} {
			res := runCLI(t, cliOpts{
				args: []string{"serve", "--data-dir", t.TempDir(), "--listen", "127.0.0.1:0"},
				env:  []string{setupCodeEnv + "=" + empty},
			})
			if res.code != exitFailed {
				t.Fatalf("serve with the code %q = %d, want %d:\n%s", empty, res.code, exitFailed, res.stderr)
			}
			entries := logEntries(t, res.stderr)
			last := entries[len(entries)-1]
			if last["msg"] != "startup failed" || last["cause"] != "setup_code" || last["error"] != "MAILARKIV_SETUP_CODE: the setup code is empty" {
				t.Errorf("the last log line = %v, want startup failed with cause setup_code and the variable's name", last)
			}
		}
	})
}
