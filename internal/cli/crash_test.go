package cli

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

const crashFileSize = 1 << 20

// crashFile is a synthetic message of 1 MiB. Each one differs, so no row can
// depend on bytes another row left behind.
func crashFile(point string) []byte {
	head := fmt.Sprintf("From: sender@example.test\r\nTo: admin@example.test\r\nSubject: Crash at %s\r\n\r\n", point)
	return append([]byte(head), bytes.Repeat([]byte("x"), crashFileSize-len(head))...)
}

// crashWithNoAnswer imports content on the faults binary with point set to
// kill. It fails unless the client gets no answer and SIGKILL ends the server.
// It returns the session token, which a restart keeps valid.
func crashWithNoAnswer(t *testing.T, dataDir, point string, content []byte) string {
	t.Helper()
	createAdmin(t, dataDir)
	server := startServerWith(t, serverOpts{dataDir: dataDir, faults: point + "=kill"})
	token := signInOverHTTP(t, server.baseURL, adminAddress)

	attempt := server.tryImport(token, content)
	if attempt.err == nil {
		t.Fatalf("the import answered %d %s, want no answer, because %s stops the server", attempt.status, attempt.body, point)
	}
	server.waitForKill()
	return token
}

// restart starts the default binary on what a crash left. Recovery finishes
// before the server listens, so comparing the blobs around the start shows
// whether it deleted or added any.
func restart(t *testing.T, dataDir string) *serverProcess {
	t.Helper()
	before := blobFiles(t, dataDir)
	server := startServer(t, dataDir)
	if after := blobFiles(t, dataDir); !slices.Equal(before, after) {
		t.Fatalf("a restart changed blobs/ from %v to %v", before, after)
	}
	return server
}

// assertImported imports content on a running server and checks the outcome and
// the history size the answer reports.
func assertImported(t *testing.T, server *serverProcess, token string, content []byte, status int, outcome string, importCount int) {
	t.Helper()
	attempt := server.tryImport(token, content)
	if attempt.err != nil {
		t.Fatalf("the import got no answer: %v", attempt.err)
	}
	if attempt.status != status {
		t.Fatalf("the import = %d %s, want %d", attempt.status, attempt.body, status)
	}
	answer := parseImportAnswer(t, attempt.body)
	if answer.Outcome != outcome {
		t.Errorf("outcome = %q, want %q", answer.Outcome, outcome)
	}
	if answer.Message == nil {
		t.Fatalf("the answer holds no message: %s", attempt.body)
	}
	wantHash := testutil.SHA256Hex(content)
	if answer.Message.ContentHash != wantHash || answer.Message.ObservationCount != importCount {
		t.Errorf("message = %+v, want hash %s and %d imports", answer.Message, wantHash, importCount)
	}
}

func assertNoProblems(t *testing.T, status statusAnswer) {
	t.Helper()
	if len(status.Unreferenced) != 0 {
		t.Errorf("unreferenced = %+v, want none", status.Unreferenced)
	}
	if len(status.Failures) != 0 {
		t.Errorf("failures = %+v, want none", status.Failures)
	}
}

// The server stops at each capture step, and what the archive holds after a
// restart must match what the client was told.
func TestCrashMatrix(t *testing.T) {
	t.Parallel()
	// Capture stopped before the original was stored.
	beforeStored := []struct {
		point string
		// leftover is whether the stop leaves a temp file for recovery to remove.
		leftover int
	}{
		{"before-temp-create", 0},
		{"mid-temp-write", 1},
		{"after-temp-fsync", 1},
	}
	for _, tt := range beforeStored {
		t.Run(tt.point, func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			token := crashWithNoAnswer(t, dataDir, tt.point, crashFile(tt.point))

			if left := tempFiles(t, dataDir); len(left) != tt.leftover {
				t.Fatalf("after the crash tmp/ holds %v, want %d files", left, tt.leftover)
			}
			if blobs := blobFiles(t, dataDir); len(blobs) != 0 {
				t.Fatalf("after the crash blobs/ holds %v, want nothing", blobs)
			}

			server := restart(t, dataDir)

			assertNoTempFiles(t, dataDir)
			server.assertNothingListed(token)
			status := server.status(token)
			assertNoProblems(t, status)
			if status.Recovery.TempFilesRemoved != tt.leftover || status.Recovery.TempFilesNotRemoved != 0 {
				t.Errorf("recovery = %+v, want %d temp files removed and none left", status.Recovery, tt.leftover)
			}
		})
	}

	// The original is stored, with no catalog entry and no confirmation.
	for _, point := range []string{"after-rename", "after-dir-fsync", "before-commit"} {
		t.Run(point, func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			content := crashFile(point)
			token := crashWithNoAnswer(t, dataDir, point, content)
			assertOneBlob(t, dataDir, content)

			server := restart(t, dataDir)

			assertNoTempFiles(t, dataDir)
			assertOneBlob(t, dataDir, content)
			server.assertNothingListed(token)
			status := server.status(token)
			want := []unreferencedEntry{{ContentHash: testutil.SHA256Hex(content), Size: crashFileSize}}
			if !slices.Equal(status.Unreferenced, want) {
				t.Errorf("unreferenced = %+v, want %+v", status.Unreferenced, want)
			}
			if status.Recovery.UnreferencedFound != 1 {
				t.Errorf("recovery found %d unreferenced originals, want 1", status.Recovery.UnreferencedFound)
			}

			assertImported(t, server, token, content, http.StatusCreated, "archived", 1)

			assertOneBlob(t, dataDir, content)
			server.assertListedOnce(token, content, 1)
			assertNoProblems(t, server.status(token))
			assertNoTempFiles(t, dataDir)
		})
	}

	// The entry is durable, and the answer never came.
	t.Run("after-commit", func(t *testing.T) {
		t.Parallel()
		dataDir := t.TempDir()
		content := crashFile("after-commit")
		token := crashWithNoAnswer(t, dataDir, "after-commit", content)

		server := restart(t, dataDir)

		assertNoTempFiles(t, dataDir)
		assertOneBlob(t, dataDir, content)
		server.assertListedOnce(token, content, 1)
		assertNoProblems(t, server.status(token))

		assertImported(t, server, token, content, http.StatusOK, "already_archived", 2)

		server.assertListedOnce(token, content, 2)
		assertOneBlob(t, dataDir, content)
		assertNoProblems(t, server.status(token))
	})

	// A confirmation the client received survives.
	t.Run("after-response", func(t *testing.T) {
		t.Parallel()
		dataDir := t.TempDir()
		content := crashFile("after-response")
		createAdmin(t, dataDir)
		crashing := startServerWith(t, serverOpts{dataDir: dataDir, faults: "after-response=kill"})
		token := signInOverHTTP(t, crashing.baseURL, adminAddress)

		attempt := crashing.tryImport(token, content)

		// The whole answer must arrive, though the server dies right after sending it.
		if attempt.err != nil {
			t.Fatalf("the client didn't get the whole answer: %v", attempt.err)
		}
		if attempt.status != http.StatusCreated {
			t.Fatalf("the import = %d %s, want 201", attempt.status, attempt.body)
		}
		answer := parseImportAnswer(t, attempt.body)
		if answer.Outcome != "archived" || answer.Message == nil {
			t.Fatalf("the answer = %s, want archived with its message", attempt.body)
		}
		crashing.waitForKill()

		server := restart(t, dataDir)

		assertNoTempFiles(t, dataDir)
		message := server.assertListedOnce(token, content, 1)
		if message.ID != answer.Message.ID {
			t.Errorf("listed ID = %d, want the confirmed ID %d", message.ID, answer.Message.ID)
		}
		response, body := server.request(http.MethodGet, fmt.Sprintf("/api/messages/%d/original", message.ID), "", token)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("the download = %d, want 200", response.StatusCode)
		}
		if !bytes.Equal([]byte(body), content) {
			t.Errorf("the download differs from the imported bytes (%d bytes, want %d)", len(body), len(content))
		}
		assertNoProblems(t, server.status(token))
	})

	// Recovery stopped partway gives the same result when it runs again.
	t.Run("recovery-after-temp-removal", func(t *testing.T) {
		t.Parallel()
		dataDir := t.TempDir()
		createAdmin(t, dataDir)
		content := crashFile("recovery-after-temp-removal")
		hash := seedBlob(t, dataDir, content)
		seedTempFile(t, dataDir)

		runFaultsUntilKilled(t, dataDir, "recovery-after-temp-removal=kill")

		// The stop came after the removal, so this run did reach that point.
		assertNoTempFiles(t, dataDir)
		assertOneBlob(t, dataDir, content)

		server := restart(t, dataDir)
		token := signInOverHTTP(t, server.baseURL, adminAddress)

		assertNoTempFiles(t, dataDir)
		assertOneBlob(t, dataDir, content)
		server.assertNothingListed(token)
		status := server.status(token)
		want := []unreferencedEntry{{ContentHash: hash, Size: crashFileSize}}
		if !slices.Equal(status.Unreferenced, want) {
			t.Errorf("unreferenced = %+v, want %+v", status.Unreferenced, want)
		}
		if len(status.Failures) != 0 {
			t.Errorf("failures = %+v, want none", status.Failures)
		}
	})
}

