package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// openLog lets anyone signed in read the access log.
func openLog() bool { return true }

// recordingHarness serves table with the access log on, and returns a signed-in
// administrator.
func recordingHarness(t *testing.T, table []route, options harnessOptions) (*harness, func(*http.Request)) {
	t.Helper()
	if options.accessLog == nil {
		options.accessLog = openLog
	}
	h := newHarnessWith(t, table, options)
	h.createAccount(t, "admin@example.test")
	return h, h.signIn(t, "admin@example.test")
}

// recorded lists what people did after they signed in, oldest first, such as
// "message_open 1 done", "message_delete 1,2 done", or "imap_source_edit imap:1
// done". It reads the catalog, because reading over the API leaves a record too.
func (h *harness) recorded(t *testing.T) []string {
	t.Helper()
	rows, err := h.db.Reader.Query(
		`SELECT r.action || ' ' || COALESCE(
		     (SELECT GROUP_CONCAT(m.message_id, ',' ORDER BY m.message_id) FROM access_record_message m WHERE m.record_id = r.id),
		     'imap:' || r.imap_source_id, 'smtp:' || r.smtp_source_id, '-') || ' ' || r.outcome
		 FROM access_record r WHERE r.actor = 'person' AND r.action <> 'sign_in_password' ORDER BY r.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	records := []string{}
	for rows.Next() {
		var record string
		if err := rows.Scan(&record); err != nil {
			t.Fatal(err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return records
}

// waitForOutcome waits for the last record of action, because an outcome may be
// saved just after the client has read the answer.
func (h *harness) waitForOutcome(t *testing.T, action, outcome string) {
	t.Helper()
	waitFor(t, action+" "+outcome, func() bool {
		return h.rowCount(t, "SELECT COUNT(*) FROM access_record WHERE action = ? AND outcome = ?", action, outcome) > 0
	})
}

func (h *harness) assertRecorded(t *testing.T, want ...string) {
	t.Helper()
	// The outcome may be saved just after the client has read the answer.
	var got []string
	waitFor(t, "the records "+strings.Join(want, ", "), func() bool {
		got = h.recorded(t)
		return len(got) != len(want) || slices.Equal(got, want)
	})
	if !slices.Equal(got, want) {
		t.Errorf("records = %q, want %q", got, want)
	}
}

// A new route must say what it leaves in the access log. This list and the
// table have to change together.
func TestEveryRouteDecidesWhatItRecords(t *testing.T) {
	t.Parallel()
	want := map[string]recordRule{
		"DELETE /api/session":                           signOutRecorded,
		"GET /api/messages/{id}":                        recordedMessage(accesslog.MessageOpen),
		"GET /api/messages/{id}/content":                recordedMessage(accesslog.MessageOpen),
		"GET /api/messages/{id}/text":                   recordedMessage(accesslog.MessageOpen),
		"GET /api/messages/{id}/html":                   recordedMessage(accesslog.MessageOpen),
		"GET /api/messages/{id}/original":               recordedMessage(accesslog.OriginalDownload),
		"GET /api/messages/{id}/attachments/{position}": recordedMessage(accesslog.AttachmentDownload),
		"POST /api/messages/{id}/delete":                recordedMessage(accesslog.MessageDelete),
		"POST /api/processing-problems/delete":          recorded(accesslog.MessageDelete),
		"POST /api/processing-problems/retry":           recorded(accesslog.ProcessingRetry),
		"POST /api/imports":                             recorded(accesslog.MessageImport),
		"GET /api/exports/{id}/file":                    recorded(accesslog.ExportDownload),
		"POST /api/search":                              recorded(accesslog.Search),
		"POST /api/search/ids":                          recorded(accesslog.Search),
		"POST /api/search/rebuild":                      recorded(accesslog.SearchRebuildStart),
		"POST /api/integrity/check":                     recorded(accesslog.IntegrityCheckStart),
		"POST /api/sources":                             recorded(accesslog.IMAPSourceAdd),
		"PATCH /api/sources/{id}":                       recordedIMAPSource(accesslog.IMAPSourceEdit),
		"DELETE /api/sources/{id}":                      recordedIMAPSource(accesslog.IMAPSourceRemove),
		"POST /api/sources/{id}/pause":                  recordedIMAPSource(accesslog.IMAPSourcePause),
		"POST /api/sources/{id}/resume":                 recordedIMAPSource(accesslog.IMAPSourceResume),
		"POST /api/sources/{id}/sync":                   recordedIMAPSource(accesslog.IMAPSourceSync),
		"POST /api/sources/google":                      recorded(accesslog.IMAPSourceAdd),
		"POST /api/sources/google/client":               recorded(accesslog.OAuthClientSave),
		"POST /api/sources/google/finish":               recorded(accesslog.IMAPSourceSignIn),
		"POST /api/sources/smtp":                        recorded(accesslog.SMTPSourceAdd),
		"PATCH /api/sources/smtp/{id}":                  recordedSMTPSource(accesslog.SMTPSourceEdit),
		"DELETE /api/sources/smtp/{id}":                 recordedSMTPSource(accesslog.SMTPSourceRemove),
		"POST /api/sources/smtp/{id}/replace-address":   recordedSMTPSource(accesslog.SMTPSourceReplaceAddress),
		"GET /api/access-log":                           recorded(accesslog.LogOpen),
		"GET /api/access-log/csv":                       recorded(accesslog.LogDownload),
	}
	provider := &ProviderSignIn{Routes: []PublicRoute{{Path: "/api/outside"}}}
	for _, r := range append(routes(), added(provider)...) {
		rule, ok := want[r.pattern()]
		if !ok {
			rule = notRecorded
		}
		if r.record != rule {
			t.Errorf("%s records %+v, want %+v", r.pattern(), r.record, rule)
		}
		if r.record.action != (accesslog.Action{}) && r.access != signedIn {
			t.Errorf("%s records an action, and has no session that names the person", r.pattern())
		}
		delete(want, r.pattern())
	}
	if len(want) != 0 {
		t.Errorf("no such routes: %v", want)
	}
}

func TestRouteWithoutARecordRuleAnswers403(t *testing.T) {
	t.Parallel()
	var ran atomic.Bool
	h := newHarness(t, append(routes(),
		route{method: http.MethodGet, path: "/api/open", access: public, handler: recordRun(&ran)},
		route{method: http.MethodGet, path: "/api/private", access: signedIn, handler: recordRun(&ran)},
	))
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	for _, path := range []string{"/api/open", "/api/private"} {
		for name, change := range map[string]func(*http.Request){"no session": nil, "a session": session} {
			t.Run(path+" with "+name, func(t *testing.T) {
				response, body := h.do(t, http.MethodGet, path, change)
				assertJSONResponse(t, response, body, http.StatusForbidden, `{"error":"no_record_rule"}`)
				if ran.Load() {
					t.Fatal("the handler ran")
				}
			})
		}
	}
}

// Everything the interface asks for to show a message is one record, and each
// file saved is another.
func TestOpeningAndDownloadingLeaveRecords(t *testing.T) {
	t.Parallel()
	h, session := recordingHarness(t, routes(), harnessOptions{views: "1"})
	id := h.importMail(t, session, richMail(), "report.eml")
	imported := fmt.Sprintf("message_import %d done", id)
	h.assertRecorded(t, imported)

	message := fmt.Sprintf("/api/messages/%d", id)
	for _, path := range []string{"", "/content", "/text", "/html", "/html?images=1", "/original", "/attachments/2", "/attachments/2"} {
		response, body := h.do(t, http.MethodGet, message+path, session)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d %s, want 200", message+path, response.StatusCode, body)
		}
	}
	h.assertRecorded(t, imported,
		fmt.Sprintf("message_open %d done", id),
		fmt.Sprintf("original_download %d done", id),
		fmt.Sprintf("attachment_download %d done", id),
		fmt.Sprintf("attachment_download %d done", id))

	// Another person's look at the same message is theirs.
	h.createAccount(t, "second@example.test")
	h.do(t, http.MethodGet, message+"/content", h.signIn(t, "second@example.test"))
	var email string
	if err := h.db.Reader.QueryRow(
		`SELECT account.email FROM access_record r JOIN account ON account.id = r.account_id ORDER BY r.id DESC LIMIT 1`).Scan(&email); err != nil {
		t.Fatal(err)
	}
	if email != "second@example.test" {
		t.Errorf("the last record names %s, want second@example.test", email)
	}
}

// A request that asks for nothing leaves no record: one without a session, one
// that names no message or source, and one to a server that keeps no log.
func TestRequestsThatLeaveNoRecord(t *testing.T) {
	t.Parallel()
	h, session := recordingHarness(t, routes(), harnessOptions{})
	id := h.importMail(t, session, mail("unseen"), "unseen.eml")
	for _, r := range routes() {
		if r.record.action == (accesslog.Action{}) {
			continue
		}
		if response, body := h.do(t, r.method, concretePath(r.path, id), nil); response.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s without a session = %d %s, want 401", r.pattern(), response.StatusCode, body)
		}
		if r.record.about == aboutNothing {
			continue
		}
		for _, name := range []string{"0", "01", "-1", "word", "99999999999999999999"} {
			path := concretePath(strings.Replace(r.path, "{id}", name, 1), 2)
			response, body := h.do(t, r.method, path, session)
			assertJSONResponse(t, response, body, http.StatusNotFound, `{"error":"not_found"}`)
		}
	}
	h.assertRecorded(t, fmt.Sprintf("message_import %d done", id))

	public := newHarness(t, routes())
	public.createAccount(t, "admin@example.test")
	session = public.signIn(t, "admin@example.test")
	id = public.importMail(t, session, mail("unrecorded"), "unrecorded.eml")
	if response, body := public.do(t, http.MethodGet, fmt.Sprintf("/api/messages/%d", id), session); response.StatusCode != http.StatusOK {
		t.Errorf("GET on a server without an access log = %d %s, want 200", response.StatusCode, body)
	}
	public.assertRecorded(t)
}

// failInserts makes the catalog refuse new rows in table, as a full disk would,
// until the returned function runs.
func (h *harness) failInserts(t *testing.T, table string) (restore func()) {
	t.Helper()
	exec := func(statement string) {
		t.Helper()
		if _, err := h.db.Writer.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TRIGGER no_space BEFORE INSERT ON " + table + " BEGIN SELECT RAISE(ABORT, 'no space'); END")
	return func() { exec("DROP TRIGGER no_space") }
}

// If the record can't be saved, nothing happens and nothing leaves the archive.
func TestNoRecordNoAccess(t *testing.T) {
	t.Parallel()
	h, session := recordingHarness(t, routes(), harnessOptions{views: "1"})
	id := h.importMail(t, session, leakMail(), "leak.eml")
	h.failInserts(t, "access_record")
	var checked int
	for _, r := range routes() {
		if r.record.action == (accesslog.Action{}) || r.record.always {
			continue
		}
		checked++
		t.Run(r.pattern(), func(t *testing.T) {
			before := h.log.String()
			response, body := h.do(t, r.method, concretePath(strings.Replace(r.path, "{position}", "2", 1), id), session)
			assertJSONResponse(t, response, body, http.StatusServiceUnavailable, `{"error":"access_not_recorded"}`)
			text := answerText(response, body)
			for _, marker := range leakMarkers {
				if strings.Contains(text, marker) {
					t.Errorf("the refusal holds %s: %s", marker, text)
				}
			}
			if line := strings.TrimPrefix(h.log.String(), before); !strings.Contains(line, "no space") || !strings.Contains(line, quote(r.pattern())) {
				t.Errorf("the log says %q, want the route and the reason", line)
			}
		})
	}
	if checked == 0 {
		t.Fatal("no route records anything")
	}
	h.assertRecorded(t, fmt.Sprintf("message_import %d done", id))
	// What isn't recorded still works.
	if response, body := h.do(t, http.MethodGet, "/api/messages", session); response.StatusCode != http.StatusOK {
		t.Errorf("GET /api/messages = %d %s, want 200", response.StatusCode, body)
	}

	// Nobody has to stay signed in because the disk is full.
	before := h.log.String()
	if response, body := h.do(t, http.MethodDelete, "/api/session", session); response.StatusCode != http.StatusNoContent {
		t.Errorf("DELETE /api/session = %d %s, want 204", response.StatusCode, body)
	}
	if response, body := h.do(t, http.MethodGet, "/api/messages", session); response.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /api/messages after signing out = %d %s, want 401", response.StatusCode, body)
	}
	if line := strings.TrimPrefix(h.log.String(), before); !strings.Contains(line, `"access record not saved"`) || !strings.Contains(line, "no space") {
		t.Errorf("the log says %q, want that the record is missing and why", line)
	}
}

// A body or an export names messages after the record was begun. Without their
// names, nothing happens to them.
func TestNoMessagesInTheRecordNoAccess(t *testing.T) {
	t.Parallel()
	h, session := recordingHarness(t, routes(), harnessOptions{})
	first := h.importMail(t, session, leakMail(), "leak.eml")
	second := h.importMail(t, session, mail("second"), "second.eml")
	h.recordProcessed(t, first, unreadable())
	h.recordProcessed(t, second, unreadable())
	export := h.startExport(t, session, first, second)
	restore := h.failInserts(t, "access_record_message")

	refused := `{"error":"access_not_recorded"}`
	for _, path := range []string{"/api/processing-problems/delete", "/api/processing-problems/retry"} {
		response, body := h.send(t, http.MethodPost, path, strings.NewReader(exportBody(first, second)), session)
		assertJSONResponse(t, response, body, http.StatusServiceUnavailable, refused)
	}
	response, body := h.do(t, http.MethodGet, export.FileAddress, session)
	assertJSONResponse(t, response, body, http.StatusServiceUnavailable, refused)
	if got := h.rowCount(t, "SELECT COUNT(*) FROM problem_operation"); got != 0 {
		t.Errorf("%d operations started, want none", got)
	}

	// An import is stored by the time its message has an ID, so it stands.
	before := h.log.String()
	response, body = h.send(t, http.MethodPost, "/api/imports", bytes.NewReader(mail("third")), session)
	if response.StatusCode != http.StatusCreated {
		t.Errorf("POST /api/imports = %d %s, want 201", response.StatusCode, body)
	}
	if line := strings.TrimPrefix(h.log.String(), before); !strings.Contains(line, `"access record not saved"`) {
		t.Errorf("the log says %q, want that the record is incomplete", line)
	}

	restore()
	h.fetchExport(t, session, export)
	h.assertRecorded(t,
		fmt.Sprintf("message_import %d done", first),
		fmt.Sprintf("message_import %d done", second),
		"message_delete - failed",
		"processing_retry - failed",
		"export_download - failed",
		"message_import - done",
		fmt.Sprintf("export_download %d,%d done", first, second))
}

func TestActionsOnMessagesLeaveRecords(t *testing.T) {
	t.Parallel()
	h, session := recordingHarness(t, routes(), harnessOptions{})
	first := h.importMail(t, session, mail("first"), "first.eml")
	second := h.importMail(t, session, mail("second"), "second.eml")
	third := h.importMail(t, session, mail("third"), "third.eml")
	for _, file := range [][]byte{mail("first"), {}} {
		h.send(t, http.MethodPost, "/api/imports", bytes.NewReader(file), session)
	}
	for _, id := range []int64{first, second, third} {
		h.recordProcessed(t, id, unreadable())
	}

	export := h.startExport(t, session, first, second)
	h.fetchExport(t, session, export)
	if response, body := h.do(t, http.MethodGet, export.FileAddress, session); response.StatusCode != http.StatusNotFound {
		t.Errorf("the same file again = %d %s, want 404", response.StatusCode, body)
	}
	h.send(t, http.MethodPost, "/api/processing-problems/delete", strings.NewReader(exportBody(first, 4711)), session)
	h.send(t, http.MethodPost, deletePath(first), strings.NewReader(deleteBody(strings.Repeat("a", 20))), session)
	h.send(t, http.MethodPost, "/api/processing-problems/delete", strings.NewReader(exportBody(second)), session)
	h.send(t, http.MethodPost, "/api/processing-problems/delete", strings.NewReader(`{"message_ids":[]}`), session)
	h.send(t, http.MethodPost, "/api/processing-problems/retry", strings.NewReader(exportBody(third)), session)

	h.assertRecorded(t,
		fmt.Sprintf("message_import %d done", first),
		fmt.Sprintf("message_import %d done", second),
		fmt.Sprintf("message_import %d done", third),
		fmt.Sprintf("message_import %d done", first),
		"message_import - refused",
		fmt.Sprintf("export_download %d,%d done", first, second),
		"export_download - refused",
		fmt.Sprintf("message_delete %d,4711 refused", first),
		fmt.Sprintf("message_delete %d done", first),
		fmt.Sprintf("message_delete %d done", second),
		"message_delete - refused",
		fmt.Sprintf("processing_retry %d done", third))
}

func TestOtherActionsLeaveRecords(t *testing.T) {
	t.Parallel()
	h, session := recordingHarness(t, routes(), harnessOptions{})
	h.send(t, http.MethodPost, "/api/search", strings.NewReader(searchBody("quartals", 1)), session)
	h.send(t, http.MethodPost, "/api/search/ids", strings.NewReader(idsBody(t, map[string]any{"words": "quartals"})), session)
	h.do(t, http.MethodPost, "/api/search/rebuild", session)
	h.do(t, http.MethodPost, "/api/integrity/check", session)
	source := h.addSMTPSource(t, session, smtpSourceBody)
	path := fmt.Sprintf("/api/sources/smtp/%d", source.ID)
	h.send(t, http.MethodPost, "/api/sources/smtp", strings.NewReader(`{"name":""}`), session)
	h.send(t, http.MethodPatch, path, strings.NewReader(`{"name":"Renamed"}`), session)
	h.do(t, http.MethodPost, path+"/replace-address", session)
	h.do(t, http.MethodDelete, path, session)
	h.do(t, http.MethodDelete, "/api/sources/smtp/4711", session)
	h.do(t, http.MethodDelete, "/api/session", session)

	about := fmt.Sprintf("smtp:%d", source.ID)
	h.assertRecorded(t,
		// This server has no search program.
		"search - failed",
		"search - failed",
		"search_rebuild_start - failed",
		"integrity_check_start - done",
		"smtp_source_add "+about+" done",
		"smtp_source_add - refused",
		"smtp_source_edit "+about+" done",
		"smtp_source_replace_address "+about+" done",
		"smtp_source_remove "+about+" done",
		"smtp_source_remove smtp:4711 refused",
		"sign_out - done")
}

func TestMailboxActionsLeaveRecords(t *testing.T) {
	t.Parallel()
	double := newMailbox(t)
	h, session := recordingHarness(t, routes(), harnessOptions{key: true, roots: trusting(t, double), start: true})
	id := h.addOverHTTP(t, session, sourceBody(t, double))
	path := fmt.Sprintf("/api/sources/%d", id)
	h.send(t, http.MethodPatch, path, strings.NewReader(`{"name":"Renamed"}`), session)
	for _, action := range []string{"pause", "sync", "resume"} {
		h.do(t, http.MethodPost, path+"/"+action, session)
	}
	h.waitUntilWaiting(t, session, id)
	h.do(t, http.MethodPost, path+"/sync", session)
	h.do(t, http.MethodDelete, path, session)

	about := fmt.Sprintf("imap:%d", id)
	h.assertRecorded(t,
		"imap_source_add "+about+" done",
		"imap_source_edit "+about+" done",
		"imap_source_pause "+about+" done",
		"imap_source_sync "+about+" refused",
		"imap_source_resume "+about+" done",
		"imap_source_sync "+about+" done",
		"imap_source_remove "+about+" done")
}

// Whoever opens a mailbox at Google leaves a record, and so does replacing the
// access that a source has.
func TestGoogleMailboxActionsLeaveRecords(t *testing.T) {
	t.Parallel()
	google := newGoogleMailbox(t)
	h, session := recordingHarness(t, routes(), harnessOptions{
		key: true, roots: trusting(t, google.mail), google: google.provider(t), start: true,
	})
	g := &googleHarness{harness: h, google: google, session: fromBrowser(session)}
	g.saveClient(t)
	g.post(t, "/finish", `{"state":"unknown","code":"code"}`)
	g.add(t)
	response, answer := g.post(t, "/finish", google.finishBody(t, g.page(t, `{"source_id":1}`)))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("connect again = %d %s", response.StatusCode, answer)
	}

	h.assertRecorded(t,
		"oauth_client_save - done",
		"imap_source_sign_in - refused",
		"imap_source_sign_in - done",
		"imap_source_add imap:1 done",
		"imap_source_sign_in imap:1 done")
}

// The server stops reading a body that is over its limit, so it has to close
// the connection. The record of the request doesn't get in the way.
func TestOversizedBodyClosesTheConnection(t *testing.T) {
	t.Parallel()
	h, session := recordingHarness(t, routes(), harnessOptions{})
	body := `{"name":"` + strings.Repeat("a", maxSourceBody) + `"}`
	response, answer := h.send(t, http.MethodPost, "/api/sources/smtp", strings.NewReader(body), session)
	assertJSONResponse(t, response, answer, http.StatusBadRequest, `{"error":"invalid_fields","fields":[]}`)
	if !response.Close {
		t.Error("the connection stays open")
	}
	h.assertRecorded(t, "smtp_source_add - refused")
}

func TestOutcomes(t *testing.T) {
	t.Parallel()
	answers := func(path string, handler func(*server, http.ResponseWriter, *http.Request)) route {
		return route{method: http.MethodGet, path: path, access: signedIn, record: recordedMessage(accesslog.OriginalDownload), handler: handler}
	}
	h, session := recordingHarness(t, append(routes(),
		answers("/api/test/{id}/empty", func(*server, http.ResponseWriter, *http.Request) {}),
		answers("/api/test/{id}/broken-off", func(_ *server, w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "half")
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		}),
		answers("/api/test/{id}/no-answer", func(*server, http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }),
		answers("/api/test/{id}/defect", func(*server, http.ResponseWriter, *http.Request) { panic("a defect") }),
	), harnessOptions{})
	id := h.importMail(t, session, mail("damaged"), "damaged.eml")
	h.writeBlob(t, testutil.SHA256Hex(mail("damaged")), []byte("other bytes"))

	for _, tt := range []struct {
		path string
		want string
	}{
		{fmt.Sprintf("/api/messages/%d/original", id), fmt.Sprintf("original_download %d failed", id)},
		{"/api/messages/4711/original", "original_download 4711 refused"},
		{"/api/test/1/empty", "original_download 1 done"},
		{"/api/test/2/broken-off", "original_download 2 cut"},
		{"/api/test/3/no-answer", "original_download 3 cut"},
		{"/api/test/4/defect", "original_download 4 failed"},
	} {
		before := len(h.recorded(t))
		request, err := http.NewRequest(http.MethodGet, h.server.URL+tt.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		session(request)
		if response, err := testClient.Do(request); err == nil {
			_, _ = io.Copy(io.Discard, response.Body)
			response.Body.Close()
		}
		waitFor(t, tt.want, func() bool {
			got := h.recorded(t)
			return len(got) == before+1 && got[before] == tt.want
		})
	}
}

// Someone who steps through messages leaves before the slow ones are read. That
// isn't the server's failure.
func TestLeavingCutsTheRecord(t *testing.T) {
	t.Parallel()
	h, session := recordingHarness(t, routes(), harnessOptions{views: "hang"})
	id := h.importMail(t, session, mail("left"), "left.eml")
	h.recordProcessed(t, id, processedResult(archive.Processed, testNow, &archive.Summary{Subject: text("left")}))

	conn, err := net.Dial("tcp", h.server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodGet, h.server.URL+fmt.Sprintf("/api/messages/%d/content", id), nil)
	if err != nil {
		t.Fatal(err)
	}
	session(request)
	if err := request.Write(conn); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the worker to hold the request", func() bool {
		held, err := os.ReadDir(h.markers)
		return err == nil && len(held) == 1
	})
	imported := fmt.Sprintf("message_import %d done", id)
	h.assertRecorded(t, imported, fmt.Sprintf("message_open %d unknown", id))
	conn.Close()
	h.assertRecorded(t, imported, fmt.Sprintf("message_open %d cut", id))
}

// Records say which message, and nothing that was in it or that was searched.
func TestRecordsHoldNoContent(t *testing.T) {
	t.Parallel()
	h, session := recordingHarness(t, routes(), harnessOptions{views: "1"})
	id := h.importMail(t, session, leakMail(), leakFileName+".eml")
	for _, path := range []string{"/content", "/text", "/html", "/original", "/attachments/2"} {
		h.do(t, http.MethodGet, fmt.Sprintf("/api/messages/%d%s", id, path), session)
	}
	h.send(t, http.MethodPost, "/api/search", strings.NewReader(searchBody(leakSubject, 1)), session)
	response, body := h.do(t, http.MethodGet, "/api/access-log", session)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/access-log = %d %s, want 200", response.StatusCode, body)
	}
	stored := strings.ToLower(body)
	for _, table := range []string{"access_record", "access_record_message"} {
		rows, err := h.db.Reader.Query("SELECT * FROM " + table)
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values := make([]any, len(columns))
			for i := range values {
				values[i] = new(any)
			}
			if err := rows.Scan(values...); err != nil {
				t.Fatal(err)
			}
			for _, value := range values {
				stored += strings.ToLower(fmt.Sprintf(" %v", *value.(*any)))
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	if !strings.Contains(stored, "attachment_download") {
		t.Fatalf("the records lack the download, so a leak wouldn't show: %s", stored)
	}
	for _, marker := range leakMarkers {
		if strings.Contains(stored, marker) {
			t.Errorf("the access log holds %s:\n%s", marker, stored)
		}
	}
}

func TestReadingTheAccessLog(t *testing.T) {
	t.Parallel()
	h, session := recordingHarness(t, routes(), harnessOptions{})
	first := h.importMail(t, session, mail("read"), "read.eml")
	second := h.importMail(t, session, mail("other"), "other.eml")
	source := h.addSMTPSource(t, session, smtpSourceBody)
	h.do(t, http.MethodDelete, fmt.Sprintf("/api/sources/smtp/%d", source.ID), session)
	h.do(t, http.MethodPost, "/api/sources/4711/sync", session)
	h.fetchExport(t, session, h.startExport(t, session, first, second))
	h.waitForOutcome(t, "export_download", "done")
	h.clock.Advance(1500 * time.Millisecond)

	response, body := h.do(t, http.MethodGet, "/api/access-log", session)
	record := func(id int, action, outcome, more string) string {
		return fmt.Sprintf(`{"id":%d,"recorded_at":"2026-11-06T15:50:52.123Z","actor":"person","account_email":"admin@example.test",`+
			`"action":%q,"outcome":%q,%s}`, id, action, outcome, more)
	}
	const about = `"message_id":%s,"messages":%d,"about_account_email":%s,"source":%s`
	nothing := fmt.Sprintf(about, "null", 0, "null", "null")
	removed := fmt.Sprintf(about, "null", 0, "null", fmt.Sprintf(`{"type":"smtp","id":%d,"name":"Office Postfix","removed":true}`, source.ID))
	want := []string{
		// The request's own record comes first, and is done, because this
		// answer arrived.
		strings.Replace(record(10, "access_log_open", "done", nothing), "52.123Z", "53.623Z", 1),
		record(9, "export_download", "done", fmt.Sprintf(about, "null", 2, "null", "null")),
		record(8, "imap_source_sync", "refused", fmt.Sprintf(about, "null", 0, "null", `{"type":"imap","id":4711,"name":null,"removed":false}`)),
		record(7, "smtp_source_remove", "done", removed),
		record(6, "smtp_source_add", "done", removed),
		record(5, "message_import", "done", fmt.Sprintf(about, strconv.FormatInt(second, 10), 1, "null", "null")),
		record(4, "message_import", "done", fmt.Sprintf(about, strconv.FormatInt(first, 10), 1, "null", "null")),
		record(3, "sign_in_password", "done", nothing),
		`{"id":2,"recorded_at":"2026-11-06T15:50:52.123Z","actor":"host","account_email":null,"action":"account_create","outcome":"done",` +
			fmt.Sprintf(about, "null", 0, `"admin@example.test"`, "null") + `}`,
		`{"id":1,"recorded_at":"2026-11-06T15:50:52.123Z","actor":"server","account_email":null,"action":"recording_on","outcome":"done",` + nothing + `}`,
	}
	const accounts = `"accounts":[{"id":1,"email":"admin@example.test"}]`
	assertJSONResponse(t, response, body, http.StatusOK,
		`{"items":[`+strings.Join(want, ",")+`],"page":1,"page_size":50,"total":10,`+accounts+`}`)

	// Turning the page is the same look at the log.
	response, body = h.do(t, http.MethodGet, "/api/access-log?page=2", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"items":[],"page":2,"page_size":50,"total":10,`+accounts+`}`)
	for _, page := range []string{"0", "x", "1&page=2", ""} {
		response, body = h.do(t, http.MethodGet, "/api/access-log?page="+page, session)
		assertJSONResponse(t, response, body, http.StatusBadRequest, `{"error":"bad_page"}`)
	}
}

