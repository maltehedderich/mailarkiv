package cli

import (
	"bufio"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/smtp"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/exporttest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// Each marker sits in one place that mail content or an address could leak
// from. They're lowercase, so a check on a lowercased haystack also catches a
// copy whose case changed on the way.
const (
	// The account signs in and imports. Lowercase is the stored form.
	markerAccount = "accountmarkerq7z1@example.test"
	// A failed sign-in submits this address, which has no account.
	markerSignIn       = "signinmarkerw8j4@example.test"
	markerWrongPass    = "passwordmarkerr1n5"
	markerSubject      = "subjectmarkerx9v3"
	markerName         = "namemarkers5r2"
	markerFrom         = "frommarkerh2d6"
	markerTo           = "tomarkerm7c1"
	markerBody         = "bodymarkerz4p8"
	markerAttachment   = "attachmentmarkert6y2"
	markerFileName     = "filenamemarkerb3g9"
	markerFileNameFull = markerFileName + ".eml"
)

var markers = []string{
	markerAccount, markerSignIn, markerWrongPass, markerSubject, markerName, markerFrom,
	markerTo, markerBody, markerAttachment, markerFileName,
}

// markerMail is a synthetic message with a marker in its subject, the
// sender's name, both addresses, its body, and its attachment's name. The
// name is capitalized, as names are. n makes the bytes differ, so each
// import is new to the archive.
func markerMail(n int) []byte {
	return []byte(strings.Join([]string{
		"From: Namemarkers5r2 <" + markerFrom + "@example.test>",
		"To: " + markerTo + "@example.test",
		fmt.Sprintf("Subject: %s %d", markerSubject, n),
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="b"`,
		"",
		"--b",
		"Content-Type: text/plain; charset=utf-8",
		"",
		markerBody,
		"--b",
		"Content-Type: application/pdf",
		`Content-Disposition: attachment; filename="` + markerAttachment + `.pdf"`,
		"Content-Transfer-Encoding: base64",
		"",
		"JVBERi0xLjQK",
		"--b--",
		"",
	}, "\r\n"))
}

// importFailing imports one new marker message and expects it to fail with the
// status the contract gives this category.
func importFailing(n, status int) func(t *testing.T, server *serverProcess, token, dataDir string) {
	return func(t *testing.T, server *serverProcess, token, _ string) {
		t.Helper()
		attempt := server.tryImport(token, markerMail(n), markerFileNameFull)
		if attempt.err != nil || attempt.status != status {
			t.Fatalf("the import = %d %s %v, want %d", attempt.status, attempt.body, attempt.err, status)
		}
	}
}

// Every failure category reaches the status and the log with its time, and
// neither holds mail content, an account address, a password, or a session
// token.
func TestNoMarkersInLogOrStatus(t *testing.T) {
	dataDir := t.TempDir()
	createMarkerAccount(t, dataDir)

	// The faults setting is fixed for a process, and one setting can't force
	// both storage categories at the same point, so each run gets its own
	// start on the same data directory. The status covers only one start, so
	// each run checks its own categories.
	runs := []struct {
		faults string
		seed   func(t *testing.T, dataDir string)
		force  func(t *testing.T, server *serverProcess, token, dataDir string)
		want   []string
	}{
		{
			faults: "temp-remove=EACCES",
			seed:   func(t *testing.T, dataDir string) { seedTempFile(t, dataDir) },
			force:  forceStoredOriginalFailures,
			want:   []string{"temp_file_not_removed", "stored_original_missing", "stored_original_damaged"},
		},
		{faults: "temp-write=ENOSPC", force: importFailing(3, http.StatusInsufficientStorage), want: []string{"storage_full"}},
		{faults: "temp-write=EACCES", force: importFailing(4, http.StatusInternalServerError), want: []string{"storage_write_failed"}},
		{faults: "commit=EIO", force: importFailing(5, http.StatusInternalServerError), want: []string{"catalog_write_failed"}},
	}

	for _, run := range runs {
		t.Run(run.faults, func(t *testing.T) {
			if run.seed != nil {
				run.seed(t, dataDir)
			}
			started := time.Now().Truncate(time.Millisecond)
			server := startServerWith(t, serverOpts{dataDir: dataDir, faults: run.faults})
			token := signInOverHTTP(t, server.baseURL, markerAccount)

			// Submitted sign-in addresses must also stay out of logs.
			if status, _ := attemptSignIn(server, markerSignIn, markerWrongPass); status != http.StatusUnauthorized {
				t.Fatalf("a failed sign-in = %d, want 401", status)
			}

			run.force(t, server, token, dataDir)

			response, statusBody := server.request(http.MethodGet, "/api/status", "", token)
			if response.StatusCode != http.StatusOK {
				t.Fatalf("GET /api/status = %d %s, want 200", response.StatusCode, statusBody)
			}
			var status statusAnswer
			if err := json.Unmarshal([]byte(statusBody), &status); err != nil {
				t.Fatalf("the status isn't JSON: %q: %v", statusBody, err)
			}
			finished := time.Now()

			var categories []string
			for _, failure := range status.Failures {
				categories = append(categories, failure.Category)
				at, err := time.Parse(time.RFC3339Nano, failure.At)
				if err != nil || at.Before(started) || at.After(finished) {
					t.Errorf("%s at %q, want a time between %s and %s", failure.Category, failure.At, started, finished)
				}
				// These categories never repeat.
				if failure.Repeats != 1 || failure.LastAt != failure.At || failure.Detail != nil {
					t.Errorf("%+v, want 1 repeat, last_at equal to at, and no detail", failure)
				}
			}
			if !slices.Equal(categories, run.want) {
				t.Errorf("status failures = %v, want %v", categories, run.want)
			}
			server.assertProblemCount(token, status)

			stopServer(t, server)
			stderr := server.stderr()
			var logged []string
			for _, entry := range logEntries(t, stderr) {
				category, ok := entry["category"].(string)
				if !ok {
					continue
				}
				logged = append(logged, category)
				if at, ok := entry["time"].(string); !ok || at == "" {
					t.Errorf("the %s log line has no time: %v", category, entry)
				}
			}
			if !slices.Equal(logged, run.want) {
				t.Errorf("logged categories = %v, want %v:\n%s", logged, run.want, stderr)
			}

			secrets := append(slices.Clone(markers), accountPassword, token)
			for _, secret := range secrets {
				if strings.Contains(strings.ToLower(stderr), strings.ToLower(secret)) {
					t.Errorf("the log holds %q:\n%s", secret, stderr)
				}
				if strings.Contains(strings.ToLower(statusBody), strings.ToLower(secret)) {
					t.Errorf("the status holds %q: %s", secret, statusBody)
				}
			}
		})
	}

	// Each group has its own data directory, and a case in each waits out a
	// limit of 12 to 30 seconds, so the groups run side by side.
	for _, group := range []struct {
		name string
		test func(t *testing.T)
	}{
		{"collection", testCollectionMarkers},
		{"search", testSearchMarkers},
		{"export", testExportMarkers},
		{"archive import", testArchiveImportMarkers},
		{"journal reports", testJournalMarkers},
		{"deliveries", testDeliveryMarkers},
		{"backup and restore", testBackupRestoreMarkers},
		{"integrity check", testIntegrityMarkers},
	} {
		t.Run(group.name, func(t *testing.T) {
			t.Parallel()
			group.test(t)
		})
	}
}

// createMarkerAccount creates the account whose address is a marker.
func createMarkerAccount(t *testing.T, dataDir string) {
	t.Helper()
	res := runCLI(t, cliOpts{
		stdin: accountPassword + "\n",
		args:  []string{"account", "create", "--data-dir", dataDir, markerAccount},
	})
	if res.code != 0 {
		t.Fatalf("account create = %d: %s", res.code, res.stderr)
	}
}

// forceStoredOriginalFailures imports two marker messages, deletes the first's
// stored original and edits the second's, then downloads both. It breaks
// them only once both are processed and indexed, with the index's cursor
// saved. Otherwise processing or indexing reads a broken original too, now
// or after the next start, and records its own event. The search word is a
// marker, so the log is checked for it as well.
func forceStoredOriginalFailures(t *testing.T, server *serverProcess, token, dataDir string) {
	t.Helper()
	cases := []struct {
		change func(path string) error
		status int
	}{
		{change: os.Remove, status: http.StatusNotFound},
		{change: func(path string) error {
			return os.WriteFile(path, []byte("Subject: not the original\r\n\r\n"), 0o600)
		}, status: http.StatusInternalServerError},
	}
	ids := make([]int64, len(cases))
	for n := range cases {
		ids[n] = server.importMail(token, markerMail(n+1), markerFileNameFull)
	}
	server.waitForAllIndexed(token, markerSubject, len(cases))
	for n, tc := range cases {
		if err := tc.change(blobPath(dataDir, testutil.SHA256Hex(markerMail(n+1)))); err != nil {
			t.Fatal(err)
		}
		response, _ := server.request(http.MethodGet, fmt.Sprintf("/api/messages/%d/original", ids[n]), "", token)
		if response.StatusCode != tc.status {
			t.Fatalf("the download = %d, want %d", response.StatusCode, tc.status)
		}
	}
}

// Markers for collection. The mail is markerMail, with its own markers.
const (
	markerIMAPUser     = "usermarkerf3k8"
	markerIMAPAddress  = markerIMAPUser + "@example.test"
	markerIMAPPassword = "imappasswordmarkerv2q7"
	markerSourceName   = "sourcenamemarkerj6w3"
	markerFolder       = "foldermarkerc8n1"
	// The double's NO to LOGIN and BAD to UID SEARCH.
	markerReplyNo  = "noreplymarkerk9e5"
	markerReplyBad = "badreplymarkerd2u6"
)

// collectionMarkers must stay out of the status and the log. The status
// screen names each problem source, so the source name is checked in the
// log only.
var collectionMarkers = []string{
	markerIMAPUser, markerIMAPPassword, markerFolder, markerReplyNo, markerReplyBad,
	markerSubject, markerName, markerFrom, markerTo, markerBody, markerAttachment,
}

// markerMailbox is a data directory with an account and a key, and a double
// whose user name, password, folder, and mail hold markers. INBOX holds two
// messages and the marker folder one.
type markerMailbox struct {
	double  *imaptest.Server
	caFile  string
	dataDir string
	keyPath string
	inbox   []imap.UID
	// servers are the processes started on the data directory, in order.
	servers []*serverProcess
}

func newMarkerMailbox(t *testing.T) *markerMailbox {
	t.Helper()
	double := newMailServer(t, markerIMAPAddress, markerIMAPPassword)
	if err := double.AddFolder(markerFolder); err != nil {
		t.Fatal(err)
	}
	m := &markerMailbox{double: double, caFile: writeCAs(t, double), dataDir: filepath.Join(t.TempDir(), "data")}
	for i, folder := range []string{"INBOX", "INBOX", markerFolder} {
		uid, err := double.AddMessage(folder, markerMail(10+i), time.Date(2026, 11, 5, 9, i, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		if folder == "INBOX" {
			m.inbox = append(m.inbox, uid)
		}
	}
	m.keyPath = createKey(t, m.dataDir)
	createAdmin(t, m.dataDir)
	return m
}

// start runs the binary on the data directory with keyPath, or the faults
// build when faults isn't empty.
func (m *markerMailbox) start(t *testing.T, keyPath, faults string) *serverProcess {
	t.Helper()
	server := startServerWith(t, serverOpts{
		dataDir: m.dataDir,
		keyFile: keyPath,
		caFile:  m.caFile,
		faults:  faults,
	})
	m.servers = append(m.servers, server)
	return server
}

// forcer makes a category happen after the source's first sync, and returns
// the server and session to read from.
type forcer func(t *testing.T, m *markerMailbox, server *serverProcess, token string, id int64) (*serverProcess, string)

// syncFailing changes the double, asks for a sync, and waits until it fails
// with category.
func syncFailing(category string, change func(t *testing.T, m *markerMailbox)) forcer {
	return func(t *testing.T, m *markerMailbox, server *serverProcess, token string, id int64) (*serverProcess, string) {
		t.Helper()
		change(t, m)
		server.syncNow(token, id)
		// The connect limit alone is 30 seconds.
		server.waitForSyncFailureWithin(category, 2*processTimeout)
		return server, token
	}
}

// syncPassing changes the double, asks for a sync, and waits until it
// succeeds.
func syncPassing(change func(t *testing.T, m *markerMailbox)) forcer {
	return func(t *testing.T, m *markerMailbox, server *serverProcess, token string, id int64) (*serverProcess, string) {
		t.Helper()
		previous := server.source(token, id).LastSuccess.At
		change(t, m)
		server.syncNow(token, id)
		server.waitForSuccessAfter(token, id, previous)
		return server, token
	}
}

// restartWithAnotherKey stops the server and starts it with a new key.
func restartWithAnotherKey(t *testing.T, m *markerMailbox, server *serverProcess, _ string, _ int64) (*serverProcess, string) {
	t.Helper()
	stopServer(t, server)
	restarted := m.start(t, createKey(t, m.dataDir), "")
	_, token := attemptSignIn(restarted, adminAddress, accountPassword)
	return restarted, token
}

// faultInbox gives the first INBOX message a fault before the first sync.
func faultInbox(fault imaptest.Fault) func(t *testing.T, m *markerMailbox) {
	return func(t *testing.T, m *markerMailbox) {
		t.Helper()
		if err := m.double.SetFault("INBOX", m.inbox[0], fault); err != nil {
			t.Fatal(err)
		}
	}
}

// sourcePage is the part of GET /api/sources/{id} that shows categories.
type sourcePage struct {
	Failure *struct {
		Category string  `json:"category"`
		Reply    *string `json:"reply"`
	} `json:"failure"`
	Folders []struct {
		UnavailableSince *string `json:"unavailable_since"`
	} `json:"folders"`
	Messages map[string]struct {
		Items []struct {
			Category string `json:"category"`
		} `json:"items"`
	} `json:"messages"`
}

// categories lists what the page shows: the failure's category,
// folder_unavailable for each unavailable folder, and each listed message's
// category.
func (p sourcePage) categories() []string {
	var shown []string
	if p.Failure != nil {
		shown = append(shown, p.Failure.Category)
	}
	for _, folder := range p.Folders {
		if folder.UnavailableSince != nil {
			shown = append(shown, "folder_unavailable")
		}
	}
	for _, list := range p.Messages {
		for _, item := range list.Items {
			shown = append(shown, item.Category)
		}
	}
	return shown
}

// problemSourceAnswer is a source in GET /api/status.
type problemSourceAnswer struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Category       string `json:"category"`
	Since          string `json:"since"`
	FailedAttempts *int   `json:"failed_attempts"`
}

// Each collection category reaches the source's page, the status, the
// problem count, and the log with the source's ID. The status and the log
// hold none of the mailbox's markers, and the server's reply reaches the
// source's page alone. Each case has its own data directory and double, so
// they run in parallel.
func testCollectionMarkers(t *testing.T) {
	cases := []struct {
		category string
		faults   string
		// prepare changes the double before the source is added.
		prepare func(t *testing.T, m *markerMailbox)
		force   forcer
		// event is set when the status lists a failure event, not the source.
		event bool
		// attempts is the failed attempts the status shows, with 0 for null.
		attempts int
		// reply is the marker in the server's reply, if it sent one.
		reply string
	}{
		{
			category: "server_not_reachable", attempts: 1,
			force: syncFailing("server_not_reachable", func(t *testing.T, m *markerMailbox) {
				if err := m.double.StopAccepting(); err != nil {
					t.Fatal(err)
				}
			}),
		},
		{
			category: "secure_connection_failed", attempts: 1,
			force: syncFailing("secure_connection_failed", func(t *testing.T, m *markerMailbox) {
				if err := m.double.SetCertificate(imaptest.OtherName); err != nil {
					t.Fatal(err)
				}
			}),
		},
		{
			category: "sign_in_rejected", attempts: 1, reply: markerReplyNo,
			force: syncFailing("sign_in_rejected", func(t *testing.T, m *markerMailbox) {
				m.double.SetPassword("changed-on-the-server")
				// The double words the rejection itself, with a marker.
				m.double.SetHook(func(command imaptest.Command) error {
					if command.Name == "LOGIN" {
						return imaptest.No(imap.ResponseCodeAuthenticationFailed, "Wrong password for "+markerReplyNo)
					}
					return nil
				})
			}),
		},
		{category: "password_unreadable", force: restartWithAnotherKey},
		{
			category: "timed_out", attempts: 1,
			force: syncFailing("timed_out", func(_ *testing.T, m *markerMailbox) { m.double.WithholdGreeting(true) }),
		},
		{
			category: "server_error", attempts: 1, reply: markerReplyBad,
			force: syncFailing("server_error", func(t *testing.T, m *markerMailbox) {
				// Only a folder with new mail is searched.
				if _, err := m.double.AddMessage("INBOX", markerMail(20), time.Time{}); err != nil {
					t.Fatal(err)
				}
				m.double.SetHook(func(command imaptest.Command) error {
					if command.Name == "UID SEARCH" {
						return imaptest.Bad("", "Search failed for "+markerReplyBad)
					}
					return nil
				})
			}),
		},
		{
			category: "folder_unavailable",
			force: syncPassing(func(t *testing.T, m *markerMailbox) {
				if err := m.double.DeleteFolder(markerFolder); err != nil {
					t.Fatal(err)
				}
			}),
		},
		{category: "storage_full", faults: "temp-write=ENOSPC", attempts: 1},
		{category: "storage_write_failed", faults: "temp-write=EACCES", attempts: 1},
		{category: "catalog_write_failed", faults: "commit=EIO", attempts: 1},
		{category: "message_unavailable", prepare: faultInbox(imaptest.Fault{Body: imaptest.BodyNil})},
		{category: "message_too_large", prepare: faultInbox(imaptest.Fault{Size: 150_000_001}), event: true},
		{
			category: "message_removed", event: true,
			prepare: faultInbox(imaptest.Fault{Body: imaptest.BodyNil}),
			force: syncPassing(func(t *testing.T, m *markerMailbox) {
				if err := m.double.DeleteMessage("INBOX", m.inbox[0]); err != nil {
					t.Fatal(err)
				}
			}),
		},
	}
	for _, tc := range cases {
		t.Run(tc.category, func(t *testing.T) {
			t.Parallel()
			m := newMarkerMailbox(t)
			if tc.prepare != nil {
				tc.prepare(t, m)
			}
			server := m.start(t, m.keyPath, tc.faults)
			_, token := attemptSignIn(server, adminAddress, accountPassword)
			id := server.addSource(token, sourceRequestFor(t, m.double, markerSourceName,
				markerIMAPAddress, markerIMAPPassword, "INBOX", markerFolder))
			if tc.faults != "" {
				server.waitForSyncFailure(tc.category)
			} else {
				server.waitForSuccessAfter(token, id, "")
			}
			if tc.force != nil {
				server, token = tc.force(t, m, server, token, id)
			}

			response, pageBody := server.request(http.MethodGet, fmt.Sprintf("/api/sources/%d", id), "", token)
			if response.StatusCode != http.StatusOK {
				t.Fatalf("GET /api/sources/%d = %d %s, want 200", id, response.StatusCode, pageBody)
			}
			var page sourcePage
			if err := json.Unmarshal([]byte(pageBody), &page); err != nil {
				t.Fatalf("the source isn't JSON: %q: %v", pageBody, err)
			}
			if !slices.Contains(page.categories(), tc.category) {
				t.Errorf("the source's page shows %v, want %s: %s", page.categories(), tc.category, pageBody)
			}
			if tc.reply != "" && (page.Failure == nil || page.Failure.Reply == nil || !strings.Contains(*page.Failure.Reply, tc.reply)) {
				t.Errorf("the source's page has no reply with %q: %s", tc.reply, pageBody)
			}

			response, statusBody := server.request(http.MethodGet, "/api/status", "", token)
			if response.StatusCode != http.StatusOK {
				t.Fatalf("GET /api/status = %d %s, want 200", response.StatusCode, statusBody)
			}
			var status statusAnswer
			if err := json.Unmarshal([]byte(statusBody), &status); err != nil {
				t.Fatalf("the status isn't JSON: %q: %v", statusBody, err)
			}
			if tc.event {
				if len(status.Sources) != 0 || len(status.Failures) != 1 || status.Failures[0].Category != tc.category {
					t.Errorf("status = %s, want one %s failure and no source", statusBody, tc.category)
				}
			} else {
				var attempts *int
				if tc.attempts != 0 {
					attempts = &tc.attempts
				}
				ok := len(status.Failures) == 0 && len(status.Sources) == 1
				if ok {
					got := status.Sources[0]
					ok = got.ID == id && got.Name == markerSourceName && got.Category == tc.category && got.Since != "" &&
						reflect.DeepEqual(got.FailedAttempts, attempts)
				}
				if !ok {
					t.Errorf("status = %s, want source %d alone with %s and failed attempts %v", statusBody, id, tc.category, attempts)
				}
			}

			server.assertProblemCount(token, status)

			stopServer(t, server)
			var logs []string
			for _, started := range m.servers {
				logs = append(logs, started.stderr())
			}
			stderr := strings.Join(logs, "\n")
			logged := slices.ContainsFunc(logEntries(t, stderr), func(entry map[string]any) bool {
				at, _ := entry["time"].(string)
				return entry["category"] == tc.category && entry["source_id"] == float64(id) && at != ""
			})
			if !logged {
				t.Errorf("no log line has %s, source_id %d, and the time:\n%s", tc.category, id, stderr)
			}

			for _, marker := range append(slices.Clone(collectionMarkers), markerSourceName) {
				if strings.Contains(strings.ToLower(stderr), marker) {
					t.Errorf("the log holds %q:\n%s", marker, stderr)
				}
			}
			for _, marker := range collectionMarkers {
				if strings.Contains(strings.ToLower(statusBody), marker) {
					t.Errorf("the status holds %q: %s", marker, statusBody)
				}
			}
		})
	}
}

// Markers in the fields of a search.
const (
	markerSearchWords      = "wordsmarkerl4h7"
	markerSearchFrom       = "fromsearchmarkerq3t9"
	markerSearchTo         = "tosearchmarkere6v1"
	markerSearchSubject    = "subjectsearchmarkerk2n8"
	markerSearchAttachment = "attachmentsearchmarkerp5x4"
)

var searchMarkers = []string{
	markerSearchWords, markerSearchFrom, markerSearchTo, markerSearchSubject, markerSearchAttachment,
}

// markerSearch sends a search with a marker in every text field. Searches
// send their fields in the body, never in the address. The client waits
// longer than the 12 s a search process gets to answer.
func (p *serverProcess) markerSearch(token string) (status int, body string) {
	p.t.Helper()
	fields := fmt.Sprintf(`{"words":%q,"from":%q,"to":%q,"subject":%q,"attachment":%q,`+
		`"list_date_from":null,"list_date_before":null,"has_attachments":false,"page":1}`,
		markerSearchWords, markerSearchFrom, markerSearchTo, markerSearchSubject, markerSearchAttachment)
	request, err := http.NewRequest(http.MethodPost, p.baseURL+"/api/search", strings.NewReader(fields))
	if err != nil {
		p.t.Fatal(err)
	}
	request.Header.Set("Cookie", "__Host-mailarkiv_session="+token)
	response, err := processClient.Do(request)
	if err != nil {
		p.t.Fatal(err)
	}
	defer response.Body.Close()
	read, err := io.ReadAll(response.Body)
	if err != nil {
		p.t.Fatal(err)
	}
	return response.StatusCode, string(read)
}

// searchFails checks that a marker search answers 503 with code, and with
// cause unless it's empty.
func (p *serverProcess) searchFails(token, code, cause string) {
	p.t.Helper()
	status, body := p.markerSearch(token)
	var answer struct {
		Error string `json:"error"`
		Cause string `json:"cause"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil || status != http.StatusServiceUnavailable ||
		answer.Error != code || answer.Cause != cause {
		p.t.Errorf("the marker search = %d %s, want 503 %s with cause %q", status, body, code, cause)
	}
}

// waitForStarts waits until the log has n search process starts.
func (p *serverProcess) waitForStarts(n int) {
	p.t.Helper()
	deadline := time.Now().Add(2 * processTimeout)
	for len(p.logLines("search process started")) < n {
		if time.Now().After(deadline) {
			p.t.Fatalf("fewer than %d search process starts within %s:\n%s", n, 2*processTimeout, p.stderr())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// waitForFailure waits until a search failure line has category.
func (p *serverProcess) waitForFailure(category string) {
	p.t.Helper()
	deadline := time.Now().Add(2 * processTimeout)
	for !slices.ContainsFunc(p.logLines("search failure"), func(entry map[string]any) bool {
		return entry["category"] == category
	}) {
		if time.Now().After(deadline) {
			p.t.Fatalf("no %s line within %s:\n%s", category, 2*processTimeout, p.stderr())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// markerDir is a data directory with the marker account, and the servers
// started on it, in order.
type markerDir struct {
	dataDir string
	servers []*serverProcess
}

func newMarkerDir(t *testing.T) *markerDir {
	t.Helper()
	d := &markerDir{dataDir: t.TempDir()}
	createMarkerAccount(t, d.dataDir)
	return d
}

// start runs the faults binary with a search fault list, which may be
// empty, signs in, and submits a failed sign-in with marker values.
func (d *markerDir) start(t *testing.T, searchFaults string) (*serverProcess, string) {
	t.Helper()
	return d.signIn(t, startServerWith(t, serverOpts{dataDir: d.dataDir, searchFaults: searchFaults}))
}

func (d *markerDir) signIn(t *testing.T, server *serverProcess) (*serverProcess, string) {
	t.Helper()
	d.servers = append(d.servers, server)
	token := signInOverHTTP(t, server.baseURL, markerAccount)
	if status, _ := attemptSignIn(server, markerSignIn, markerWrongPass); status != http.StatusUnauthorized {
		t.Fatalf("a failed sign-in = %d, want 401", status)
	}
	return server, token
}

// importMarker imports markerMail(n) under the marker file name.
func importMarker(t *testing.T, server *serverProcess, token string, n int) {
	t.Helper()
	server.importMail(token, markerMail(n), markerFileNameFull)
}

// indexMarker imports one marker message, waits until search finds it, and
// runs a marker search that answers.
func indexMarker(t *testing.T, server *serverProcess, token string) {
	t.Helper()
	importMarker(t, server, token, 1)
	server.waitForAllIndexed(token, markerSubject, 1)
	if status, body := server.markerSearch(token); status != http.StatusOK {
		t.Fatalf("the marker search = %d %s, want 200", status, body)
	}
}

// waitForActiveCursor waits until the active index has saved processed
// message seq. It reads the catalog, so no search runs.
func waitForActiveCursor(t *testing.T, dataDir string, seq int64) {
	t.Helper()
	deadline := time.Now().Add(processTimeout)
	for !slices.ContainsFunc(readIndexCatalog(t, dataDir).generations, func(g catalogGeneration) bool {
		return g.role == "active" && g.cursor >= seq
	}) {
		if time.Now().After(deadline) {
			t.Fatalf("the active index didn't reach %d within %s", seq, processTimeout)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// detailKeys are the keys each search category's detail has, from the data
// model's failure categories.
var detailKeys = map[string][]string{
	"search_process_did_not_start":  {"cause"},
	"search_process_did_not_answer": {"operation"},
	"index_write_failed":            {"cause", "first_message_id", "generation_id", "last_message_id"},
	"index_maintenance_failed":      {"generation_id"},
	"index_needs_rebuild":           {"cause"},
	"rebuild_failed":                {"generation_id", "rebuild_id"},
}

// Each search category reaches the status, the problem count, and the log,
// with its time. Mail and searches hold markers everywhere they can, and
// neither the status nor any log line holds one. Each case has its own data
// directory, so they run in parallel.
func testSearchMarkers(t *testing.T) {
	cases := []struct {
		name string
		// force makes the categories happen and returns the server and
		// session to read from.
		force func(t *testing.T, d *markerDir) (*serverProcess, string)
		want  []string
		// detail is the status's whole detail for categories whose
		// values the test knows.
		detail map[string]map[string]any
	}{
		{
			name: "a kill",
			force: func(t *testing.T, d *markerDir) (*serverProcess, string) {
				server, token := d.start(t, "")
				indexMarker(t, server, token)
				server.killSearchProcess()
				server.waitForStarts(2)
				server.waitForState("available", "up_to_date")
				return server, token
			},
			want:   []string{"search_process_stopped"},
			detail: map[string]map[string]any{"search_process_stopped": {"signal": float64(syscall.SIGKILL)}},
		},
		{
			name: "no program",
			force: func(t *testing.T, d *markerDir) (*serverProcess, string) {
				server, token := d.signIn(t, startServerWith(t, serverOpts{dataDir: d.dataDir, withoutSearch: true}))
				importMarker(t, server, token, 1)
				server.waitForFailure("search_process_did_not_start")
				server.searchFails(token, "search_unavailable", "search_process_did_not_start")
				return server, token
			},
			want:   []string{"search_process_did_not_start"},
			detail: map[string]map[string]any{"search_process_did_not_start": {"cause": "missing"}},
		},
		{
			// The call ends, and the process runs on.
			name: "during-search=hang",
			force: func(t *testing.T, d *markerDir) (*serverProcess, string) {
				server, token := d.start(t, "during-search=hang")
				importMarker(t, server, token, 1)
				waitForActiveCursor(t, d.dataDir, 1)
				server.searchFails(token, "search_did_not_answer", "")
				server.waitForState("available", "up_to_date")
				return server, token
			},
			want:   []string{"search_process_did_not_answer"},
			detail: map[string]map[string]any{"search_process_did_not_answer": {"operation": "search"}},
		},
		{
			// The active index has nothing to commit, so only the
			// rebuild's batches fail, until the rebuild gives up.
			name: "after-commit=fail",
			force: func(t *testing.T, d *markerDir) (*serverProcess, string) {
				first, token := d.start(t, "")
				indexMarker(t, first, token)
				stopServer(t, first)
				server, token := d.start(t, "after-commit=fail")
				server.waitForState("available", "up_to_date")
				server.startRebuild(token)
				server.waitForFailure("rebuild_failed")
				server.waitForState("available", "up_to_date")
				return server, token
			},
			want: []string{"index_write_failed", "rebuild_failed"},
		},
		{
			// Maintenance runs after 50 commits.
			name: "during-merge=fail",
			force: func(t *testing.T, d *markerDir) (*serverProcess, string) {
				server, token := d.start(t, "during-merge=fail")
				server.waitForState("available", "up_to_date")
				for n := 1; n <= 50; n++ {
					importMarker(t, server, token, n)
					waitForActiveCursor(t, d.dataDir, int64(n))
				}
				server.waitForFailure("index_maintenance_failed")
				if status, body := server.markerSearch(token); status != http.StatusOK {
					t.Fatalf("the marker search = %d %s, want 200", status, body)
				}
				return server, token
			},
			want: []string{"index_maintenance_failed"},
		},
		{
			name: "on-open=fail",
			force: func(t *testing.T, d *markerDir) (*serverProcess, string) {
				first, token := d.start(t, "")
				indexMarker(t, first, token)
				stopServer(t, first)
				server, token := d.start(t, "on-open=fail")
				server.waitForFailure("index_needs_rebuild")
				server.waitForState("needs_rebuild", "stopped")
				server.searchFails(token, "search_unavailable", "index_needs_rebuild")
				return server, token
			},
			want:   []string{"index_needs_rebuild"},
			detail: map[string]map[string]any{"index_needs_rebuild": {"cause": "index_damaged"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := newMarkerDir(t)
			started := time.Now().Truncate(time.Millisecond)
			server, token := tc.force(t, d)

			response, statusBody := server.request(http.MethodGet, "/api/status", "", token)
			if response.StatusCode != http.StatusOK {
				t.Fatalf("GET /api/status = %d %s, want 200", response.StatusCode, statusBody)
			}
			var status statusAnswer
			if err := json.Unmarshal([]byte(statusBody), &status); err != nil {
				t.Fatalf("the status isn't JSON: %q: %v", statusBody, err)
			}
			finished := time.Now()

			var categories []string
			for _, failure := range status.Failures {
				categories = append(categories, failure.Category)
				at, err := time.Parse(time.RFC3339Nano, failure.At)
				last, lastErr := time.Parse(time.RFC3339Nano, failure.LastAt)
				if err != nil || lastErr != nil || at.Before(started) || last.Before(at) || last.After(finished) {
					t.Errorf("%s from %q to %q, want times between %s and %s", failure.Category, failure.At, failure.LastAt, started, finished)
				}
				if failure.Repeats < 1 {
					t.Errorf("%s repeats %d, want at least 1", failure.Category, failure.Repeats)
				}
				if want, ok := tc.detail[failure.Category]; ok {
					if !reflect.DeepEqual(failure.Detail, want) {
						t.Errorf("%s detail %v, want %v", failure.Category, failure.Detail, want)
					}
				} else if keys := slices.Sorted(maps.Keys(failure.Detail)); !slices.Equal(keys, detailKeys[failure.Category]) {
					t.Errorf("%s detail %v, want the keys %v", failure.Category, failure.Detail, detailKeys[failure.Category])
				}
			}
			if !slices.Equal(categories, tc.want) {
				t.Errorf("status failures = %v, want %v: %s", categories, tc.want, statusBody)
			}
			server.assertProblemCount(token, status)

			stopServer(t, server)
			var logs []string
			for _, started := range d.servers {
				logs = append(logs, started.stderr())
			}
			stderr := strings.Join(logs, "\n")
			var logged []string
			for _, entry := range logEntries(t, stderr) {
				category, ok := entry["category"].(string)
				if !ok {
					continue
				}
				logged = append(logged, category)
				if at, ok := entry["time"].(string); !ok || at == "" {
					t.Errorf("the %s log line has no time: %v", category, entry)
				}
			}
			// Each repeat logs a line of its own.
			if logged = slices.Compact(logged); !slices.Equal(logged, tc.want) {
				t.Errorf("logged categories = %v, want %v:\n%s", logged, tc.want, stderr)
			}

			secrets := append(slices.Concat(markers, searchMarkers), accountPassword, token)
			for _, secret := range secrets {
				if strings.Contains(strings.ToLower(stderr), strings.ToLower(secret)) {
					t.Errorf("the log holds %q:\n%s", secret, stderr)
				}
				if strings.Contains(strings.ToLower(statusBody), strings.ToLower(secret)) {
					t.Errorf("the status holds %q: %s", secret, statusBody)
				}
			}
		})
	}
}

// markerServer is a mail server's host name. The double's certificate names
// only localhost and 127.0.0.1, so the test records this name in the catalog
// after the source is removed, and nothing dials it.
const markerServer = "servermarkerg5b2.example.test"

// Exports that end sent, incomplete, stopped, and not started log internal
// IDs, counts, and closed words alone, and the status shows only the failure
// events they record. The manifest holds every marker the archive recorded,
// so each was within the export's reach. A Select all on a marker search
// logs nothing of the search either.
func testExportMarkers(t *testing.T) {
	m := newMarkerMailbox(t)
	createMarkerAccount(t, m.dataDir)
	first := m.start(t, m.keyPath, "")
	firstToken := signInOverHTTP(t, first.baseURL, markerAccount)
	sourceID := first.addSource(firstToken, sourceRequestFor(t, m.double, markerSourceName,
		markerIMAPAddress, markerIMAPPassword, "INBOX", markerFolder))
	first.waitForSuccessAfter(firstToken, sourceID, "")
	listed, _ := first.messages(firstToken)
	var collected []int64
	for _, message := range listed {
		collected = append(collected, message.ID)
	}
	if len(collected) != 3 {
		t.Fatalf("collected %d messages, want 3", len(collected))
	}
	imported := make([]int64, 3)
	for i := range imported {
		imported[i] = first.importMail(firstToken, markerMail(i+1), markerFileNameFull)
	}
	// A removed source keeps its names and never syncs again.
	if response, body := first.request(http.MethodDelete, fmt.Sprintf("/api/sources/%d", sourceID), "", firstToken); response.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE /api/sources/%d = %d %s, want 204", sourceID, response.StatusCode, body)
	}
	stopServer(t, first)
	setSourceHost(t, m.dataDir, sourceID, markerServer)

	server := m.start(t, m.keyPath, "")
	token := signInOverHTTP(t, server.baseURL, markerAccount)
	if status, _ := attemptSignIn(server, markerSignIn, markerWrongPass); status != http.StatusUnauthorized {
		t.Fatalf("a failed sign-in = %d, want 401", status)
	}
	server.waitForAllIndexed(token, markerSubject, 6)

	sentID, address := startExport(t, server, token, append(slices.Clone(collected), imported[0]))
	sent := exporttest.Check(t, fetchExport(t, server, token, address))
	assertManifestHoldsMarkers(t, sent.Manifest)
	server.assertExportState(token, sentID, "sent")

	// The original goes missing before the check, so nothing starts.
	if err := os.Remove(blobPath(m.dataDir, testutil.SHA256Hex(markerMail(2)))); err != nil {
		t.Fatal(err)
	}
	if response, body := server.request(http.MethodPost, "/api/exports", exportBody(t, imported[1:2]), token); response.StatusCode != http.StatusConflict ||
		!strings.Contains(body, `"error":"originals_unavailable"`) {
		t.Fatalf("POST /api/exports = %d %s, want 409 originals_unavailable", response.StatusCode, body)
	}

	// The original changes after the check, so the run leaves it out.
	incompleteID, address := startExport(t, server, token, []int64{imported[2], imported[0]})
	appendByte(t, blobPath(m.dataDir, testutil.SHA256Hex(markerMail(3))))
	if incomplete := exporttest.Check(t, fetchExport(t, server, token, address)); incomplete.Manifest.Result != "incomplete" {
		t.Errorf("result = %q, want incomplete", incomplete.Manifest.Result)
	}
	server.assertExportState(token, incompleteID, "incomplete")

	words := fmt.Sprintf(`{"words":%q,"from":"","to":"","subject":"","attachment":"",`+
		`"list_date_from":null,"list_date_before":null,"has_attachments":false}`, markerSubject)
	if found := server.selectAll(token, words); found != 6 {
		t.Errorf("Select all on %q took %d messages, want 6", markerSubject, found)
	}
	fields := fmt.Sprintf(`{"words":%q,"from":%q,"to":%q,"subject":%q,"attachment":%q,`+
		`"list_date_from":null,"list_date_before":null,"has_attachments":false}`,
		markerSearchWords, markerSearchFrom, markerSearchTo, markerSearchSubject, markerSearchAttachment)
	if found := server.selectAll(token, fields); found != 0 {
		t.Errorf("Select all on the search markers took %d messages, want 0", found)
	}

	// A reader that stopped holds this export until the shutdown stops it.
	const size = 4 << 20
	fillerCount := sendBufferLimit(t)/size + 2
	fillerIDs := make([]int64, fillerCount)
	for i := range fillerCount {
		fillerIDs[i] = server.importMail(token, exportMail(i, size))
	}
	stoppedID, address := startExport(t, server, token, append(fillerIDs, imported[0]))
	download := startDownload(t, server, token, address, 8<<10)
	download.run(64 << 10)
	waitForSending(t, server, token, stoppedID)

	response, statusBody := server.request(http.MethodGet, "/api/status", "", token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/status = %d %s, want 200", response.StatusCode, statusBody)
	}
	var status statusAnswer
	if err := json.Unmarshal([]byte(statusBody), &status); err != nil {
		t.Fatalf("the status isn't JSON: %q: %v", statusBody, err)
	}
	events := map[string]int64{}
	for _, failure := range status.Failures {
		if failure.MessageID != nil {
			events[failure.Category] = *failure.MessageID
		}
	}
	wantEvents := map[string]int64{"stored_original_missing": imported[1], "stored_original_damaged": imported[2]}
	if len(status.Failures) != 2 || !maps.Equal(events, wantEvents) {
		t.Errorf("status failures = %s, want %v by message ID", statusBody, wantEvents)
	}
	server.assertProblemCount(token, status)

	stopServer(t, server)
	download.resume()
	download.cut(t)

	stderr := first.stderr() + "\n" + server.stderr()
	// The refused export has no record, so its ID is in the log alone.
	refused := 0
	ended := map[string]string{}
	for _, entry := range logEntries(t, stderr) {
		if entry["msg"] != "export ended" {
			continue
		}
		outcome := strings.TrimSpace(fmt.Sprint(entry["outcome"], " ", entry["reason"]))
		if outcome == "not_started originals_unavailable" {
			refused++
			continue
		}
		id, _ := entry["export_id"].(string)
		ended[id] = outcome
	}
	wantEnded := map[string]string{sentID: "sent", incompleteID: "incomplete", stoppedID: "stopped server_stopped"}
	if refused != 1 || !maps.Equal(ended, wantEnded) {
		t.Errorf("export ended lines = %v and %d refused, want %v and 1:\n%s", ended, refused, wantEnded, stderr)
	}

	secrets := slices.Concat(markers, collectionMarkers, searchMarkers,
		[]string{markerSourceName, markerServer, accountPassword, firstToken, token})
	for _, secret := range secrets {
		if strings.Contains(strings.ToLower(stderr), strings.ToLower(secret)) {
			t.Errorf("the log holds %q:\n%s", secret, stderr)
		}
		if strings.Contains(strings.ToLower(statusBody), strings.ToLower(secret)) {
			t.Errorf("the status holds %q: %s", secret, statusBody)
		}
	}
}

// setSourceHost records host as the source's mail server.
func setSourceHost(t *testing.T, dataDir string, id int64, host string) {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Writer.Exec("UPDATE imap_source SET host = ? WHERE id = ?", host, id); err != nil {
		t.Fatal(err)
	}
}

// appendByte changes an original's size and hash.
func appendByte(t *testing.T, path string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

// assertManifestHoldsMarkers checks that the manifest carries the account,
// the import's file name, and the removed source's names and folder, exactly
// as recorded.
func assertManifestHoldsMarkers(t *testing.T, manifest exporttest.Manifest) {
	t.Helper()
	if manifest.ExportedBy != markerAccount {
		t.Errorf("exported_by = %q, want %q", manifest.ExportedBy, markerAccount)
	}
	var named, folder bool
	var source *exporttest.Source
	for _, message := range manifest.Messages {
		for _, entry := range message.History {
			switch entry.Kind {
			case "import":
				named = named || entry.FileName != nil && *entry.FileName == markerFileNameFull && entry.AccountEmail == markerAccount
			case "collection":
				source = entry.Source
				folder = folder || entry.Folder == markerFolder
			}
		}
	}
	want := exporttest.Source{Name: markerSourceName, Server: markerServer, UserName: markerIMAPAddress, Removed: true}
	if !named || !folder || source == nil || *source != want {
		t.Errorf("the manifest lacks a marker: file name %t, folder %t, source %+v, want %+v", named, folder, source, want)
	}
}

// assertExportState reads the export's state.
func (p *serverProcess) assertExportState(token, id, want string) {
	p.t.Helper()
	response, body := p.request(http.MethodGet, "/api/exports/"+id, "", token)
	if response.StatusCode != http.StatusOK || !strings.Contains(body, `"state":"`+want+`"`) {
		p.t.Errorf("GET /api/exports/%s = %d %s, want %s", id, response.StatusCode, body, want)
	}
}

// selectAll posts fields to /api/search/ids and returns how many messages it
// took.
func (p *serverProcess) selectAll(token, fields string) int {
	p.t.Helper()
	response, body := p.request(http.MethodPost, "/api/search/ids", fields, token)
	var answer struct {
		Messages    []struct{} `json:"messages"`
		NotIncluded int        `json:"not_included"`
	}
	if response.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &answer) != nil || answer.NotIncluded != 0 {
		p.t.Fatalf("POST /api/search/ids = %d %s, want 200 with nothing left out", response.StatusCode, body)
	}
	return len(answer.Messages)
}

// Markers for an archive import, whose entries are markerMail messages.
const (
	markerLabel   = "labelmarkerk4f7"
	markerArchive = "archivemarkerd2s8"
	markerEntry   = "entrymarkerp6w3"
)

// An archive import beside a running server. The server's log and status
// hold no marker, and neither do the command's log lines. The command names
// entries in its report and its stop line, but its stderr holds no mail
// content.
func testArchiveImportMarkers(t *testing.T) {
	dataDir := t.TempDir()
	createMarkerAccount(t, dataDir)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, markerAccount)
	tarBuilder := testutil.NewTar(t).File(markerEntry+"/noheader.eml", []byte(markerBody+"\r\n"))
	for n := 1; n <= 3; n++ {
		tarBuilder.File(fmt.Sprintf("%s/%d.eml", markerEntry, n), markerMail(n))
	}
	args := []string{"import", "--data-dir", dataDir, "--source", markerLabel, writeArchiveFile(t, markerArchive+".tar.gz", tarBuilder.GzipBytes())}

	// The first message's commit fails, so capture logs a failure.
	failed := runCLI(t, cliOpts{faults: "commit=EIO", args: args})
	if failed.code != 1 || !slices.Equal(failed.logged(t), []string{"catalog_write_failed"}) {
		t.Fatalf("the failing import = %d, want 1 with catalog_write_failed logged:\n%s", failed.code, failed.stderr)
	}
	finished := runCLI(t, cliOpts{args: args})
	if finished.code != exitPartial {
		t.Fatalf("the import = %d, want %d:\n%s%s", finished.code, exitPartial, finished.stdout, finished.stderr)
	}
	server.waitForAllIndexed(token, markerSubject, 3)

	response, statusBody := server.request(http.MethodGet, "/api/status", "", token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/status = %d %s, want 200", response.StatusCode, statusBody)
	}
	stopServer(t, server)
	serverLog := strings.ToLower(server.stderr())
	statusBody = strings.ToLower(statusBody)
	secrets := slices.Concat(markers, []string{markerLabel, markerArchive, markerEntry, accountPassword, token})
	for _, secret := range secrets {
		secret = strings.ToLower(secret)
		if strings.Contains(serverLog, secret) {
			t.Errorf("the server log holds %q:\n%s", secret, server.stderr())
		}
		if strings.Contains(statusBody, secret) {
			t.Errorf("the status holds %q: %s", secret, statusBody)
		}
		for _, run := range []cliResult{failed, finished} {
			if strings.Contains(strings.ToLower(run.logText()), secret) {
				t.Errorf("the import's log lines hold %q:\n%s", secret, run.logText())
			}
		}
	}
	for _, marker := range markers {
		for _, run := range []cliResult{failed, finished} {
			if strings.Contains(strings.ToLower(run.stderr), strings.ToLower(marker)) {
				t.Errorf("the import's stderr holds %q:\n%s", marker, run.stderr)
			}
		}
	}
}

// Markers for a journal report's envelope, one in each field and one in a
// line MailArkiv doesn't know. The attached message is a markerMail.
const (
	markerReportFrom        = "reportfrommarkerb8k3"
	markerEnvelopeSender    = "envsendermarkerc5t7"
	markerEnvelopeOnBehalf  = "envonbehalfmarkerj2w9"
	markerEnvelopeSubject   = "envsubjectmarkern6d4"
	markerEnvelopeMessageID = "envmessageidmarkerv1r8"
	markerEnvelopeLabel     = "envlabelmarkerg7x2"
	markerEnvelopeMailbox   = "envmailboxmarkerz3h6"
	markerEnvelopeTo        = "envtomarkerq9f1"
	markerEnvelopeExpanded  = "envexpandedmarkerm4y5"
	markerEnvelopeCc        = "envccmarkerl8s2"
	markerEnvelopeForwarded = "envforwardedmarkerp3n7"
	markerEnvelopeBcc       = "envbccmarkerk6v9"
	markerEnvelopeRecipient = "envrecipientmarkerd1j4"
	markerEnvelopeUnknown   = "envunknownmarkerw5g8"
)

var journalMarkers = []string{
	markerReportFrom, markerEnvelopeSender, markerEnvelopeOnBehalf, markerEnvelopeSubject, markerEnvelopeMessageID,
	markerEnvelopeLabel, markerEnvelopeMailbox, markerEnvelopeTo, markerEnvelopeExpanded, markerEnvelopeCc,
	markerEnvelopeForwarded, markerEnvelopeBcc, markerEnvelopeRecipient, markerEnvelopeUnknown,
}

// markerReport is a journal report with a marker in each envelope field, then
// extra envelope lines. attached is nil for a report without a message.
func markerReport(attached []byte, extra ...string) []byte {
	lines := []string{
		"From: " + markerReportFrom + "@example.test",
		"Subject: " + markerSubject,
		"X-MS-Journal-Report:",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="report"`,
		"",
		"--report",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Sender: " + markerEnvelopeSender + "@example.test",
		"On-Behalf-Of: " + markerEnvelopeOnBehalf + "@example.test",
		"Subject: " + markerEnvelopeSubject,
		"Message-ID: <" + markerEnvelopeMessageID + "@example.test>",
		"Label: " + markerEnvelopeLabel,
		"Mailbox: " + markerEnvelopeMailbox + "@example.test",
		"To: " + markerEnvelopeTo + "@example.test, Expanded: " + markerEnvelopeExpanded + "@example.test",
		"Cc: " + markerEnvelopeCc + "@example.test, Forwarded: " + markerEnvelopeForwarded + "@example.test",
		"Bcc: " + markerEnvelopeBcc + "@example.test",
		"Recipient: " + markerEnvelopeRecipient + "@example.test",
	}
	lines = append(lines, extra...)
	if attached != nil {
		lines = append(lines, "--report", "Content-Type: message/rfc822", "", string(attached))
	}
	return []byte(strings.Join(append(lines, "--report--", ""), "\r\n"))
}

// Envelopes name people who may appear nowhere else, Bcc recipients among
// them. Processing and indexing read a good report, a broken one, and one
// with a line MailArkiv doesn't know, and neither the log nor the status
// holds any of their values.
func testJournalMarkers(t *testing.T) {
	d := newMarkerDir(t)
	server, token := d.start(t, "")
	reports := []struct {
		name     string
		original []byte
		want     string
	}{
		{"a good report", markerReport(markerMail(1)), "processed"},
		{"no attached message", markerReport(nil), "processed_with_problems malformed_journal_report"},
		{"an unknown line", markerReport(markerMail(2), "Unknown-"+markerEnvelopeUnknown+": "+markerEnvelopeUnknown),
			"processed_with_problems unknown_envelope_line"},
	}
	ids := make([]int64, len(reports))
	for i, report := range reports {
		ids[i] = server.importMail(token, report.original, markerFileNameFull)
	}
	server.waitForAllIndexed(token, markerSubject, len(reports))
	for i, report := range reports {
		response, body := server.request(http.MethodGet, fmt.Sprintf("/api/messages/%d/content", ids[i]), "", token)
		var content struct {
			Processing string `json:"processing"`
			Problems   []struct {
				Kind string `json:"kind"`
			} `json:"problems"`
		}
		if err := json.Unmarshal([]byte(body), &content); err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("the content of %s = %d %s, want 200", report.name, response.StatusCode, body)
		}
		got := content.Processing
		for _, problem := range content.Problems {
			got += " " + problem.Kind
		}
		if got != report.want {
			t.Errorf("%s is %q, want %q", report.name, got, report.want)
		}
	}

	response, statusBody := server.request(http.MethodGet, "/api/status", "", token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/status = %d %s, want 200", response.StatusCode, statusBody)
	}
	stopServer(t, server)
	log := strings.ToLower(server.stderr())
	statusBody = strings.ToLower(statusBody)
	for _, marker := range slices.Concat(markers, journalMarkers) {
		if strings.Contains(log, marker) {
			t.Errorf("the log holds %q:\n%s", marker, server.stderr())
		}
		if strings.Contains(statusBody, marker) {
			t.Errorf("the status holds %q: %s", marker, statusBody)
		}
	}
}

// Markers for a delivery's envelope and for a command that can't be read. The
// message is a markerMail.
const (
	markerMailSender       = "mailsendermarkerh5q2@example.test"
	markerUnknownRecipient = "unknownrecipientmarkerx3f7"
	markerUnreadable       = "unreadablemarkerj8c4"
	// markerNetwork is where one source may deliver from. It sends nothing.
	markerNetwork = "192.0.2.77"
)

// A source's address works like a password, and an envelope names people. So
// after deliveries, every kind of refusal, a replaced address, and a storage
// failure, neither is in the log or the status, and the list of sources and an
// export hold no source's address.
func testDeliveryMarkers(t *testing.T) {
	d := newMarkerDir(t)
	server, token := d.signIn(t, startServerWith(t, serverOpts{dataDir: d.dataDir, args: []string{"--smtp-listen", "127.0.0.1:0"}}))
	addr := smtpAddress(t, server, "temporary")
	source := server.addSMTPSource(token, markerSourceName)
	elsewhere := server.smtpSource(token, http.MethodPost, "/api/sources/smtp",
		fmt.Sprintf(`{"name":"Elsewhere","networks":[%q]}`, markerNetwork), http.StatusCreated)
	deliver := func(addr, key string, message []byte) testutil.SMTPReplies {
		t.Helper()
		return testutil.DeliverSMTP(t, addr, markerMailSender, []string{testutil.SMTPAddress(key)}, message)
	}

	if got := deliver(addr, source.Address, markerMail(1)).Message; got != smtpArchived {
		t.Fatalf("the delivery got %q, want %q", got, smtpArchived)
	}
	replaced := server.smtpSource(token, http.MethodPost, fmt.Sprintf("/api/sources/smtp/%d/replace-address", source.ID), "", http.StatusOK)
	if got := deliver(addr, replaced.Address, markerMail(2)).Message; got != smtpArchived {
		t.Fatalf("the delivery to the new address got %q, want %q", got, smtpArchived)
	}

	deliver(addr, source.Address, markerMail(3))
	deliver(addr, markerUnknownRecipient, markerMail(3))
	deliver(addr, elsewhere.Address, markerMail(3))
	testutil.DeliverSMTPInTheOpen(t, addr, markerMailSender, []string{testutil.SMTPAddress(replaced.Address)}, markerMail(3))
	refuseCertificate(t, addr)
	conn := testutil.OpenSMTP(t, addr)
	conn.Command("MAIL FROM:<" + markerMailSender + "> SIZE=150000001")
	conn.Command("MAIL FROM " + markerUnreadable + "@example.test")
	conn.Close()
	empty := testutil.OpenSMTPDelivery(t, addr, markerMailSender, testutil.SMTPAddress(replaced.Address))
	if err := empty.Send([]byte(".\r\n")); err != nil {
		t.Fatal(err)
	}
	if reply, err := empty.Reply(); !strings.HasPrefix(reply, "554 ") {
		t.Errorf("the empty message got %q, %v; want 554", reply, err)
	}
	empty.Close()
	cut := testutil.OpenSMTPDelivery(t, addr, markerMailSender, testutil.SMTPAddress(replaced.Address))
	if err := cut.Send(markerMail(3)); err != nil {
		t.Fatal(err)
	}
	cut.Close()
	fillSMTPConnections(t, addr)
	wantReasons := map[any]int{
		"unknown_address": 2, "network_not_allowed": 1, "no_encryption": 1, "tls_failed": 1,
		"too_large": 1, "unreadable_command": 1, "empty": 1, "interrupted": 1, "too_many_connections": 1,
	}
	refusals := func() map[any]int {
		reasons := map[any]int{}
		for _, line := range server.logLines("delivery refused") {
			reasons[line["reason"]]++
		}
		return reasons
	}
	// The server learns by itself that the last connections ended.
	for deadline := time.Now().Add(processTimeout); !maps.Equal(refusals(), wantReasons); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the log has the refusals %v, want %v", refusals(), wantReasons)
		}
	}

	server.waitForAllIndexed(token, markerSubject, 2)
	listed, _ := server.messages(token)
	_, address := startExport(t, server, token, []int64{listed[0].ID, listed[1].ID})
	file := fetchExport(t, server, token, address)
	for _, message := range exporttest.Check(t, file).Manifest.Messages {
		if len(message.History) != 1 || message.History[0].EnvelopeSender == nil || *message.History[0].EnvelopeSender != markerMailSender {
			t.Errorf("the manifest's history is %+v, want one delivery with its envelope sender", message.History)
		}
	}
	_, sources := server.request(http.MethodGet, "/api/sources", "", token)
	_, statusBody := server.request(http.MethodGet, "/api/status", "", token)
	stopServer(t, server)

	full, token := d.signIn(t, startServerWith(t, serverOpts{
		dataDir: d.dataDir, faults: "temp-write=ENOSPC", args: []string{"--smtp-listen", "127.0.0.1:0"},
	}))
	if got := deliver(smtpAddress(t, full, "temporary"), replaced.Address, markerMail(3)).Message; !strings.HasPrefix(got, "452 ") {
		t.Errorf("the delivery to a full disk got %q, want 452", got)
	}
	_, fullStatus := full.request(http.MethodGet, "/api/status", "", token)
	stopServer(t, full)
	if failed := full.logLines("delivery not stored"); len(failed) != 1 {
		t.Errorf("the log has %v, want the storage failure once", failed)
	}

	addresses := []string{source.Address, replaced.Address, elsewhere.Address}
	places := []struct {
		name, content string
		absent        []string
	}{
		{"the log", server.stderr() + full.stderr(), slices.Concat(markers, addresses,
			[]string{markerSourceName, markerMailSender, markerUnknownRecipient, markerUnreadable})},
		{"the status", statusBody + fullStatus, slices.Concat(markers, addresses,
			[]string{markerMailSender, markerUnknownRecipient, markerUnreadable})},
		{"the list of sources", sources, addresses},
		// An export stores its entries without compression.
		{"the export", string(file), append(slices.Clone(addresses), markerNetwork, "127.0.0.1")},
	}
	for _, place := range places {
		for _, secret := range place.absent {
			if strings.Contains(strings.ToLower(place.content), secret) {
				t.Errorf("%s holds %q:\n%s", place.name, secret, place.content)
			}
		}
	}
}

// fillSMTPConnections connects until the server refuses one more connection,
// and closes all of them.
func fillSMTPConnections(t *testing.T, addr string) {
	t.Helper()
	const more = 60 // More than the server serves at once.
	for range more {
		conn, err := net.DialTimeout("tcp", addr, processTimeout)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if err := conn.SetReadDeadline(time.Now().Add(processTimeout)); err != nil {
			t.Fatal(err)
		}
		line, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(line, "421 4.3.2 ") {
			return
		}
	}
	t.Errorf("the server took %d connections at once", more)
}

// refuseCertificate connects as a mail server that checks certificates and
// doesn't accept this one.
func refuseCertificate(t *testing.T, addr string) {
	t.Helper()
	client, err := smtp.Dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.StartTLS(&tls.Config{ServerName: "archive.example.test"}); err == nil {
		t.Error("the mail server accepted a certificate that nobody vouches for")
	}
}

// Backup and restore name a message only by its ID, even in the list of
// omitted originals, and never print a path they were given.
func testBackupRestoreMarkers(t *testing.T) {
	dataDir := t.TempDir()
	createMarkerAccount(t, dataDir)
	tarBuilder := testutil.NewTar(t)
	var contents [][]byte
	for n := 1; n <= 3; n++ {
		contents = append(contents, markerMail(n))
		tarBuilder.File(fmt.Sprintf("%s/%d.eml", markerEntry, n), markerMail(n))
	}
	imported := runCLI(t, cliOpts{args: []string{"import", "--data-dir", dataDir, "--source", markerLabel, writeArchiveFile(t, markerArchive+".tar", tarBuilder.Bytes())}})
	if imported.code != 0 {
		t.Fatalf("the import = %d:\n%s", imported.code, imported.stderr)
	}
	if err := os.Remove(blobPath(dataDir, testutil.SHA256Hex(contents[0]))); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), markerFileName+".tar")

	toFile := runCLI(t, cliOpts{args: []string{"backup", "--data-dir", dataDir, "--output", output}})
	toStdout := runCLI(t, cliOpts{args: []string{"backup", "--data-dir", dataDir, "--stdout"}})
	fromFile := runCLI(t, cliOpts{args: []string{"restore", "--data-dir", filepath.Join(t.TempDir(), markerName), "--input", output}})
	fromStdin := runCLI(t, cliOpts{args: []string{"restore", "--data-dir", filepath.Join(t.TempDir(), markerName), "--stdin"}, stdin: toStdout.stdout})

	for _, run := range []struct {
		name   string
		result cliResult
		code   int
	}{{"backup --output", toFile, 3}, {"backup --stdout", toStdout, 3}, {"restore --input", fromFile, 0}, {"restore --stdin", fromStdin, 0}} {
		if run.result.code != run.code {
			t.Fatalf("%s = %d, want %d:\n%s", run.name, run.result.code, run.code, run.result.stderr)
		}
		printed := run.result.stderr
		if run.name != "backup --stdout" {
			printed += run.result.stdout
		}
		if !strings.Contains(printed, "Originals omitted:   1") {
			t.Errorf("%s printed no omitted original:\n%s", run.name, printed)
		}
		for _, secret := range slices.Concat(markers, []string{markerLabel, markerArchive, markerEntry, accountPassword, testutil.SHA256Hex(contents[0])}) {
			if strings.Contains(strings.ToLower(printed), strings.ToLower(secret)) {
				t.Errorf("%s printed %q:\n%s", run.name, secret, printed)
			}
		}
	}
}

// The integrity check reads every message, and names only IDs, hashes, sizes,
// and times: not in the log, and not in the status.
func testIntegrityMarkers(t *testing.T) {
	dataDir := t.TempDir()
	createMarkerAccount(t, dataDir)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, markerAccount)
	for n := 1; n <= 3; n++ {
		server.importMail(token, markerMail(n), markerFileNameFull)
	}
	// Processing or indexing would report a broken original, too.
	server.waitForAllIndexed(token, markerSubject, 3)
	if err := os.Remove(blobPath(dataDir, testutil.SHA256Hex(markerMail(1)))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blobPath(dataDir, testutil.SHA256Hex(markerMail(2))), markerMail(20), 0o600); err != nil {
		t.Fatal(err)
	}
	seedBlob(t, dataDir, markerMail(4))

	status := server.checkIntegrity(token)

	want := integrityCounts{MissingOriginal: 1, DamagedOriginal: 1, UnreferencedOriginal: 1}
	if status.Integrity.Counts != want {
		t.Errorf("the check counts %+v, want %+v", status.Integrity.Counts, want)
	}
	server.assertProblemCount(token, status)
	_, statusBody := server.request(http.MethodGet, "/api/status", "", token)
	stopServer(t, server)
	stderr := server.stderr()
	var logged []any
	for _, entry := range server.logLines("integrity finding") {
		logged = append(logged, entry["category"])
	}
	if !slices.Equal(logged, []any{"stored_original_missing", "stored_original_damaged", "unreferenced_original"}) {
		t.Errorf("logged findings = %v, want one of each kind:\n%s", logged, stderr)
	}
	for _, secret := range append(slices.Clone(markers), accountPassword, token) {
		if strings.Contains(strings.ToLower(stderr), strings.ToLower(secret)) {
			t.Errorf("the log holds %q:\n%s", secret, stderr)
		}
		if strings.Contains(strings.ToLower(statusBody), strings.ToLower(secret)) {
			t.Errorf("the status holds %q: %s", secret, statusBody)
		}
	}
}