// A storage failure shows as Failed, lists nothing, leaves no partial file,
// and reaches the status and the log.
func TestStorageFailures(t *testing.T) {
	t.Parallel()
	const (
		storageFull  = "storage_full"
		storageWrite = "storage_write_failed"
		catalogWrite = "catalog_write_failed"
	)
	tests := []struct {
		fault  string
		status int
		reason string
		// noBlob is set where the failure comes before the rename. A failed
		// directory fsync comes after it, so that row leaves a whole blob.
		noBlob bool
		// blobKept is set when the original has been stored.
		blobKept bool
	}{
		{fault: "temp-create=ENOSPC", status: http.StatusInsufficientStorage, reason: storageFull, noBlob: true},
		{fault: "temp-write=ENOSPC", status: http.StatusInsufficientStorage, reason: storageFull, noBlob: true},
		{fault: "temp-fsync=ENOSPC", status: http.StatusInsufficientStorage, reason: storageFull, noBlob: true},
		{fault: "temp-create=EACCES", status: http.StatusInternalServerError, reason: storageWrite, noBlob: true},
		{fault: "temp-write=EACCES", status: http.StatusInternalServerError, reason: storageWrite, noBlob: true},
		{fault: "temp-fsync=EACCES", status: http.StatusInternalServerError, reason: storageWrite, noBlob: true},
		{fault: "rename=EACCES", status: http.StatusInternalServerError, reason: storageWrite, noBlob: true},
		{fault: "dir-fsync=EIO", status: http.StatusInternalServerError, reason: storageWrite},
		{fault: "commit=EIO", status: http.StatusInternalServerError, reason: catalogWrite, blobKept: true},
	}
	for _, tt := range tests {
		t.Run(tt.fault, func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			createAdmin(t, dataDir)
			server := startServerWith(t, serverOpts{dataDir: dataDir, faults: tt.fault})
			token := signInOverHTTP(t, server.baseURL, adminAddress)
			content := faultMail(tt.fault)

			attempt := server.tryImport(token, content)

			if attempt.err != nil {
				t.Fatalf("the import got no answer: %v", attempt.err)
			}
			if attempt.status != tt.status {
				t.Fatalf("the import = %d %s, want %d", attempt.status, attempt.body, tt.status)
			}
			answer := parseImportAnswer(t, attempt.body)
			if answer.Outcome != "failed" || answer.Reason != tt.reason {
				t.Errorf("the answer = %s, want outcome failed and reason %s", attempt.body, tt.reason)
			}
			if answer.Message != nil {
				t.Errorf("a failed import returned a message: %s", attempt.body)
			}

			server.assertNothingListed(token)
			assertNoTempFiles(t, dataDir)
			if tt.noBlob {
				if blobs := blobFiles(t, dataDir); len(blobs) != 0 {
					t.Errorf("blobs/ holds %v, want nothing", blobs)
				}
			}
			if tt.blobKept {
				assertOneBlob(t, dataDir, content)
			}

			failures := server.status(token).Failures
			if len(failures) != 1 || failures[0].Category != tt.reason || failures[0].At == "" {
				t.Errorf("failures = %+v, want one %s with a time", failures, tt.reason)
			}
			server.assertLogged(tt.reason)

			if !tt.blobKept {
				return
			}
			// The stored original is listed as unreferenced at the next start.
			next := restart(t, dataDir)
			nextToken := signInOverHTTP(t, next.baseURL, adminAddress)
			want := []unreferencedEntry{{ContentHash: testutil.SHA256Hex(content), Size: int64(len(content))}}
			if got := next.status(nextToken).Unreferenced; !slices.Equal(got, want) {
				t.Errorf("after a restart, unreferenced = %+v, want %+v", got, want)
			}
			next.assertNothingListed(nextToken)
		})
	}
}

// A failed catalog read records no failure event, because Catalog write
// failed means the original was stored. The client shows Unconfirmed.
func TestRowReadFailure(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServerWith(t, serverOpts{dataDir: dataDir, faults: "row-read=EIO"})
	token := signInOverHTTP(t, server.baseURL, adminAddress)

	attempt := server.tryImport(token, faultMail("row read"))

	if attempt.err != nil {
		t.Fatalf("the import got no answer: %v", attempt.err)
	}
	if attempt.status != http.StatusInternalServerError || attempt.body != `{"error":"internal_error"}` {
		t.Fatalf("the import = %d %s, want 500 internal_error", attempt.status, attempt.body)
	}
	server.assertNothingListed(token)
	assertNoTempFiles(t, dataDir)
	if blobs := blobFiles(t, dataDir); len(blobs) != 0 {
		t.Errorf("blobs/ holds %v, want nothing", blobs)
	}
	status := server.status(token)
	if len(status.Failures) != 0 {
		t.Errorf("failures = %+v, want none", status.Failures)
	}
	server.assertProblemCount(token, status)

	stopServer(t, server)
	var logged bool
	for _, entry := range logEntries(t, server.stderr()) {
		if entry["category"] != nil {
			t.Errorf("a log line records a failure event: %v", entry)
		}
		if entry["level"] == "ERROR" && entry["route"] == "POST /api/imports" && entry["error"] != nil {
			logged = true
		}
	}
	if !logged {
		t.Errorf("no error line names the route:\n%s", server.stderr())
	}
}

