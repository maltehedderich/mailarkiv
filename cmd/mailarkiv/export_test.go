package main

import (
	"encoding/json"
	"net/http"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/testkit/exporttest"
)

// Built without a release version, the manifest names the build that wrote it
// as Go recorded it in the binary: a tag, a pseudo-version with the commit, or
// (devel).
func TestManifestVersion(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	attempt := tryImport(server.baseURL, token, faultMail("versioned"))
	if attempt.err != nil || attempt.status != http.StatusCreated {
		t.Fatalf("import = %d %s, %v; want 201", attempt.status, attempt.body, attempt.err)
	}
	_, address := startExport(t, server, token, []int64{parseImportAnswer(t, attempt.body).Message.ID})
	result := exporttest.Check(t, fetchExport(t, server, token, address))

	if got, want := result.Manifest.MailarkivVersion, moduleVersion(t, serverBinary); got != want {
		t.Errorf("mailarkiv_version = %q, want %q, which go version -m prints", got, want)
	}
	if code := server.stop(syscall.SIGTERM); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
}

// exportBody is a POST /api/exports body for ids.
func exportBody(t *testing.T, ids []int64) string {
	t.Helper()
	body, err := json.Marshal(map[string][]int64{"message_ids": ids})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// startExport starts an export of ids and returns its ID and file address.
func startExport(t *testing.T, server *serverProcess, token string, ids []int64) (id, address string) {
	t.Helper()
	response, body := server.request(http.MethodPost, "/api/exports", exportBody(t, ids), token)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/exports = %d %s, want 201", response.StatusCode, body)
	}
	var started struct {
		Export struct {
			ID          string `json:"id"`
			FileAddress string `json:"file_address"`
		} `json:"export"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil {
		t.Fatalf("the answer isn't JSON: %q: %v", body, err)
	}
	return started.Export.ID, started.Export.FileAddress
}

// fetchExport downloads a whole export file.
func fetchExport(t *testing.T, server *serverProcess, token, address string) []byte {
	t.Helper()
	response, file := server.request(http.MethodGet, address, "", token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d %s, want 200", address, response.StatusCode, file)
	}
	return []byte(file)
}

// moduleVersion reads the main module's version from the binary, as
// `go version -m` prints it.
func moduleVersion(t *testing.T, binary string) string {
	t.Helper()
	output, err := exec.Command("go", "version", "-m", binary).Output()
	if err != nil {
		t.Fatalf("go version -m: %v", err)
	}
	for line := range strings.SplitSeq(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[0] == "mod" && fields[1] == "github.com/maltehedderich/mailarkiv" {
			return fields[2]
		}
	}
	t.Fatalf("go version -m printed no line for the main module:\n%s", output)
	return ""
}
