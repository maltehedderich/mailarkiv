package cli

import (
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/identity"
	"github.com/maltehedderich/mailarkiv/internal/web"
)

// extendedEnv makes this test binary run as a server with extendForTest, the
// way a program built outside this repository does.
const extendedEnv = "MAILARKIV_TEST_EXTENDED"

func extendForTest(logger *slog.Logger, accounts *identity.Identity) []web.PublicRoute {
	logger.Info("extended")
	return []web.PublicRoute{{Path: "/api/test-sign-in", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, err := accounts.SignInVerified(r.Context(), adminAddress)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		web.SetSessionCookie(w, token)
	})}}
}

// An extension's route signs someone in without a password, and the session it
// starts opens the archive.
func TestExtensionSignsIn(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, "serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0")
	cmd.Env = append(os.Environ(), extendedEnv+"=1")
	server := startProcess(t, cmd)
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
