package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

// extensionFails, as extendedEnv's value, makes the hook return an error.
const extensionFails = "fails"

func extendForTest(logger *slog.Logger, accounts *identity.Identity) (Additions, error) {
	if os.Getenv(extendedEnv) == extensionFails {
		return Additions{}, errors.New("TEST_PROVIDER_NAME is missing")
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
	return Additions{Provider: &web.ProviderSignIn{
		Passwords: true,
		Offer:     func() (web.ProviderOffer, bool) { return web.ProviderOffer{}, false },
		Routes:    []web.PublicRoute{{Path: "/api/test-sign-in", Handler: http.HandlerFunc(signIn)}},
	}}, nil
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

// An error from the hook stops the start before the server listens, and the log
// says what to look at.
func TestExtensionErrorStopsTheStart(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), processTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "serve", "--data-dir", t.TempDir(), "--listen", "127.0.0.1:0")
	cmd.Env = append(os.Environ(), extendedEnv+"="+extensionFails)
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
	if last.Level != "ERROR" || last.Msg != "startup failed" || last.Cause != "sign_in" || last.Error != "TEST_PROVIDER_NAME is missing" {
		t.Errorf("the last log line = %+v, want startup failed with cause sign_in and the error", last)
	}
	if bytes.Contains(output, []byte(`"`+msgListening+`"`)) {
		t.Errorf("the server listened:\n%s", output)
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