// Only the faults build obeys the setting, so what ships can't be made to crash
// through its environment.
func TestDefaultBuildIgnoresFaults(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServerWith(t, serverOpts{
		dataDir: dataDir,
		binary:  serverBinary,
		faults:  "after-rename=kill",
	})
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	content := faultMail("default build")

	attempt := server.tryImport(token, content)

	if attempt.err != nil {
		t.Fatalf("the import got no answer: %v", attempt.err)
	}
	if attempt.status != http.StatusCreated || parseImportAnswer(t, attempt.body).Outcome != "archived" {
		t.Fatalf("the import = %d %s, want 201 archived", attempt.status, attempt.body)
	}
	server.assertListedOnce(token, content, 1)
	stopServer(t, server)
}

// A read that fails after the check passed comes too late for an error page,
// so the connection ends and the browser reports a failed download. It still
// reaches the status and the log as a damaged original.
func TestDownloadReadFailure(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServerWith(t, serverOpts{dataDir: dataDir, faults: "download-read=EIO"})
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	content := faultMail("download read")
	id := server.importMail(token, content)

	// Sent by hand, because server.request fails the test on the broken body.
	request, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/messages/%d/original", server.baseURL, id), nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Cookie", "__Host-mailarkiv_session="+token)
	response, err := processClient.Do(request)
	if err != nil {
		t.Fatalf("the headers didn't arrive: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200: the check passed, and the read fails later", response.StatusCode)
	}
	if response.ContentLength != int64(len(content)) {
		t.Errorf("Content-Length = %d, want %d", response.ContentLength, len(content))
	}
	body, err := io.ReadAll(response.Body)
	if err == nil {
		t.Errorf("the body ended cleanly with %d of %d bytes, so a browser would save a short file", len(body), len(content))
	}

	failures := server.status(token).Failures
	if len(failures) != 1 {
		t.Fatalf("failures = %+v, want 1", failures)
	}
	if got := failures[0]; got.Category != "stored_original_damaged" ||
		got.MessageID == nil || *got.MessageID != id ||
		got.ContentHash == nil || *got.ContentHash != testutil.SHA256Hex(content) {
		t.Errorf("failure = %+v, want stored_original_damaged for message %d", got, id)
	}

	server.assertLogged("stored_original_damaged")
}

// collectCrashSize is each message's size, enough for capture to write it in
// more than one piece.
const collectCrashSize = 256 << 10

// collectCrash is a data directory with an account and a key, and a double
// whose INBOX holds three messages.
type collectCrash struct {
	double  *imaptest.Server
	caFile  string
	dataDir string
	keyPath string
	mail    [][]byte
	uids    []imap.UID
}