func TestFilteringTheAccessLog(t *testing.T) {
	t.Parallel()
	h, admin := recordingHarness(t, routes(), harnessOptions{})
	h.createAccount(t, "second@example.test")
	second := h.signIn(t, "second@example.test")
	id := h.importMail(t, admin, mail("filtered"), "filtered.eml")
	h.clock.Advance(time.Hour)
	message := fmt.Sprintf("/api/messages/%d", id)
	h.do(t, http.MethodGet, message, admin)
	h.do(t, http.MethodGet, message, second)

	const opened = "2026-11-06T17%3A50%3A52.123%2B01%3A00" // An hour after the start.
	for _, tt := range []struct {
		query string
		want  string
	}{
		{fmt.Sprintf("message_id=%d", id), "second message_open, admin message_open, admin message_import"},
		{"account_id=2&message_id=1", "second message_open"},
		{"action=message_open", "second message_open, admin message_open"},
		{"action=message_open&account_id=1", "admin message_open"},
		{"message_id=1&from=" + opened, "second message_open, admin message_open"},
		{"message_id=1&before=" + opened, "admin message_import"},
		{"message_id=4711", ""},
		{"action=not_an_action", ""},
	} {
		response, body := h.do(t, http.MethodGet, "/api/access-log?"+tt.query, admin)
		var answer struct {
			Items []struct {
				Email  string `json:"account_email"`
				Action string `json:"action"`
			} `json:"items"`
			Total int `json:"total"`
		}
		if err := json.Unmarshal([]byte(body), &answer); err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s: %v", tt.query, response.StatusCode, body, err)
		}
		got := make([]string, len(answer.Items))
		for i, item := range answer.Items {
			got[i] = strings.TrimSuffix(item.Email, "@example.test") + " " + item.Action
		}
		if got := strings.Join(got, ", "); got != tt.want || answer.Total != len(answer.Items) {
			t.Errorf("%s: %q of %d, want %q", tt.query, got, answer.Total, tt.want)
		}
	}

	for _, query := range []string{
		"account_id=0", "account_id=", "account_id=01", "account_id=admin%40example.test", "account_id=1&account_id=2",
		"message_id=-1", "message_id=99999999999999999999", "action=", "from=2026-11-06", "from=", "before=now",
	} {
		for _, path := range []string{"/api/access-log?", "/api/access-log/csv?"} {
			response, body := h.do(t, http.MethodGet, path+query, admin)
			assertJSONResponse(t, response, body, http.StatusBadRequest, `{"error":"bad_filter"}`)
		}
	}
}

