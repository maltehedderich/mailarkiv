package cli

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// The mailbox the double serves to the binary.
const (
	mailboxUser     = "anna@example.test"
	mailboxPassword = "MARKER-PW-4f1c"
)

// newProcessDouble runs a mail server for mailboxUser in the test process and
// writes its CA to a file, for the binary's SSL_CERT_FILE.
func newProcessDouble(t *testing.T) (double *imaptest.Server, caFile string) {
	t.Helper()
	double = newMailServer(t, mailboxUser, mailboxPassword)
	return double, writeCAs(t, double)
}

// newMailServer runs a mail server in the test process for user, who signs
// in with password.
func newMailServer(t *testing.T, user, password string) *imaptest.Server {
	t.Helper()
	double, err := imaptest.New(imaptest.Options{Security: imaptest.ImplicitTLS, User: user, Password: password})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := double.Close(); err != nil {
			t.Errorf("close the double: %v", err)
		}
	})
	return double
}

// writeCAs writes the CA of each double to one file, for the binary's
// SSL_CERT_FILE.
func writeCAs(t *testing.T, doubles ...*imaptest.Server) string {
	t.Helper()
	var pem []byte
	for _, double := range doubles {
		pem = append(pem, double.CAPEM()...)
	}
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem, 0o600); err != nil {
		t.Fatal(err)
	}
	return caFile
}

// createKey runs key create for dataDir with a path outside it, and returns
// the path.
func createKey(t *testing.T, dataDir string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key")
	res := runCLI(t, cliOpts{args: []string{"key", "create", "--data-dir", dataDir, path}})
	if res.code != 0 || res.stderr != "" {
		t.Fatalf("key create = %d, stderr %q", res.code, res.stderr)
	}
	want := "Created the key at " + path + ". Back it up apart from the data directory. " +
		"Without it, every IMAP password must be saved again, and every Google mailbox connected again.\n"
	if res.stdout != want {
		t.Errorf("key create printed %q, want %q", res.stdout, want)
	}
	return path
}

// sourceRequest is a POST /api/sources body for the double's mailbox.
func sourceRequest(t *testing.T, double *imaptest.Server, folders ...string) string {
	t.Helper()
	return sourceRequestFor(t, double, "Anna", mailboxUser, mailboxPassword, folders...)
}