func newCollectCrash(t *testing.T, point string) *collectCrash {
	t.Helper()
	double, caFile := newProcessDouble(t)
	c := &collectCrash{double: double, caFile: caFile, dataDir: filepath.Join(t.TempDir(), "data")}
	for i := range 3 {
		head := fmt.Sprintf("From: ben@example.test\r\nSubject: Message %d at %s\r\n\r\n", i+1, point)
		body := append([]byte(head), bytes.Repeat([]byte("y"), collectCrashSize-len(head))...)
		uid, err := double.AddMessage("INBOX", body, time.Date(2026, 11, 4, 9, i, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		c.mail = append(c.mail, body)
		c.uids = append(c.uids, uid)
	}
	c.keyPath = createKey(t, c.dataDir)
	createAdmin(t, c.dataDir)
	return c
}

// addSource posts the double's mailbox. The first sync may kill the process
// before the answer arrives, so any answer, or none, is accepted.
func (c *collectCrash) addSource(t *testing.T, server *serverProcess, token string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, server.baseURL+"/api/sources", strings.NewReader(sourceRequest(t, c.double, "INBOX")))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Cookie", "__Host-mailarkiv_session="+token)
	client := &http.Client{Timeout: 10 * time.Second}
	if response, err := client.Do(request); err == nil {
		response.Body.Close()
	}
}

// checkpoint reads the source and INBOX's last UID from the catalog, while
// no server runs.
func (c *collectCrash) checkpoint(t *testing.T) (sourceID int64, lastUID imap.UID) {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(c.dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Reader.QueryRow(
		"SELECT s.id, f.last_uid FROM imap_source s JOIN imap_folder f ON f.source_id = s.id WHERE f.name = 'INBOX'").
		Scan(&sourceID, &lastUID); err != nil {
		t.Fatal(err)
	}
	return sourceID, lastUID
}

// collectedAnswer is the part of GET /api/sources/{id} this test reads.
type collectedAnswer struct {
	Collected int `json:"collected"`
}

func (p *serverProcess) collected(token string, id int64) int {
	p.t.Helper()
	response, body := p.request(http.MethodGet, fmt.Sprintf("/api/sources/%d", id), "", token)
	if response.StatusCode != http.StatusOK {
		p.t.Fatalf("GET /api/sources/%d = %d %s, want 200", id, response.StatusCode, body)
	}
	var answer collectedAnswer
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		p.t.Fatalf("the source isn't JSON: %q: %v", body, err)
	}
	return answer.Collected
}

func (c *collectCrash) hashes(indexes ...int) []string {
	var hashes []string
	for _, i := range indexes {
		hashes = append(hashes, testutil.SHA256Hex(c.mail[i]))
	}
	slices.Sort(hashes)
	return hashes
}

// The server stops at each step of collecting message 1. Before the next
// sync, the archive holds what the stop left. After it, the archive matches
// the double's mailbox, with one entry and one stored copy per message.
func TestCollectCrashMatrix(t *testing.T) {
	t.Parallel()
	tests := []struct {
		point string
		// faults is MAILARKIV_FAULTS. A kill stops the process; otherwise the
		// first sync fails with failedWith and the server stops normally.
		faults     string
		failedWith string
		// listed are the messages listed after the stop, by index in mail.
		listed []int
		// atMessage is whether the checkpoint after the stop is at message 1
		// rather than before it.
		atMessage bool
		// unreferenced is whether message 1's original is stored but not
		// listed after the stop.
		unreferenced bool
		// bodyFetches is how often the double served message 1's body by the
		// end.
		bodyFetches int
	}{
		{point: "before-temp-create", faults: "before-temp-create=kill", bodyFetches: 2},
		{point: "mid-temp-write", faults: "mid-temp-write=kill", bodyFetches: 2},
		{point: "after-temp-fsync", faults: "after-temp-fsync=kill", bodyFetches: 2},
		{point: "after-rename", faults: "after-rename=kill", unreferenced: true, bodyFetches: 2},
		{point: "after-dir-fsync", faults: "after-dir-fsync=kill", unreferenced: true, bodyFetches: 2},
		{point: "before-commit", faults: "before-commit=kill", unreferenced: true, bodyFetches: 2},
		{point: "after-commit", faults: "after-commit=kill", listed: []int{0}, bodyFetches: 2},
		{point: "after-checkpoint-commit", faults: "after-checkpoint-commit=kill", listed: []int{0}, atMessage: true, bodyFetches: 1},
		{point: "checkpoint-commit", faults: "checkpoint-commit=EIO", failedWith: "catalog_write_failed", listed: []int{0}, bodyFetches: 2},
	}
	for _, tt := range tests {
		t.Run(tt.faults, func(t *testing.T) {
			t.Parallel()
			c := newCollectCrash(t, tt.point)
			faulty := startServerWith(t, serverOpts{dataDir: c.dataDir, keyFile: c.keyPath, caFile: c.caFile, faults: tt.faults})
			_, token := attemptSignIn(faulty, adminAddress, accountPassword)
			c.addSource(t, faulty, token)
			if tt.failedWith == "" {
				faulty.waitForKill()
			} else {
				faulty.waitForSyncFailure(tt.failedWith)
				faulty.assertRetrying(token, tt.failedWith)
				stopServer(t, faulty)
			}

			sourceID, lastUID := c.checkpoint(t)
			want := imap.UID(0)
			if tt.atMessage {
				want = c.uids[0]
			}
			if lastUID != want {
				t.Errorf("after the stop last_uid = %d, want %d", lastUID, want)
			}

			// A restart without collection runs recovery and syncs nothing.
			recovered := startServer(t, c.dataDir)
			assertNoTempFiles(t, c.dataDir)
			if got, want := recovered.listedHashes(token), c.hashes(tt.listed...); !slices.Equal(got, want) {
				t.Errorf("after the stop the list holds %v, want %v", got, want)
			}
			status := recovered.status(token)
			var wantUnreferenced []unreferencedEntry
			if tt.unreferenced {
				wantUnreferenced = []unreferencedEntry{{ContentHash: testutil.SHA256Hex(c.mail[0]), Size: collectCrashSize}}
			}
			if !slices.Equal(status.Unreferenced, wantUnreferenced) {
				t.Errorf("after the stop unreferenced = %+v, want %+v", status.Unreferenced, wantUnreferenced)
			}
			stopServer(t, recovered)

			server := startServerWith(t, serverOpts{dataDir: c.dataDir, keyFile: c.keyPath, caFile: c.caFile})
			server.waitForSuccessAfter(token, sourceID, "")

			if got, want := server.listedHashes(token), c.hashes(0, 1, 2); !slices.Equal(got, want) {
				t.Errorf("after the sync the list holds %v, want all three", got)
			}
			if blobs := blobFiles(t, c.dataDir); len(blobs) != 3 {
				t.Errorf("blobs/ holds %d files, want 3", len(blobs))
			}
			for _, body := range c.mail {
				hash := testutil.SHA256Hex(body)
				stored, err := os.ReadFile(blobPath(c.dataDir, hash))
				if err != nil || !bytes.Equal(stored, body) {
					t.Errorf("the original of %s differs from the double's bytes: %v", hash, err)
				}
			}
			assertNoTempFiles(t, c.dataDir)
			if unreferenced := server.status(token).Unreferenced; len(unreferenced) != 0 {
				t.Errorf("after the sync unreferenced = %+v, want none", unreferenced)
			}
			if n := server.collected(token, sourceID); n != 3 {
				t.Errorf("collected = %d, want 3", n)
			}
			if got := c.double.BodyFetches("INBOX", c.uids[0]); got != tt.bodyFetches {
				t.Errorf("message 1's body was fetched %d times, want %d", got, tt.bodyFetches)
			}
		})
	}
}

// The server is killed at each step of a delivery to two sources. Whatever got
// a confirmation before is there, and once the sender has tried again,
// everything is there once, with one entry for each source.
func TestDeliverCrashMatrix(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		point string
		// listed is whether the message is listed after the crash, and
		// unreferenced whether only its original is there.
		listed, unreferenced bool
	}{
		{point: "before-temp-create"},
		{point: "mid-temp-write"},
		{point: "after-temp-fsync"},
		{point: "after-rename", unreferenced: true},
		{point: "after-dir-fsync", unreferenced: true},
		{point: "before-commit", unreferenced: true},
		{point: "after-commit", listed: true},
	} {
		t.Run(tt.point, func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			createAdmin(t, dataDir)
			confirmed := append(crashFile("nothing, before "+tt.point), "\r\n"...)
			content := append(crashFile(tt.point), "\r\n"...)

			first, addr := startSMTPServer(t, dataDir)
			token := signInOverHTTP(t, first.baseURL, adminAddress)
			sources := []smtpSourceAnswer{first.addSMTPSource(token, "Postfix"), first.addSMTPSource(token, "Exchange")}
			recipients := []string{testutil.SMTPAddress(sources[0].Address), testutil.SMTPAddress(sources[1].Address)}
			delivery := testutil.OpenSMTPDelivery(t, addr, "", recipients...)
			if err := delivery.SendMessage(confirmed); err != nil {
				t.Fatal(err)
			}
			if reply, err := delivery.Reply(); reply != smtpArchived {
				t.Fatalf("the first delivery got %q, %v; want %q", reply, err, smtpArchived)
			}
			// At once, so nothing written after the confirmation can help.
			if err := first.signal(syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			first.waitForKill()

			crashing, addr := startSMTPServerWith(t, serverOpts{dataDir: dataDir, faults: tt.point + "=kill"}, "temporary")
			delivery = testutil.OpenSMTPDelivery(t, addr, "", recipients...)
			// The server can be gone before all of it is sent.
			_ = delivery.SendMessage(content)
			if reply, err := delivery.Reply(); err == nil {
				t.Fatalf("the delivery got %q, want no reply, because %s stops the server", reply, tt.point)
			}
			crashing.waitForKill()

			recovered := restart(t, dataDir)
			assertNoTempFiles(t, dataDir)
			after := [][]byte{confirmed}
			if tt.listed {
				after = append(after, content)
			}
			recovered.assertDelivered(token, sources, after...)
			var unreferenced []unreferencedEntry
			if tt.unreferenced {
				unreferenced = []unreferencedEntry{{ContentHash: testutil.SHA256Hex(content), Size: int64(len(content))}}
			}
			if got := recovered.status(token).Unreferenced; !slices.Equal(got, unreferenced) {
				t.Errorf("after the crash unreferenced = %+v, want %+v", got, unreferenced)
			}
			stopServer(t, recovered)

			server, addr := startSMTPServer(t, dataDir)
			if got := testutil.DeliverSMTP(t, addr, "", recipients, content).Message; got != smtpArchived {
				t.Errorf("the retry got %q, want %q", got, smtpArchived)
			}

			server.assertDelivered(token, sources, confirmed, content)
			for _, message := range [][]byte{confirmed, content} {
				stored, err := os.ReadFile(blobPath(dataDir, testutil.SHA256Hex(message)))
				if err != nil || !bytes.Equal(stored, message) {
					t.Errorf("a stored original differs from what was sent: %v", err)
				}
			}
			if blobs := blobFiles(t, dataDir); len(blobs) != 2 {
				t.Errorf("blobs/ holds %v, want two files", blobs)
			}
			assertNoTempFiles(t, dataDir)
			assertNoProblems(t, server.status(token))
		})
	}
}

// importCrashSize is each entry's size, enough for capture to write it in
// more than one piece.
const importCrashSize = 256 << 10