// Whoever may not read the log still leaves a record of trying, and everything
// else is recorded as before.
func TestClosedAccessLog(t *testing.T) {
	t.Parallel()
	var open atomic.Bool
	h, session := recordingHarness(t, routes(), harnessOptions{accessLog: open.Load})
	id := h.importMail(t, session, mail("closed"), "closed.eml")

	response, body := h.do(t, http.MethodGet, "/api/access-log", session)
	assertJSONResponse(t, response, body, http.StatusForbidden, `{"error":"access_log_closed"}`)
	h.do(t, http.MethodGet, "/api/messages/"+strconv.FormatInt(id, 10), session)
	response, body = h.do(t, http.MethodGet, "/api/access-log/csv", session)
	assertJSONResponse(t, response, body, http.StatusForbidden, `{"error":"access_log_closed"}`)
	h.assertRecorded(t, fmt.Sprintf("message_import %d done", id),
		"access_log_open - refused", fmt.Sprintf("message_open %d done", id), "access_log_download - refused")

	for _, want := range []string{"closed", "open"} {
		open.Store(want == "open")
		if got := h.sessionAccessLog(t, session); got != want {
			t.Errorf("the session says %q, want %q", got, want)
		}
	}
	if response, body := h.do(t, http.MethodGet, "/api/access-log", session); response.StatusCode != http.StatusOK {
		t.Errorf("GET once it's open again = %d %s, want 200", response.StatusCode, body)
	}
}

func TestServerWithoutAnAccessLog(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	for _, path := range []string{"/api/access-log", "/api/access-log/csv"} {
		response, body := h.do(t, http.MethodGet, path, session)
		assertJSONResponse(t, response, body, http.StatusNotFound, `{"error":"not_found"}`)
	}
	if got := h.sessionAccessLog(t, session); got != "" {
		t.Errorf("the session says %q, want nothing about an access log", got)
	}
}

func (h *harness) sessionAccessLog(t *testing.T, session func(*http.Request)) string {
	t.Helper()
	response, body := h.do(t, http.MethodGet, "/api/session", session)
	var answer struct {
		AccessLog string `json:"access_log"`
	}
	if err := json.NewDecoder(bytes.NewReader([]byte(body))).Decode(&answer); err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/session = %d %s: %v", response.StatusCode, body, err)
	}
	return answer.AccessLog
}
