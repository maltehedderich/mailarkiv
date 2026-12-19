package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/archive"
)

// deletionRoutes adds the message sheet's deletion to the route table.
func deletionRoutes() []Route { return append(Routes(), deleteMessageRoute) }

func deleteBody(key string) string { return fmt.Sprintf(`{"request_id":%q}`, key) }

func deletePath(id int64) string { return fmt.Sprintf("/api/messages/%d/delete", id) }

// deletedSnapshot is the operation a single deletion answers with before
// cleanup has run.
func deletedSnapshot(key string, id int64) string {
	return fmt.Sprintf(`{"id":%q,"action":"delete","total":1,"done":0,"remaining":0,"original":0,"worker":0,"removed_ids":[%d]}`, key, id)
}

func (h *harness) rowCount(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := h.db.Reader.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// assertReadable checks that the message and its history can still be read.
func (h *harness) assertReadable(t *testing.T, session func(*http.Request), id int64) {
	t.Helper()
	if response, body := h.do(t, http.MethodGet, fmt.Sprintf("/api/messages/%d", id), session); response.StatusCode != http.StatusOK {
		t.Errorf("message %d's history = %d %s, want 200", id, response.StatusCode, body)
	}
}

// A refused deletion changes nothing and writes no audit entry. Every answer
// carries the response marker.
func TestDeleteMessageRefused(t *testing.T) {
	t.Parallel()
	h := newHarness(t, deletionRoutes())
	h.createAccount(t, "admin@example.test")
	h.createAccount(t, "other@example.test")
	admin := h.signIn(t, "admin@example.test")
	other := h.signIn(t, "other@example.test")
	id := h.importMail(t, admin, mail("Keep"), "keep.eml")
	retried := h.importMail(t, admin, mail("Retried"), "retried.eml")
	exported := h.importMail(t, admin, mail("Exported"), "exported.eml")
	h.recordProcessed(t, retried, unreadable())
	retry := `{"request_id":"unfinished-retry-key-0001","message_ids":[` + fmt.Sprint(retried) + `]}`
	if response, body := h.send(t, http.MethodPost, "/api/processing-problems/retry", strings.NewReader(retry), admin); response.StatusCode != http.StatusAccepted {
		t.Fatalf("start the retry = %d %s", response.StatusCode, body)
	}
	h.startExport(t, admin, exported)
	before := h.counts(t)
	operations := h.rowCount(t, "SELECT COUNT(*) FROM problem_operation")
	logBefore := h.log.String()

	const key = "sheet-deletion-key-0001"
	path := deletePath(id)
	invalidFields := `{"error":"invalid_fields","fields":[]}`
	badKey := `{"error":"bad_request_id"}`
	notFound := `{"error":"not_found"}`
	cases := []struct {
		name    string
		method  string
		path    string
		body    string
		session func(*http.Request)
		status  int
		want    string
	}{
		{"a read", http.MethodGet, path, "", admin, http.StatusNotFound, notFound},
		{"a read without a session", http.MethodGet, path, "", nil, http.StatusUnauthorized, noSession},
		{"no session", http.MethodPost, path, deleteBody(key), nil, http.StatusUnauthorized, noSession},
		{"Sec-Fetch-Site cross-site", http.MethodPost, path, deleteBody(key), both(admin, withHeader("Sec-Fetch-Site", "cross-site")), http.StatusForbidden, crossOrigin},
		{"Origin of another site", http.MethodPost, path, deleteBody(key), both(admin, withHeader("Origin", "http://elsewhere.test")), http.StatusForbidden, crossOrigin},

		{"a word", http.MethodPost, "/api/messages/abc/delete", deleteBody(key), admin, http.StatusNotFound, notFound},
		{"zero", http.MethodPost, "/api/messages/0/delete", deleteBody(key), admin, http.StatusNotFound, notFound},
		{"a negative ID", http.MethodPost, "/api/messages/-1/delete", deleteBody(key), admin, http.StatusNotFound, notFound},
		{"a plus sign", http.MethodPost, fmt.Sprintf("/api/messages/+%d/delete", id), deleteBody(key), admin, http.StatusNotFound, notFound},
		{"a leading zero", http.MethodPost, fmt.Sprintf("/api/messages/0%d/delete", id), deleteBody(key), admin, http.StatusNotFound, notFound},
		{"a fraction", http.MethodPost, fmt.Sprintf("/api/messages/%d.0/delete", id), deleteBody(key), admin, http.StatusNotFound, notFound},
		{"past 2^63-1", http.MethodPost, "/api/messages/9223372036854775808/delete", deleteBody(key), admin, http.StatusNotFound, notFound},
		{"two IDs", http.MethodPost, fmt.Sprintf("/api/messages/%d,%d/delete", id, retried), deleteBody(key), admin, http.StatusNotFound, notFound},
		{"two path segments", http.MethodPost, fmt.Sprintf("/api/messages/%d/%d/delete", id, retried), deleteBody(key), admin, http.StatusNotFound, notFound},

		{"a query", http.MethodPost, path + "?confirm=1", deleteBody(key), admin, http.StatusBadRequest, invalidFields},
		{"not JSON", http.MethodPost, path, "request_id=" + key, admin, http.StatusBadRequest, invalidFields},
		{"a list", http.MethodPost, path, `["` + key + `"]`, admin, http.StatusBadRequest, invalidFields},
		{"message_ids", http.MethodPost, path, fmt.Sprintf(`{"request_id":%q,"message_ids":[%d]}`, key, id), admin, http.StatusBadRequest, invalidFields},
		{"another field", http.MethodPost, path, fmt.Sprintf(`{"request_id":%q,"note":"x"}`, key), admin, http.StatusBadRequest, invalidFields},
		{"a second value", http.MethodPost, path, deleteBody(key) + ` {}`, admin, http.StatusBadRequest, invalidFields},
		{"over 1 KiB", http.MethodPost, path, fmt.Sprintf(`{"request_id":%q%s}`, key, strings.Repeat(" ", 1<<10)), admin, http.StatusBadRequest, invalidFields},
		{"a number for the key", http.MethodPost, path, `{"request_id":123456789012345678901234}`, admin, http.StatusBadRequest, invalidFields},

		{"no key", http.MethodPost, path, `{}`, admin, http.StatusBadRequest, badKey},
		{"a null key", http.MethodPost, path, `{"request_id":null}`, admin, http.StatusBadRequest, badKey},
		{"an empty key", http.MethodPost, path, deleteBody(""), admin, http.StatusBadRequest, badKey},
		{"19 characters", http.MethodPost, path, deleteBody(strings.Repeat("k", 19)), admin, http.StatusBadRequest, badKey},
		{"65 characters", http.MethodPost, path, deleteBody(strings.Repeat("k", 65)), admin, http.StatusBadRequest, badKey},
		{"a space", http.MethodPost, path, deleteBody("sheet deletion key 0001"), admin, http.StatusBadRequest, badKey},
		{"a dot", http.MethodPost, path, deleteBody("sheet.deletion.key.0001"), admin, http.StatusBadRequest, badKey},

		{"an unknown ID", http.MethodPost, deletePath(id + 1000), deleteBody(key), admin, http.StatusConflict,
			fmt.Sprintf(`{"error":"stale_selection","removed_ids":[%d]}`, id+1000)},
		{"2^63-1", http.MethodPost, "/api/messages/9223372036854775807/delete", deleteBody(key), admin, http.StatusConflict,
			`{"error":"stale_selection","removed_ids":[9223372036854775807]}`},
		{"an unfinished retry", http.MethodPost, deletePath(retried), deleteBody(key), admin, http.StatusConflict, `{"error":"selection_busy"}`},
		{"a waiting export", http.MethodPost, deletePath(exported), deleteBody(key), admin, http.StatusConflict, `{"error":"selection_busy"}`},
		{"the retry's key", http.MethodPost, path, deleteBody("unfinished-retry-key-0001"), admin, http.StatusConflict, `{"error":"selection_busy"}`},
		{"the retry's key from another account", http.MethodPost, deletePath(retried), deleteBody("unfinished-retry-key-0001"), other, http.StatusConflict, `{"error":"selection_busy"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var body io.Reader
			if c.body != "" {
				body = strings.NewReader(c.body)
			}
			response, got := h.send(t, c.method, c.path, body, c.session)
			assertJSONResponse(t, response, got, c.status, c.want)
		})
	}

	if after := h.counts(t); after != before {
		t.Errorf("the refusals changed the archive from %+v to %+v", before, after)
	}
	if n := h.rowCount(t, "SELECT COUNT(*) FROM problem_operation"); n != operations {
		t.Errorf("%d operations after the refusals, want %d", n, operations)
	}
	for _, message := range []int64{id, retried, exported} {
		h.assertReadable(t, admin, message)
	}
	if got := h.log.String(); got != logBefore {
		t.Errorf("the refusals logged %q", strings.TrimPrefix(got, logBefore))
	}
}

// The sheet deletes a message in any processing state. The answer comes once
// the catalog has changed, before cleanup, and only the account that started
// the deletion can follow it.
func TestDeleteMessage(t *testing.T) {
	t.Parallel()
	h := newHarness(t, deletionRoutes())
	h.createAccount(t, "admin@example.test")
	h.createAccount(t, "other@example.test")
	admin := h.signIn(t, "admin@example.test")
	other := h.signIn(t, "other@example.test")
	control := h.importMail(t, admin, mail("Control"), "control.eml")
	h.recordProcessed(t, control, processedResult(archive.Processed, testNow, &archive.Summary{Subject: text("Control")}))

	states := []struct {
		name   string
		result *archive.ProcessingResult
	}{
		{"not processed", nil},
		{"processed", &archive.ProcessingResult{State: archive.Processed, ListDate: testNow, Summary: &archive.Summary{Subject: text("Processed")}}},
		{"processed with problems", &archive.ProcessingResult{
			State: archive.ProcessedWithProblems, ListDate: testNow, Summary: &archive.Summary{Subject: text("Partly")},
			Problems: []archive.Problem{{Position: "2", Kind: "invalid_encoding"}},
		}},
		{"unreadable", new(unreadable())},
	}
	for i, state := range states {
		t.Run(state.name, func(t *testing.T) {
			id := h.importMail(t, admin, mail(state.name), fmt.Sprintf("message-%d.eml", i))
			if state.result != nil {
				h.recordProcessed(t, id, *state.result)
			}
			before := h.counts(t)
			key := fmt.Sprintf("sheet-deletion-key-%04d", i)
			want := deletedSnapshot(key, id)

			response, body := h.send(t, http.MethodPost, deletePath(id), strings.NewReader(deleteBody(key)), admin)
			assertJSONResponse(t, response, body, http.StatusAccepted, want)

			// The original stays until cleanup, which has not run.
			after := h.counts(t)
			if after.messages != before.messages-1 || after.observations != before.observations-1 || after.blobs != before.blobs {
				t.Errorf("after the deletion the archive holds %+v, before %+v", after, before)
			}
			response, body = h.do(t, http.MethodGet, fmt.Sprintf("/api/messages/%d", id), admin)
			assertJSONResponse(t, response, body, http.StatusNotFound, `{"error":"not_found"}`)
			h.assertReadable(t, admin, control)

			operation := "/api/operations/" + key
			response, body = h.do(t, http.MethodGet, operation, admin)
			assertJSONResponse(t, response, body, http.StatusOK, want)
			response, body = h.do(t, http.MethodGet, operation, other)
			assertJSONResponse(t, response, body, http.StatusNotFound, `{"error":"unknown_operation"}`)
			response, body = h.do(t, http.MethodGet, operation, nil)
			assertJSONResponse(t, response, body, http.StatusUnauthorized, noSession)

			// A browser that lost the answer sends the same request again.
			response, body = h.send(t, http.MethodPost, deletePath(id), strings.NewReader(deleteBody(key)), admin)
			assertJSONResponse(t, response, body, http.StatusAccepted, want)
			if n := h.rowCount(t, "SELECT COUNT(*) FROM problem_item WHERE operation_id = ?", key); n != 1 {
				t.Errorf("%d items after the replay, want 1", n)
			}

			response, body = h.send(t, http.MethodPost, deletePath(id), strings.NewReader(deleteBody("fresh-deletion-key-0001")), admin)
			assertJSONResponse(t, response, body, http.StatusConflict, fmt.Sprintf(`{"error":"stale_selection","removed_ids":[%d]}`, id))
			response, body = h.send(t, http.MethodPost, deletePath(id), strings.NewReader(deleteBody(key)), other)
			assertJSONResponse(t, response, body, http.StatusConflict, `{"error":"selection_busy"}`)
			response, body = h.send(t, http.MethodPost, deletePath(control), strings.NewReader(deleteBody(key)), admin)
			assertJSONResponse(t, response, body, http.StatusConflict, `{"error":"selection_busy"}`)
			h.assertReadable(t, admin, control)
		})
	}
	if n := h.rowCount(t, "SELECT COUNT(*) FROM problem_operation WHERE action = 'delete' AND account_id = (SELECT id FROM account WHERE email = 'admin@example.test')"); n != len(states) {
		t.Errorf("%d deletion records, want %d", n, len(states))
	}
}

// Only a write that failed inside the catalog transaction answers
// catalog_write_failed. Nothing changes, and the same key works afterwards.
func TestDeleteMessageRolledBack(t *testing.T) {
	t.Parallel()
	h := newHarness(t, deletionRoutes())
	h.createAccount(t, "admin@example.test")
	admin := h.signIn(t, "admin@example.test")
	id := h.importMail(t, admin, mail("Held"), "held.eml")
	before := h.counts(t)
	if _, err := h.db.Writer.Exec("CREATE TRIGGER hold BEFORE DELETE ON message BEGIN SELECT RAISE(ABORT, 'held'); END"); err != nil {
		t.Fatal(err)
	}

	const key = "sheet-deletion-key-0001"
	response, body := h.send(t, http.MethodPost, deletePath(id), strings.NewReader(deleteBody(key)), admin)
	assertJSONResponse(t, response, body, http.StatusInternalServerError, `{"error":"catalog_write_failed"}`)
	if after := h.counts(t); after != before {
		t.Errorf("the failed write changed the archive from %+v to %+v", before, after)
	}
	if n := h.rowCount(t, "SELECT COUNT(*) FROM problem_operation"); n != 0 {
		t.Errorf("%d operations after the failed write, want none", n)
	}
	h.assertReadable(t, admin, id)
	response, body = h.do(t, http.MethodGet, "/api/operations/"+key, admin)
	assertJSONResponse(t, response, body, http.StatusNotFound, `{"error":"unknown_operation"}`)
	if log := h.log.String(); strings.Contains(log, key) || !strings.Contains(log, `"route":"POST /api/messages/{id}/delete"`) {
		t.Errorf("the log = %s, want the route and no request key", log)
	}

	if _, err := h.db.Writer.Exec("DROP TRIGGER hold"); err != nil {
		t.Fatal(err)
	}
	response, body = h.send(t, http.MethodPost, deletePath(id), strings.NewReader(deleteBody(key)), admin)
	assertJSONResponse(t, response, body, http.StatusAccepted, deletedSnapshot(key, id))
}

// confidential has a text and an HTML body and, at position 2, a PDF
// attachment, so every view route has something to show.
func confidential() []byte {
	return []byte("From: Anna Schmidt <anna@example.test>\r\nTo: admin@example.test\r\nSubject: Vertraulich\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=\"mix\"\r\n\r\n" +
		"--mix\r\nContent-Type: multipart/alternative; boundary=\"alt\"\r\n\r\n" +
		"--alt\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nVertraulicher Text.\r\n" +
		"--alt\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Vertraulicher Text.</p>\r\n--alt--\r\n" +
		"--mix\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=\"bericht.pdf\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQKJSUlRU9GCg==\r\n--mix--\r\n")
}

// messageWithHash is the ID of the message with these bytes.
func (h *harness) messageWithHash(t *testing.T, content []byte) int64 {
	t.Helper()
	var id int64
	if err := h.db.Reader.QueryRow("SELECT id FROM message WHERE content_hash = ?", hashOf(content)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// listedIDs reads the IDs of a list page or of Select all's answer.
func listedIDs(t *testing.T, response *http.Response, body string) []int64 {
	t.Helper()
	var answer struct {
		Items, Messages []struct {
			ID int64 `json:"id"`
		}
	}
	if response.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &answer) != nil {
		t.Fatalf("list = %d %s, want 200 with JSON", response.StatusCode, body)
	}
	var ids []int64
	for _, row := range append(answer.Items, answer.Messages...) {
		ids = append(ids, row.ID)
	}
	return ids
}

// collectedFrom is the count GET /api/sources/{id} reports.
func (h *harness) collectedFrom(t *testing.T, session func(*http.Request), source int64) int {
	t.Helper()
	response, body := h.do(t, http.MethodGet, fmt.Sprintf("/api/sources/%d", source), session)
	var answer struct {
		Collected int `json:"collected"`
	}
	if response.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &answer) != nil {
		t.Fatalf("GET /api/sources/%d = %d %s", source, response.StatusCode, body)
	}
	return answer.Collected
}

// Once a deletion is accepted, and before its cleanup has run, no fresh read
// finds the message: not the list, Select all, Processing problems, its
// history, content, text, preview, attachment or original, nor a new export.
// A download that opened the original before still finishes. The source keeps
// its other message, the mailbox is untouched, and signing out doesn't stop
// the cleanup.
func TestDeletedMessageUnreachable(t *testing.T) {
	t.Parallel()
	double := newMailbox(t)
	control := mail("Control")
	for _, content := range [][]byte{confidential(), control} {
		if _, err := double.AddMessage("INBOX", content, testNow); err != nil {
			t.Fatal(err)
		}
	}
	mailbox, err := double.Flags()
	if err != nil {
		t.Fatal(err)
	}
	h := newHarnessWith(t, deletionRoutes(), harnessOptions{key: true, roots: trusting(t, double), start: true, views: "1", smallBuffers: true})
	h.createAccount(t, "admin@example.test")
	admin := h.signIn(t, "admin@example.test")
	source := h.addOverHTTP(t, admin, sourceBody(t, double))
	target, kept := h.messageWithHash(t, confidential()), h.messageWithHash(t, control)
	h.recordProcessed(t, target, processedResult(archive.ProcessedWithProblems, testNow, &archive.Summary{Subject: text("Vertraulich")},
		archive.Problem{Position: "2", Kind: "invalid_encoding"}))
	large, _ := h.importGenerated(t, 1<<20)
	if n := h.collectedFrom(t, admin, source); n != 2 {
		t.Fatalf("the source counts %d messages, want 2", n)
	}

	reads := func(id int64) []string {
		prefix := fmt.Sprintf("/api/messages/%d", id)
		return []string{prefix, prefix + "/content", prefix + "/text", prefix + "/html", prefix + "/attachments/2", prefix + "/original"}
	}
	for _, path := range reads(target) {
		if response, body := h.do(t, http.MethodGet, path, admin); response.StatusCode != http.StatusOK {
			t.Fatalf("before the deletion GET %s = %d %s, want 200", path, response.StatusCode, body)
		}
	}

	// The download has the original open once its headers arrive. The small
	// buffers hold the rest of the megabyte on the server.
	request, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/messages/%d/original", h.server.URL, large), nil)
	if err != nil {
		t.Fatal(err)
	}
	admin(request)
	download, err := smallBufferClient().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer download.Body.Close()
	if download.StatusCode != http.StatusOK {
		t.Fatalf("the download = %d, want 200", download.StatusCode)
	}

	keys := map[int64]string{target: "sheet-deletion-key-target", large: "sheet-deletion-key-large"}
	for id, key := range keys {
		response, body := h.send(t, http.MethodPost, deletePath(id), strings.NewReader(deleteBody(key)), admin)
		assertJSONResponse(t, response, body, http.StatusAccepted, deletedSnapshot(key, id))
	}

	notFound := `{"error":"not_found"}`
	for _, id := range []int64{target, large} {
		for _, path := range reads(id) {
			response, body := h.do(t, http.MethodGet, path, admin)
			assertJSONResponse(t, response, body, http.StatusNotFound, notFound)
		}
	}
	for _, path := range []string{"/api/messages", "/api/messages/ids"} {
		response, body := h.do(t, http.MethodGet, path, admin)
		if ids := listedIDs(t, response, body); !slices.Equal(ids, []int64{kept}) {
			t.Errorf("GET %s lists %v, want only %d", path, ids, kept)
		}
	}
	for _, path := range []string{"/api/processing-problems", "/api/processing-problems/ids"} {
		response, body := h.do(t, http.MethodGet, path, admin)
		if ids := listedIDs(t, response, body); len(ids) != 0 {
			t.Errorf("GET %s lists %v, want none", path, ids)
		}
	}
	response, body := h.send(t, http.MethodPost, "/api/exports", strings.NewReader(exportBody(target, kept)), admin)
	assertJSONResponse(t, response, body, http.StatusConflict, fmt.Sprintf(`{"error":"unknown_message","removed_ids":[%d]}`, target))

	if n := h.collectedFrom(t, admin, source); n != 1 {
		t.Errorf("after the deletion the source counts %d messages, want 1", n)
	}
	if after, err := double.Flags(); err != nil || !reflect.DeepEqual(after, mailbox) {
		t.Errorf("the mailbox went from %v to %v, %v", mailbox, after, err)
	}

	// The index acknowledges the removal, as the search module would, and
	// cleanup runs after the administrator has signed out.
	if response, body := h.do(t, http.MethodDelete, "/api/session", admin); response.StatusCode != http.StatusNoContent {
		t.Fatalf("sign out = %d %s", response.StatusCode, body)
	}
	if err := h.archive.FinishRemovals(t.Context(), []int64{target, large}); err != nil {
		t.Fatal(err)
	}
	if n, err := h.archive.Cleanup(t.Context(), 10); err != nil || n != 2 {
		t.Fatalf("cleanup = %d, %v; want 2", n, err)
	}
	for _, hash := range []string{hashOf(confidential()), hashOf(control)} {
		_, err := os.Stat(h.blobFile(hash))
		if deleted := hash == hashOf(confidential()); deleted != errors.Is(err, fs.ErrNotExist) {
			t.Errorf("blob %s after cleanup: %v", hash[:8], err)
		}
	}

	got, err := io.ReadAll(download.Body)
	if err != nil {
		t.Fatalf("finish the download: %v", err)
	}
	want, err := io.ReadAll(newGenerated(1 << 20))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("the download got %d bytes, want the %d of the original", len(got), len(want))
	}

	admin = h.signIn(t, "admin@example.test")
	for id, key := range keys {
		response, body := h.do(t, http.MethodGet, "/api/operations/"+key, admin)
		assertJSONResponse(t, response, body, http.StatusOK,
			fmt.Sprintf(`{"id":%q,"action":"delete","total":1,"done":1,"remaining":0,"original":0,"worker":0,"removed_ids":[%d]}`, key, id))
	}
	response, body = h.do(t, http.MethodGet, fmt.Sprintf("/api/messages/%d/original", kept), admin)
	if response.StatusCode != http.StatusOK || body != string(control) {
		t.Errorf("the control message's original = %d %q, want its bytes", response.StatusCode, body)
	}
}