// The import is killed at each capture step of its first entry. A normal
// rerun then leaves every entry archived once, with one history entry for
// the label, and a server start finds nothing amiss.
func TestImportCrashMatrix(t *testing.T) {
	t.Parallel()
	tests := []struct {
		point string
		// leftover is the temp files the kill leaves for a server start to
		// remove. The import itself never removes another run's files.
		leftover int
		// duplicates is the entries the killed run had already committed.
		duplicates int
	}{
		{"before-temp-create", 0, 0},
		{"mid-temp-write", 1, 0},
		{"after-temp-fsync", 1, 0},
		{"after-rename", 0, 0},
		{"after-dir-fsync", 0, 0},
		{"before-commit", 0, 0},
		{"after-commit", 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.point, func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			createAdmin(t, dataDir)
			var mail [][]byte
			tarBuilder := testutil.NewTar(t)
			var want []archiveImportRow
			for i := range 3 {
				head := fmt.Sprintf("From: sender@example.test\r\nSubject: Entry %d at %s\r\n\r\n", i+1, tt.point)
				content := append([]byte(head), bytes.Repeat([]byte("z"), importCrashSize-len(head))...)
				name := fmt.Sprintf("crash/%d.eml", i+1)
				mail = append(mail, content)
				tarBuilder.File(name, content)
				want = append(want, archiveImportRow{testutil.SHA256Hex(content), importLabel, "crash.tar.gz", name})
			}
			path := writeArchiveFile(t, "crash.tar.gz", tarBuilder.GzipBytes())

			killed := runCLI(t, cliOpts{
				faults: tt.point + "=kill",
				args:   []string{"import", "--data-dir", dataDir, "--source", importLabel, path},
			})

			assertKilled(t, killed.state, killed.stderr)
			if killed.stdout != "" {
				t.Errorf("the killed import printed %q", killed.stdout)
			}

			importFileInto(t, dataDir, path).assertEnded(t, 0, counts(len(mail)-tt.duplicates, tt.duplicates, 0), wantChecking)

			assertStored(t, dataDir, mail...)
			messages, observations, imports := catalogCounts(t, dataDir)
			if messages != len(mail) || observations != len(mail) || !slices.Equal(imports, want) {
				t.Errorf("the catalog holds %d messages, %d history entries, and imports %v; want %d, %d, and %v",
					messages, observations, imports, len(mail), len(mail), want)
			}
			if left := tempFiles(t, dataDir); len(left) != tt.leftover {
				t.Errorf("tmp/ holds %v, want %d files", left, tt.leftover)
			}

			server := restart(t, dataDir)
			token := signInOverHTTP(t, server.baseURL, adminAddress)
			status := server.status(token)
			assertNoProblems(t, status)
			if status.Recovery.TempFilesRemoved != tt.leftover || status.Recovery.UnreferencedFound != 0 {
				t.Errorf("recovery = %+v, want %d temp files removed and nothing unreferenced", status.Recovery, tt.leftover)
			}
			assertNoTempFiles(t, dataDir)
			stopServer(t, server)
		})
	}
}

// crashSetup is how a crash matrix row's data directory gets to the point
// where the faults binary starts.
type crashSetup int

const (
	// unprocessed leaves the three messages for processing.
	unprocessed crashSetup = iota
	// processedOnly has them processed and no index yet.
	processedOnly
	// indexed has them in an active index, and the faults binary starts a
	// rebuild.
	indexed
)

// crashRow is one stop point. before checks the catalog and the index
// directories after the faults binary died, and after checks them once the
// default binary has indexed every message. Both get what before kept.
type crashRow struct {
	point  string
	setup  crashSetup
	before func(t *testing.T, dataDir string, c indexCatalog) (kept any)
	after  func(t *testing.T, dataDir string, server *serverProcess, kept any)
}

// rebuildKept is what a rebuild row remembers from before the restart.
type rebuildKept struct {
	old, building int64
	segments      []indexSegment
}

// assertRebuilding checks that the rebuild runs, the old index is still
// active, and the new one holds every message at its cursor.
func assertRebuilding(t *testing.T, dataDir string, c indexCatalog) any {
	t.Helper()
	active, building := c.withRole(t, "active"), c.withRole(t, "building")
	if !building.rebuildID.Valid || c.outcomes[building.rebuildID.Int64].Valid {
		t.Errorf("building %+v with rebuilds %v, want a running rebuild", building, c.outcomes)
	}
	if building.cursor != c.highest {
		t.Errorf("the rebuild's cursor is %d, want the batch's last, %d", building.cursor, c.highest)
	}
	segments := indexSegments(t, dataDir, building.id)
	if documents(segments) != 3 {
		t.Errorf("the rebuild's index holds %+v, want 3 documents", segments)
	}
	return rebuildKept{old: active.id, building: building.id, segments: segments}
}

// assertRebuildFinished checks that the restarted server finished the
// rebuild without sending what it had again, and removed the old index.
func assertRebuildFinished(t *testing.T, dataDir string, server *serverProcess, kept rebuildKept) {
	t.Helper()
	server.waitForLogLine("rebuild finished")
	c := readIndexCatalog(t, dataDir)
	if active := c.withRole(t, "active"); active.id != kept.building || len(c.generations) != 1 {
		t.Errorf("generations %+v, want only %d, active", c.generations, kept.building)
	}
	for id, outcome := range c.outcomes {
		if outcome.String != "finished" {
			t.Errorf("rebuild %d ended %+v, want finished", id, outcome)
		}
	}
	assertNotSentAgain(t, dataDir, kept.building, kept.segments)
	waitForNoDir(t, indexDir(dataDir, kept.old))
}

// assertNotSentAgain checks that a generation still holds the segments it
// had, with none of their documents deleted, so no batch was sent again.
func assertNotSentAgain(t *testing.T, dataDir string, generation int64, before []indexSegment) {
	t.Helper()
	after := indexSegments(t, dataDir, generation)
	if !slices.EqualFunc(before, after, func(a, b indexSegment) bool {
		return a.ID == b.ID && a.MaxDoc == b.MaxDoc && b.Deletes == nil
	}) {
		t.Errorf("segments went from %+v to %+v, want the same and none deleted", before, after)
	}
}