// sourceRequestFor is a POST /api/sources body named name, for user's mailbox
// on the double.
func sourceRequestFor(t *testing.T, double *imaptest.Server, name, user, password string, folders ...string) string {
	t.Helper()
	host, port, err := net.SplitHostPort(double.Addr())
	if err != nil {
		t.Fatal(err)
	}
	number, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{
		"name":      name,
		"host":      host,
		"port":      number,
		"security":  "tls",
		"user_name": user,
		"password":  password,
		"folders":   folders,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// addSource posts body to /api/sources and returns the new source's ID.
func (p *serverProcess) addSource(token, body string) int64 {
	p.t.Helper()
	response, answer := p.request(http.MethodPost, "/api/sources", body, token)
	if response.StatusCode != http.StatusCreated {
		p.t.Fatalf("POST /api/sources = %d %s, want 201", response.StatusCode, answer)
	}
	var added sourceAnswer
	if err := json.Unmarshal([]byte(answer), &added); err != nil {
		p.t.Fatalf("the source isn't JSON: %q: %v", answer, err)
	}
	return added.ID
}

// sourceAnswer is the part of a source the process tests read.
type sourceAnswer struct {
	ID          int64 `json:"id"`
	LastSuccess *struct {
		At       string `json:"at"`
		Archived int    `json:"archived"`
	} `json:"last_success"`
}

func (p *serverProcess) source(token string, id int64) sourceAnswer {
	p.t.Helper()
	response, body := p.request(http.MethodGet, "/api/sources/"+strconv.FormatInt(id, 10), "", token)
	if response.StatusCode != http.StatusOK {
		p.t.Fatalf("GET /api/sources/%d = %d %s, want 200", id, response.StatusCode, body)
	}
	var source sourceAnswer
	if err := json.Unmarshal([]byte(body), &source); err != nil {
		p.t.Fatalf("the source isn't JSON: %q: %v", body, err)
	}
	return source
}

// waitForSuccessAfter polls the source until its last success is set and
// differs from previous, which may be empty.
func (p *serverProcess) waitForSuccessAfter(token string, id int64, previous string) sourceAnswer {
	p.t.Helper()
	deadline := time.Now().Add(processTimeout)
	for {
		source := p.source(token, id)
		if source.LastSuccess != nil && source.LastSuccess.At != previous {
			return source
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("source %d had no new successful sync within %s:\n%s", id, processTimeout, p.stderr())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// syncNow asks for a sync of the source at once.
func (p *serverProcess) syncNow(token string, id int64) {
	p.t.Helper()
	response, body := p.request(http.MethodPost, fmt.Sprintf("/api/sources/%d/sync", id), "", token)
	if response.StatusCode != http.StatusOK {
		p.t.Fatalf("POST /api/sources/%d/sync = %d %s, want 200", id, response.StatusCode, body)
	}
}

// waitForSyncFailure waits for the log line of a sync that failed with
// category.
func (p *serverProcess) waitForSyncFailure(category string) {
	p.t.Helper()
	p.waitForSyncFailureWithin(category, processTimeout)
}

// waitForSyncFailureWithin is waitForSyncFailure with its own limit.
func (p *serverProcess) waitForSyncFailureWithin(category string, limit time.Duration) {
	p.t.Helper()
	deadline := time.Now().Add(limit)
	for {
		for line := range strings.Lines(p.stderr()) {
			var entry struct {
				Msg      string `json:"msg"`
				Category string `json:"category"`
			}
			if json.Unmarshal([]byte(line), &entry) == nil && entry.Msg == "sync failed" && entry.Category == category {
				return
			}
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("no sync failed with %s within %s:\n%s", category, limit, p.stderr())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func doubleLogins(double *imaptest.Server) int {
	var n int
	for _, command := range double.Commands() {
		if command.Name == "LOGIN" {
			n++
		}
	}
	return n
}

// sourceState is the part of a source that shows how its syncs go.
type sourceState struct {
	ID      int64  `json:"id"`
	State   string `json:"state"`
	Failure *struct {
		Category string `json:"category"`
	} `json:"failure"`
}

// onlySource reads GET /api/sources, which must list one source.
func (p *serverProcess) onlySource(token string) sourceState {
	p.t.Helper()
	response, body := p.request(http.MethodGet, "/api/sources", "", token)
	if response.StatusCode != http.StatusOK {
		p.t.Fatalf("GET /api/sources = %d %s, want 200", response.StatusCode, body)
	}
	var answer struct {
		Sources []sourceState `json:"sources"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		p.t.Fatalf("the list isn't JSON: %q: %v", body, err)
	}
	if len(answer.Sources) != 1 {
		p.t.Fatalf("GET /api/sources = %s, want one source", body)
	}
	return answer.Sources[0]
}

// assertRetrying checks that the only source is Retrying after a failure
// with category.
func (p *serverProcess) assertRetrying(token, category string) {
	p.t.Helper()
	source := p.onlySource(token)
	if source.State != "retrying" || source.Failure == nil || source.Failure.Category != category {
		p.t.Errorf("source = %+v, want retrying with %s", source, category)
	}
}

// assertArchiveLogged checks for archive's line about a collected message it
// didn't store.
func assertArchiveLogged(t *testing.T, stderr, category string) {
	t.Helper()
	for _, entry := range logEntries(t, stderr) {
		if entry["msg"] == "collected message not stored" && entry["category"] == category {
			return
		}
	}
	t.Errorf("no collected message not stored line with %s:\n%s", category, stderr)
}

// The walking skeleton: add a source over HTTP, let the first sync run, and
// read every message back byte for byte.
func TestCollectFirstSync(t *testing.T) {
	t.Parallel()
	double, caFile := newProcessDouble(t)
	if err := double.AddFolder("Gesendete Objekte"); err != nil {
		t.Fatal(err)
	}
	received := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	folderOf := map[string]string{}
	for i, message := range []struct {
		folder string
		body   string
	}{
		{"INBOX", "From: ben@example.test\r\nSubject: First\r\n\r\nFirst message\r\n"},
		{"INBOX", "From: ben@example.test\r\nSubject: Second\r\n\r\nLF in the body\nonly\n"},
		{"Gesendete Objekte", "From: anna@example.test\r\nSubject: Sent\r\n\r\nNo final line break"},
	} {
		if _, err := double.AddMessage(message.folder, []byte(message.body), received.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
		folderOf[testutil.SHA256Hex([]byte(message.body))] = message.folder
	}
	dataDir := filepath.Join(t.TempDir(), "data")
	keyPath := createKey(t, dataDir)
	createAdmin(t, dataDir)
	server := startServerWith(t, serverOpts{dataDir: dataDir, keyFile: keyPath, caFile: caFile})
	_, token := attemptSignIn(server, adminAddress, accountPassword)

	response, body := server.request(http.MethodPost, "/api/sources", sourceRequest(t, double, "INBOX", "Gesendete Objekte"), token)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sources = %d %s, want 201", response.StatusCode, body)
	}
	var added sourceAnswer
	if err := json.Unmarshal([]byte(body), &added); err != nil {
		t.Fatal(err)
	}
	first := server.waitForSuccessAfter(token, added.ID, "")
	if first.LastSuccess.Archived != len(folderOf) {
		t.Errorf("the first sync archived %d, want %d", first.LastSuccess.Archived, len(folderOf))
	}

	response, body = server.request(http.MethodGet, "/api/messages", "", token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/messages = %d %s", response.StatusCode, body)
	}
	var page struct {
		Items []struct {
			ID          int64  `json:"id"`
			ContentHash string `json:"content_hash"`
			Latest      struct {
				SourceType string `json:"source_type"`
				Folder     string `json:"folder"`
			} `json:"latest"`
		} `json:"items"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != len(folderOf) {
		t.Fatalf("the list has %d messages, want %d: %s", page.Total, len(folderOf), body)
	}
	for _, item := range page.Items {
		folder, ok := folderOf[item.ContentHash]
		if !ok {
			t.Errorf("message %d isn't one the double holds", item.ID)
			continue
		}
		if item.Latest.SourceType != "imap_collection" || item.Latest.Folder != folder {
			t.Errorf("message %d latest = %+v, want a collection from %s", item.ID, item.Latest, folder)
		}
		response, original := server.request(http.MethodGet, "/api/messages/"+strconv.FormatInt(item.ID, 10)+"/original", "", token)
		if response.StatusCode != http.StatusOK || testutil.SHA256Hex([]byte(original)) != item.ContentHash {
			t.Errorf("message %d downloads with status %d and hash %s, want 200 and %s",
				item.ID, response.StatusCode, testutil.SHA256Hex([]byte(original)), item.ContentHash)
		}
	}

	t.Run("a restart syncs at start", func(t *testing.T) {
		stopServer(t, server)
		before := doubleLogins(double)

		restarted := startServerWith(t, serverOpts{dataDir: dataDir, keyFile: keyPath, caFile: caFile})
		_, token := attemptSignIn(restarted, adminAddress, accountPassword)
		again := restarted.waitForSuccessAfter(token, added.ID, first.LastSuccess.At)

		if got := doubleLogins(double); got != before+1 {
			t.Errorf("LOGIN count = %d, want %d", got, before+1)
		}
		if again.LastSuccess.Archived != 0 {
			t.Errorf("the sync at start archived %d, want 0", again.LastSuccess.Archived)
		}
	})
}

func TestUsageIncludesCollection(t *testing.T) {
	res := runCLI(t, cliOpts{})
	if !strings.Contains(res.stderr, "Usage:") {
		t.Fatalf("stderr holds no usage text: %q", res.stderr)
	}
	for _, command := range []string{
		"mailarkiv key create --data-dir DIR PATH",
		"mailarkiv key create --stdout",
		"--key-file PATH",
		"MAILARKIV_KEY_FILE",
	} {
		if !strings.Contains(res.stderr, command) {
			t.Errorf("the usage text is missing %q:\n%s", command, res.stderr)
		}
	}
}

// A storage or catalog failure while collecting fails the sync with its
// category, which the source shows, and leaves the checkpoint before the
// message. The failure events on the status screen are for imports, so it
// lists none. A restart without the fault archives the message.
func TestCollectStorageFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		faults   string
		category string
	}{
		{"temp-write=ENOSPC", "storage_full"},
		{"temp-write=EACCES", "storage_write_failed"},
		{"commit=EIO", "catalog_write_failed"},
	}
	for _, tt := range tests {
		t.Run(tt.faults, func(t *testing.T) {
			t.Parallel()
			c := newCollectCrash(t, tt.faults)
			faulty := startServerWith(t, serverOpts{dataDir: c.dataDir, keyFile: c.keyPath, caFile: c.caFile, faults: tt.faults})
			_, token := attemptSignIn(faulty, adminAddress, accountPassword)
			response, body := faulty.request(http.MethodPost, "/api/sources", sourceRequest(t, c.double, "INBOX"), token)
			if response.StatusCode != http.StatusCreated {
				t.Fatalf("POST /api/sources = %d %s, want 201", response.StatusCode, body)
			}
			faulty.waitForSyncFailure(tt.category)

			faulty.assertRetrying(token, tt.category)
			if failures := faulty.status(token).Failures; len(failures) != 0 {
				t.Errorf("failures = %+v, want none", failures)
			}
			stopServer(t, faulty)
			assertArchiveLogged(t, faulty.stderr(), tt.category)

			sourceID, lastUID := c.checkpoint(t)
			if lastUID != 0 {
				t.Errorf("last_uid = %d, want 0", lastUID)
			}

			server := startServerWith(t, serverOpts{dataDir: c.dataDir, keyFile: c.keyPath, caFile: c.caFile})
			server.waitForSuccessAfter(token, sourceID, "")
			if got, want := server.listedHashes(token), c.hashes(0, 1, 2); !slices.Equal(got, want) {
				t.Errorf("after a restart the list holds %v, want all three", got)
			}
		})
	}
}