// waitForNoDir waits for a directory to be removed.
func waitForNoDir(t *testing.T, dir string) {
	t.Helper()
	deadline := time.Now().Add(processTimeout)
	for {
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s still there after %s", dir, processTimeout)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

var crashRows = []crashRow{
	{
		point: "after-processing-commit",
		setup: unprocessed,
		before: func(t *testing.T, dataDir string, c indexCatalog) any {
			if c.processed != 1 {
				t.Errorf("%d messages processed, want 1", c.processed)
			}
			for _, g := range c.generations {
				if g.cursor != 0 {
					t.Errorf("generation %+v, want cursor 0", g)
				}
			}
			return nil
		},
	},
	{
		point: "after-index-send",
		setup: processedOnly,
		before: func(t *testing.T, dataDir string, c indexCatalog) any {
			building := c.withRole(t, "building")
			// The search process died with the server, before it committed.
			if segments := indexSegments(t, dataDir, building.id); building.cursor != 0 || len(segments) != 0 {
				t.Errorf("generation %+v holds %+v, want cursor 0 and nothing committed", building, segments)
			}
			return building.id
		},
		after: func(t *testing.T, dataDir string, _ *serverProcess, kept any) {
			if segments := indexSegments(t, dataDir, kept.(int64)); documents(segments) != 3 {
				t.Errorf("the index holds %+v, want 3 documents", segments)
			}
		},
	},
	{
		point: "after-index-commit",
		setup: processedOnly,
		before: func(t *testing.T, dataDir string, c indexCatalog) any {
			building := c.withRole(t, "building")
			segments := indexSegments(t, dataDir, building.id)
			if building.cursor != 0 || documents(segments) != 3 {
				t.Errorf("generation %+v holds %+v, want cursor 0 and the batch's 3 documents", building, segments)
			}
			return rebuildKept{building: building.id, segments: segments}
		},
		after: func(t *testing.T, dataDir string, _ *serverProcess, kept any) {
			// The batch sent again deleted every document of the first
			// commit, so that segment is gone and 3 documents are left.
			k := kept.(rebuildKept)
			segments := indexSegments(t, dataDir, k.building)
			if documents(segments) != 3 || slices.ContainsFunc(segments, func(s indexSegment) bool { return s.ID == k.segments[0].ID }) {
				t.Errorf("the index holds %+v, want 3 documents and not %s", segments, k.segments[0].ID)
			}
		},
	},
	{
		point: "after-cursor-commit",
		setup: processedOnly,
		before: func(t *testing.T, dataDir string, c indexCatalog) any {
			building := c.withRole(t, "building")
			if building.cursor != 3 || c.highest != 3 {
				t.Errorf("generation %+v with highest %d, want cursor 3", building, c.highest)
			}
			return rebuildKept{building: building.id, segments: indexSegments(t, dataDir, building.id)}
		},
		after: func(t *testing.T, dataDir string, _ *serverProcess, kept any) {
			k := kept.(rebuildKept)
			assertNotSentAgain(t, dataDir, k.building, k.segments)
		},
	},
	{
		point:  "rebuild-after-cursor-commit",
		setup:  indexed,
		before: assertRebuilding,
		after: func(t *testing.T, dataDir string, server *serverProcess, kept any) {
			assertRebuildFinished(t, dataDir, server, kept.(rebuildKept))
		},
	},
	{
		point:  "before-swap-commit",
		setup:  indexed,
		before: assertRebuilding,
		after: func(t *testing.T, dataDir string, server *serverProcess, kept any) {
			assertRebuildFinished(t, dataDir, server, kept.(rebuildKept))
		},
	},
	{
		point: "after-swap-commit",
		setup: indexed,
		before: func(t *testing.T, dataDir string, c indexCatalog) any {
			active := c.withRole(t, "active")
			if !active.rebuildID.Valid || c.outcomes[active.rebuildID.Int64].String != "finished" || len(c.generations) != 1 {
				t.Errorf("generations %+v with rebuilds %v, want only the rebuild's, active and finished", c.generations, c.outcomes)
			}
			return active.id
		},
		after: func(t *testing.T, dataDir string, _ *serverProcess, kept any) {
			// Startup removed the old index, so only the new one is left.
			entries, err := os.ReadDir(filepath.Join(dataDir, "index"))
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			if want := []string{strconv.FormatInt(kept.(int64), 10)}; !slices.Equal(names, want) {
				t.Errorf("index/ holds %v, want %v", names, want)
			}
		},
	},
}

// A crash at each stop point on the way from processing to a swapped index
// loses no message and indexes none twice.
func TestIndexCrashMatrix(t *testing.T) {
	t.Parallel()
	for _, row := range crashRows {
		t.Run(row.point, func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			createAdmin(t, dataDir)
			words := map[int64]string{}
			contents := [][]byte{indexMail("eintraga"), indexMail("eintragb"), indexMail("eintragc")}
			for i, id := range captureUnprocessed(t, dataDir, contents...) {
				words[id] = []string{"eintraga", "eintragb", "eintragc"}[i]
			}

			switch row.setup {
			case processedOnly:
				processWithoutIndexing(t, dataDir)
			case indexed:
				server := startServer(t, dataDir)
				token := signInOverHTTP(t, server.baseURL, adminAddress)
				server.waitForAllIndexed(token, sharedWord, 3)
				stopServer(t, server)
			}

			if row.setup == indexed {
				faults := startServerWith(t, serverOpts{dataDir: dataDir, faults: row.point + "=kill"})
				token := signInOverHTTP(t, faults.baseURL, adminAddress)
				faults.waitForState("available", "up_to_date")
				faults.startRebuild(token)
				faults.waitForKill()
			} else {
				// Processing and indexing start with the server, so the fault
				// can end it before it listens.
				runFaultsUntilKilled(t, dataDir, row.point+"=kill")
			}
			kept := row.before(t, dataDir, readIndexCatalog(t, dataDir))

			server := startServer(t, dataDir)
			token := signInOverHTTP(t, server.baseURL, adminAddress)
			server.waitForAllIndexed(token, sharedWord, 3)
			server.waitForState("available", "up_to_date")
			if row.after != nil {
				row.after(t, dataDir, server, kept)
			}
			server.assertEachFoundOnce(token, words)
		})
	}
}

// changeCatalog runs statements on the catalog, while no server runs.
func changeCatalog(t *testing.T, dataDir string, statements ...string) {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range statements {
		if _, err := db.Writer.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

// rereadProgress returns the messages whose result is a journaled message's
// and those waiting to be read again, while no server runs.
func rereadProgress(t *testing.T, dataDir string) (done, waiting []int64) {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for query, into := range map[string]*[]int64{
		"SELECT message_id FROM message_summary WHERE unwrapped = 1 ORDER BY message_id": &done,
		"SELECT message_id FROM reread ORDER BY message_id":                              &waiting,
	} {
		rows, err := db.Reader.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			*into = append(*into, id)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	return done, waiting
}

// After an upgrade, imported reports wait to be read again. A crash right
// after the first one is recorded loses none of the others and doesn't queue
// the first again. The next start finishes them, in the list and in search.
func TestRereadCrash(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	report, err := os.ReadFile(filepath.Join("..", "..", "internal", "mailparse", "testdata", "journal", "exchange.eml"))
	if err != nil {
		t.Fatal(err)
	}
	var reports [][]byte
	for n := range 3 {
		reports = append(reports, bytes.Replace(report, []byte("<report-exchange@"), fmt.Appendf(nil, "<report-%d@", n), 1))
	}
	ids := captureUnprocessed(t, dataDir, reports...)
	processWithoutIndexing(t, dataDir)

	// What an earlier version stored and indexed: the reports as received.
	changeCatalog(t, dataDir,
		fmt.Sprintf("UPDATE message SET list_date = %d", time.Date(2026, 11, 11, 8, 5, 0, 0, time.UTC).UnixMilli()),
		`UPDATE message_summary SET sender_name = 'Journal', sender_address = 'journaling@example.test',
			subject = 'Journalbericht Exchange', date_header = 'Wed, 11 Nov 2026 08:05:00 +0000', unwrapped = 0`)
	earlier := startServer(t, dataDir)
	token := signInOverHTTP(t, earlier.baseURL, adminAddress)
	earlier.waitForAllIndexed(token, "Journalbericht", len(ids))
	earlier.waitForAllIndexed(token, "Kranbahn", 0)
	stopServer(t, earlier)
	changeCatalog(t, dataDir, "INSERT INTO reread (message_id) SELECT id FROM message")

	runFaultsUntilKilled(t, dataDir, "after-processing-commit=kill")

	// Newest first, so the last import is done.
	done, waiting := rereadProgress(t, dataDir)
	if !slices.Equal(done, ids[2:]) || !slices.Equal(waiting, ids[:2]) {
		t.Fatalf("after the crash %v are read again and %v wait, want %v and %v", done, waiting, ids[2:], ids[:2])
	}

	server := restart(t, dataDir)
	token = signInOverHTTP(t, server.baseURL, adminAddress)
	deadline := time.Now().Add(processTimeout)
	for last := len(waiting); ; {
		status := server.status(token)
		assertNoProblems(t, status)
		left := status.Processing.Rereads
		if left > last {
			t.Fatalf("Status counts %d messages to read again after it counted %d", left, last)
		}
		if left == 0 {
			break
		}
		last = left
		if time.Now().After(deadline) {
			t.Fatalf("%d messages still wait to be read again after %s", left, processTimeout)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, total := server.messages(token); total != len(ids) {
		t.Errorf("the list holds %d messages, want %d", total, len(ids))
	}
	for _, id := range ids {
		response, body := server.request(http.MethodGet, fmt.Sprintf("/api/messages/%d/content", id), "", token)
		var content struct {
			Processing string          `json:"processing"`
			Subject    string          `json:"subject"`
			Journal    json.RawMessage `json:"journal"`
		}
		if err := json.Unmarshal([]byte(body), &content); err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("the content of message %d = %d %s, want 200", id, response.StatusCode, body)
		}
		if content.Processing != "processed" || content.Subject != "Angebot Werkhalle" || string(content.Journal) == "null" {
			t.Errorf("message %d shows as %s, want its journaled message", id, body)
		}
	}
	server.waitForAllIndexed(token, "Kranbahn", len(ids))
	server.waitForAllIndexed(token, "Journalbericht", 0)
	stopServer(t, server)
}

// deletionItem is a deletion's durable record: its stage, its outcome, and
// whether it still holds the original's hash.
type deletionItem struct {
	stage   string
	outcome sql.NullString
	hashed  bool
}

// deletionRecords reads every deletion item and the audit query's rows from
// a stopped server's catalog.
func deletionRecords(t *testing.T, dataDir string) (items []deletionItem, audit [][3]int64) {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Reader.Query("SELECT stage, outcome, blob IS NOT NULL FROM problem_item ORDER BY message_id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var item deletionItem
		if err := rows.Scan(&item.stage, &item.outcome, &item.hashed); err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	accepted, err := db.Reader.Query(`SELECT o.account_id, o.started_at, i.message_id
FROM problem_operation AS o
JOIN problem_item AS i ON i.operation_id = o.id
WHERE o.action = 'delete'
ORDER BY o.started_at, i.message_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Close()
	for accepted.Next() {
		var row [3]int64
		if err := accepted.Scan(&row[0], &row[1], &row[2]); err != nil {
			t.Fatal(err)
		}
		audit = append(audit, row)
	}
	if err := accepted.Err(); err != nil {
		t.Fatal(err)
	}
	return items, audit
}

// postDeletion sends a deletion and returns its status and body. A lost
// answer gives status 0.
func postDeletion(t *testing.T, baseURL, token, path, body string) (int, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, baseURL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Cookie", "__Host-mailarkiv_session="+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := (&http.Client{Timeout: 10 * time.Second}).Do(request)
	if err != nil {
		return 0, ""
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		return 0, ""
	}
	return response.StatusCode, string(answer)
}

// operationSnapshot reads GET /api/operations/{key}.
func operationSnapshot(t *testing.T, baseURL, token, key string) (int, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, baseURL+"/api/operations/"+key, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Cookie", "__Host-mailarkiv_session="+token)
	response, err := processClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(answer)
}

// deleteCrashStages is the durable stage each stop point leaves behind. No
// point before the last may leave the deletion done.
var deleteCrashStages = []struct {
	point string
	// stage is "" when nothing was accepted.
	stage string
	// unlinked means the original is already gone.
	unlinked bool
}{
	{"delete-before-commit", "", false},
	{"delete-after-commit", "remove", false},
	{"delete-after-index-commit", "remove", false},
	{"delete-after-index-ack", "unlink", false},
	{"delete-after-unlink", "unlink", true},
	{"delete-after-sync", "unlink", true},
	{"delete-after-done", "done", true},
}

// A crash at each durable step of a deletion, from the message sheet or from
// Processing problems, leaves the message whole or one deletion that the
// restarted server finishes. Nothing reports the deletion done early, the
// request key finds and replays it, and one audit row remains.
func TestDeleteCrashMatrix(t *testing.T) {
	t.Parallel()
	broken, err := os.ReadFile("../../internal/mailparse/testdata/malformed/broken-base64.eml")
	if err != nil {
		t.Fatal(err)
	}
	entries := []struct {
		name    string
		path    func(id int64) string
		request func(key string, id int64) string
	}{
		{"sheet", func(id int64) string { return fmt.Sprintf("/api/messages/%d/delete", id) },
			func(key string, _ int64) string { return fmt.Sprintf(`{"request_id":%q}`, key) }},
		{"problems", func(int64) string { return "/api/processing-problems/delete" },
			func(key string, id int64) string { return fmt.Sprintf(`{"request_id":%q,"message_ids":[%d]}`, key, id) }},
	}
	for _, entry := range entries {
		for _, row := range deleteCrashStages {
			t.Run(entry.name+"/"+row.point, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				createAdmin(t, dir)
				keep := indexMail("behalten")
				ids := captureUnprocessed(t, dir, keep, broken)
				target := ids[1]
				key := "crash-deletion-key-" + entry.name
				faults := startServerWith(t, serverOpts{dataDir: dir, faults: row.point + "=kill"})
				token := signInOverHTTP(t, faults.baseURL, adminAddress)
				faults.waitForAllIndexed(token, "Bericht", 1)
				sent := time.Now().UnixMilli()
				// The fault ends the process before or after the answer.
				if status, body := postDeletion(t, faults.baseURL, token, entry.path(target), entry.request(key, target)); status != 0 && status != http.StatusAccepted {
					t.Fatalf("the deletion = %d %s", status, body)
				}
				faults.waitForKill()
				killed := time.Now().UnixMilli()

				path := blobPath(dir, testutil.SHA256Hex(broken))
				items, _ := deletionRecords(t, dir)
				_, statErr := os.Stat(path)
				switch {
				case row.stage == "" && len(items) != 0:
					t.Fatalf("after the crash the catalog holds %+v, want nothing accepted", items)
				case row.stage != "" && (len(items) != 1 || items[0].stage != row.stage):
					t.Fatalf("after the crash the catalog holds %+v, want one item at %s", items, row.stage)
				case row.stage != "" && row.stage != "done" && (items[0].outcome.Valid || !items[0].hashed):
					t.Errorf("the pending item is %+v, want no outcome and its hash", items[0])
				case row.unlinked != errors.Is(statErr, fs.ErrNotExist):
					t.Errorf("after the crash at %s the original: %v", row.point, statErr)
				}

				server := startServer(t, dir)
				token = signInOverHTTP(t, server.baseURL, adminAddress)
				want := 0
				if row.stage == "" {
					want = 1
				}
				server.waitForAllIndexed(token, "Bericht", want)
				server.waitForAllIndexed(token, "behalten", 1)
				if data, err := os.ReadFile(blobPath(dir, testutil.SHA256Hex(keep))); err != nil || !bytes.Equal(keep, data) {
					t.Fatalf("unrelated original changed: %v", err)
				}
				if row.stage == "" {
					if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, broken) {
						t.Fatalf("uncommitted deletion: %v", err)
					}
					status, body := operationSnapshot(t, server.baseURL, token, key)
					if status != http.StatusNotFound || !strings.Contains(body, `"unknown_operation"`) {
						t.Errorf("the key after an uncommitted deletion = %d %s, want 404 unknown_operation", status, body)
					}
					return
				}
				done := fmt.Sprintf(`{"id":%q,"action":"delete","total":1,"done":1,"remaining":0,"original":0,"worker":0,"removed_ids":[%d]}`, key, target)
				deadline := time.Now().Add(processTimeout)
				for {
					status, body := operationSnapshot(t, server.baseURL, token, key)
					if status == http.StatusOK && body == done {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("the operation = %d %s, want %s", status, body, done)
					}
					time.Sleep(20 * time.Millisecond)
				}
				if status, body := postDeletion(t, server.baseURL, token, entry.path(target), entry.request(key, target)); status != http.StatusAccepted || body != done {
					t.Errorf("a replay of the key = %d %s, want 202 %s", status, body, done)
				}
				waitForNoDir(t, path)
				stopServer(t, server)
				items, audit := deletionRecords(t, dir)
				if len(items) != 1 || items[0] != (deletionItem{stage: "done", outcome: sql.NullString{String: "deleted", Valid: true}}) {
					t.Errorf("the finished items are %+v, want one done, deleted, without a hash", items)
				}
				// The first account is 1, and the acceptance time falls
				// between sending and the crash, in Unix milliseconds.
				if len(audit) != 1 || audit[0][0] != 1 || audit[0][1] < sent || audit[0][1] > killed || audit[0][2] != target {
					t.Errorf("the audit rows are %v, want one for account 1, accepted from %d to %d, and message %d", audit, sent, killed, target)
				}
			})
		}
	}
}

// A backup killed at any point leaves an output that restore refuses, and
// the next server start removes its temp files, because its lock is gone.
func TestBackupCrashMatrix(t *testing.T) {
	t.Parallel()
	dataDir, _ := seedArchive(t, 3, "absturz")
	for _, point := range []string{"backup-after-snapshot", "backup-blob-write", "backup-before-completion"} {
		t.Run(point, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "backup.tar")
			result := runCLI(t, cliOpts{faults: point + "=kill", args: []string{"backup", "--data-dir", dataDir, "--output", output}})
			assertKilled(t, result.state, result.stderr)
			content, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(content, []byte("backup-complete.json")) {
				t.Error("the killed backup's output holds a completion record")
			}
			if restored := restoreFrom(t, filepath.Join(t.TempDir(), "restored"), output); restored.code != 1 {
				t.Errorf("restore of the killed backup = %d, want 1:\n%s", restored.code, restored.stderr)
			}
		})
	}
	if left := tempFiles(t, dataDir); len(left) == 0 {
		t.Fatal("the killed backups left no temp files, so the restart checks nothing")
	}
	server := startServer(t, dataDir)
	stopServer(t, server)
	assertNoTempFiles(t, dataDir)
}

func TestBackupWriteFailures(t *testing.T) {
	t.Parallel()
	dataDir, _ := seedArchive(t, 3, "x")
	for _, tt := range []struct{ fault, reason string }{
		{"ENOSPC", "the disk is full"},
		{"EIO", "input/output error"},
	} {
		t.Run(tt.fault, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "backup.tar")
			result := runCLI(t, cliOpts{faults: "backup-blob-write=" + tt.fault, args: []string{"backup", "--data-dir", dataDir, "--output", output}})
			result.assertEnded(t, 1, "", "The backup stopped: "+tt.reason+".\n")
			assertNoTempFiles(t, dataDir)
		})
	}
}

// heldDataDir is an archive of five large originals, so a backup to a pipe
// nobody reads waits partway through.
func heldDataDir(t *testing.T) string {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	createAdmin(t, dataDir)
	builder := testutil.NewTar(t)
	for i := range 5 {
		builder.File(fmt.Sprintf("%d.eml", i+1), largeMail(i+1, "x"))
	}
	if result := importFileInto(t, dataDir, writeArchiveFile(t, "mail.tar", builder.Bytes())); result.code != 0 {
		t.Fatalf("import = %d: %s", result.code, result.stderr)
	}
	return dataDir
}

// stop sends signal to the held backup and waits for it to end without
// reading more.
func (h *heldBackup) stop(signal syscall.Signal) cliResult {
	h.t.Helper()
	if err := h.cmd.Process.Signal(signal); err != nil {
		h.t.Fatal(err)
	}
	waitErr := h.cmd.Wait()
	if _, ok := errors.AsType[*exec.ExitError](waitErr); waitErr != nil && !ok {
		h.t.Fatalf("backup: %v", waitErr)
	}
	return cliResult{code: h.cmd.ProcessState.ExitCode(), stderr: h.stderr.String(), state: h.cmd.ProcessState}
}

// A signal stops a backup even while it waits to write, and the backup
// removes its snapshot before it exits.
func TestBackupInterrupted(t *testing.T) {
	t.Parallel()
	dataDir := heldDataDir(t)
	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(signal.String(), func(t *testing.T) {
			result := startHeldBackup(t, serverBinary, dataDir).stop(signal)
			result.assertEnded(t, 1, "", "The backup stopped: it was interrupted.\n")
			assertNoTempFiles(t, dataDir)
		})
	}
}

// A reader that goes away stops the backup with a reason, not a silent
// SIGPIPE.
func TestBackupReaderGone(t *testing.T) {
	t.Parallel()
	dataDir := heldDataDir(t)
	held := startHeldBackup(t, serverBinary, dataDir)
	if err := held.stdout.Close(); err != nil {
		t.Fatal(err)
	}
	waitErr := held.cmd.Wait()
	if _, ok := errors.AsType[*exec.ExitError](waitErr); waitErr != nil && !ok {
		t.Fatalf("backup: %v", waitErr)
	}
	result := cliResult{code: held.cmd.ProcessState.ExitCode(), stderr: held.stderr.String()}
	result.assertEnded(t, 1, "", "The backup stopped: standard output was closed.\n")
	assertNoTempFiles(t, dataDir)
}

// A restore killed before it finishes leaves its marker, and the server
// refuses the directory. One killed after it removed the marker is done.
func TestRestoreCrashMatrix(t *testing.T) {
	t.Parallel()
	dataDir, _ := seedArchive(t, 3, "x")
	input := backupFile(t, dataDir)
	for _, point := range []string{"restore-after-marker", "restore-blob-write", "restore-after-catalog", "restore-before-unmark"} {
		t.Run(point, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "restored")
			result := runCLI(t, cliOpts{faults: point + "=kill", args: []string{"restore", "--data-dir", target, "--input", input}})
			assertKilled(t, result.state, result.stderr)
			if _, err := os.Stat(filepath.Join(target, ".restore-in-progress")); err != nil {
				t.Fatalf("the killed restore left no marker: %v", err)
			}
			assertRefusedUnfinished(t, runCLI(t, cliOpts{args: []string{"serve", "--data-dir", target, "--listen", "127.0.0.1:0"}}))
		})
	}

	t.Run("a full disk", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "restored")
		result := runCLI(t, cliOpts{faults: "restore-blob-write=ENOSPC", args: []string{"restore", "--data-dir", target, "--input", input}})
		result.assertEnded(t, 1, "", "The restore stopped: the disk is full.\n"+wantRestoreAgain)
		if _, err := os.Stat(filepath.Join(target, ".restore-in-progress")); err != nil {
			t.Errorf("the failed restore left no marker: %v", err)
		}
	})

	t.Run("killed after the marker is removed", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "restored")
		result := runCLI(t, cliOpts{faults: "restore-after-unmark=kill", args: []string{"restore", "--data-dir", target, "--input", input}})
		assertKilled(t, result.state, result.stderr)
		server := startServer(t, target)
		token := signInOverHTTP(t, server.baseURL, adminAddress)
		if _, total := server.messages(token); total != 3 {
			t.Errorf("the restored archive lists %d messages, want 3", total)
		}
	})
}
