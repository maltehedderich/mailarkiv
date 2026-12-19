package web

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/testkit/exporttest"
)

// exportView is the export record the API answers with.
type exportView struct {
	ID          string `json:"id"`
	FileName    string `json:"file_name"`
	FileAddress string `json:"file_address"`
	StartedAt   string `json:"started_at"`
	State       string `json:"state"`
}

func exportBody(ids ...int64) string {
	encoded, err := json.Marshal(map[string][]int64{"message_ids": ids})
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

// startExport starts an export over HTTP and returns its record.
func (h *harness) startExport(t *testing.T, session func(*http.Request), ids ...int64) exportView {
	t.Helper()
	response, body := h.send(t, http.MethodPost, "/api/exports", strings.NewReader(exportBody(ids...)), session)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("start an export of %v = %d %s", ids, response.StatusCode, body)
	}
	var answer struct {
		Export exportView `json:"export"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatalf("body isn't JSON: %q: %v", body, err)
	}
	return answer.Export
}

// fetchExport fetches a started export's file. The answer has no length, so
// it goes to disk first and is read back at its size: growing a buffer to
// hold a 150,000,000-byte message would allocate several times that.
func (h *harness) fetchExport(t *testing.T, session func(*http.Request), started exportView) []byte {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, h.server.URL+started.FileAddress, nil)
	if err != nil {
		t.Fatal(err)
	}
	session(request)
	response, err := testClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("GET %s = %d %s, want 200", started.FileAddress, response.StatusCode, body)
	}
	saved, err := os.CreateTemp(t.TempDir(), "export-*.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(saved.Name())
	defer saved.Close()
	if _, err := io.Copy(saved, response.Body); err != nil {
		t.Fatalf("read the export file: %v", err)
	}
	file, err := os.ReadFile(saved.Name())
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// zipEntry returns one entry of an export file, as stored.
func zipEntry(t *testing.T, file []byte, name string) []byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	opened, err := reader.Open(name)
	if err != nil {
		t.Fatalf("open %s: %v", name, err)
	}
	defer opened.Close()
	data, err := io.ReadAll(opened)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return data
}

// messageIDs returns the ID of each listed message by its content hash. The
// archive must fit on the list's first page.
func (h *harness) messageIDs(t *testing.T, session func(*http.Request)) map[string]int64 {
	t.Helper()
	response, body := h.do(t, http.MethodGet, "/api/messages", session)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/messages = %d %s", response.StatusCode, body)
	}
	var page listedPage
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != len(page.Items) {
		t.Fatalf("the archive holds %d messages, more than one page", page.Total)
	}
	ids := map[string]int64{}
	for _, item := range page.Items {
		ids[item.ContentHash] = item.ID
	}
	return ids
}

// assertRefusal checks an error answer that carries nothing for the browser
// to save.
func assertRefusal(t *testing.T, response *http.Response, body string, status int, code string) {
	t.Helper()
	assertJSONResponse(t, response, body, status, `{"error":"`+code+`"}`)
	if got := response.Header.Get("Content-Disposition"); got != "" {
		t.Errorf("Content-Disposition = %q on a refusal", got)
	}
}

// idList returns count consecutive IDs from first, as JSON numbers.
func idList(first int64, count int) string {
	parts := make([]string, count)
	for i := range parts {
		parts[i] = fmt.Sprint(first + int64(i))
	}
	return strings.Join(parts, ",")
}

// The checks run in a fixed order, so each body breaks one rule and passes
// the ones before it. None reads the catalog except the last, and none logs.
func TestExportRequestRefused(t *testing.T) {
	t.Parallel()
	h := newHarness(t, Routes())
	h.createAccount(t, "admin@example.test")
	admin := h.signIn(t, "admin@example.test")
	known := h.importMail(t, admin, mail("known"), "known.eml")
	logBefore := h.log.String()

	invalidFields := `{"error":"invalid_fields","fields":[]}`
	cases := []struct {
		name   string
		body   string
		status int
		want   string
	}{
		{"not JSON", `message_ids=17`, http.StatusBadRequest, invalidFields},
		{"a list", `[17]`, http.StatusBadRequest, invalidFields},
		{"a string", `"message_ids"`, http.StatusBadRequest, invalidFields},
		{"another field", `{"message_ids":[17],"note":"x"}`, http.StatusBadRequest, invalidFields},
		{"a second value", `{"message_ids":[17]} {}`, http.StatusBadRequest, invalidFields},
		// JSON has no plus sign and no leading zero, so these bodies aren't
		// JSON objects at all.
		{"an entry with a plus sign", `{"message_ids":[+17]}`, http.StatusBadRequest, invalidFields},
		{"an entry with a leading zero", `{"message_ids":[017]}`, http.StatusBadRequest, invalidFields},
		{"over 256 KiB", `{"message_ids":[17]` + strings.Repeat(" ", 256<<10) + `}`, http.StatusBadRequest, invalidFields},

		{"no message_ids", `{}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"message_ids null", `{"message_ids":null}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"message_ids a number", `{"message_ids":17}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"message_ids a string", `{"message_ids":"[17]"}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"message_ids an object", `{"message_ids":{"0":17}}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},

		{"an empty list", `{"message_ids":[]}`, http.StatusBadRequest, `{"error":"no_messages"}`},

		{"10,001 entries", `{"message_ids":[` + idList(1, 10_001) + `]}`, http.StatusBadRequest, `{"error":"too_many_messages"}`},
		{"10,001 entries, one a string", `{"message_ids":["1",` + idList(2, 10_000) + `]}`, http.StatusBadRequest, `{"error":"too_many_messages"}`},

		{"a string entry", `{"message_ids":["17"]}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"a negative entry", `{"message_ids":[-17]}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"a minus zero entry", `{"message_ids":[-0]}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"a zero entry", `{"message_ids":[0]}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"a fraction", `{"message_ids":[17.5]}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"a whole number with a fraction", `{"message_ids":[17.0]}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"an exponent", `{"message_ids":[1e3]}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"a capital exponent", `{"message_ids":[1E3]}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"past 2^63-1", `{"message_ids":[9223372036854775808]}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"true", `{"message_ids":[true]}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"null", `{"message_ids":[null]}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"a list entry", `{"message_ids":[[17]]}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},
		{"a bad entry after a repeat", `{"message_ids":[17,17,-1]}`, http.StatusBadRequest, `{"error":"bad_message_id"}`},

		{"a repeat", `{"message_ids":[17,18,17]}`, http.StatusBadRequest, `{"error":"repeated_message_id"}`},

		{"an unknown ID", exportBody(known+1, known), http.StatusConflict, fmt.Sprintf(`{"error":"unknown_message","removed_ids":[%d]}`, known+1)},
		{"2^63-1", `{"message_ids":[9223372036854775807]}`, http.StatusConflict, `{"error":"unknown_message","removed_ids":[9223372036854775807]}`},
		// The longest IDs fit the body limit: 10,000 of 19 digits each.
		{"10,000 IDs of 19 digits", `{"message_ids":[` + idList(9_223_372_036_854_765_808, 10_000) + `]}`, http.StatusConflict,
			`{"error":"unknown_message","removed_ids":[` + idList(9_223_372_036_854_765_808, 10_000) + `]}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			response, body := h.send(t, http.MethodPost, "/api/exports", strings.NewReader(c.body), admin)
			assertJSONResponse(t, response, body, c.status, c.want)
		})
	}

	if got := h.log.String(); got != logBefore {
		t.Errorf("the refusals logged %q", strings.TrimPrefix(got, logBefore))
	}
}

func TestStartExport(t *testing.T) {
	t.Parallel()
	h := newHarness(t, Routes())
	h.createAccount(t, "admin@example.test")
	admin := h.signIn(t, "admin@example.test")
	ids := []int64{h.importMail(t, admin, mail("one"), "one.eml"), h.importMail(t, admin, mail("two"), "two.eml")}

	response, body := h.send(t, http.MethodPost, "/api/exports", strings.NewReader(exportBody(ids...)), admin)
	var answer struct {
		Export exportView `json:"export"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatalf("body isn't JSON: %q: %v", body, err)
	}
	id := answer.Export.ID
	want := `{"export":{
		"id":"` + id + `",
		"file_name":"mailarkiv-export-20261106T155052Z.zip",
		"file_address":"/api/exports/` + id + `/file",
		"started_at":"2026-11-06T15:50:52.123Z",
		"state":"waiting",
		"selected":2,
		"done":0,
		"exported":0,
		"left_out":[],
		"bytes_sent":0,
		"reason":null
	}}`
	assertJSONResponse(t, response, body, http.StatusCreated, want)
	if len(id) != 22 {
		t.Errorf("id = %q, want 22 characters", id)
	}

	response, body = h.do(t, http.MethodGet, "/api/exports/"+id, admin)
	assertJSONResponse(t, response, body, http.StatusOK, want)

	h.createAccount(t, "other@example.test")
	other := h.signIn(t, "other@example.test")
	response, body = h.do(t, http.MethodGet, "/api/exports/"+id, other)
	assertJSONResponse(t, response, body, http.StatusOK, want)

	for _, unknown := range []string{"AAAAAAAAAAAAAAAAAAAAAA", "short", id + "A", "%2e%2e"} {
		response, body := h.do(t, http.MethodGet, "/api/exports/"+unknown, admin)
		assertJSONResponse(t, response, body, http.StatusNotFound, `{"error":"not_found"}`)
	}
}

func TestFileClaim(t *testing.T) {
	t.Parallel()
	h := newHarness(t, Routes())
	h.createAccount(t, "admin@example.test")
	h.createAccount(t, "other@example.test")
	admin := h.signIn(t, "admin@example.test")
	other := h.signIn(t, "other@example.test")
	ids := []int64{h.importMail(t, admin, mail("one"), "one.eml")}
	started := h.startExport(t, admin, ids...)

	for _, site := range []string{"cross-site", "same-site", "none"} {
		response, body := h.do(t, http.MethodGet, started.FileAddress, both(admin, withHeader("Sec-Fetch-Site", site)))
		assertRefusal(t, response, body, http.StatusForbidden, "cross_origin")
	}
	response, body := h.do(t, http.MethodGet, started.FileAddress, other)
	assertRefusal(t, response, body, http.StatusNotFound, "not_found")
	response, body = h.do(t, http.MethodGet, "/api/exports/AAAAAAAAAAAAAAAAAAAAAA/file", admin)
	assertRefusal(t, response, body, http.StatusNotFound, "not_found")

	response, body = h.do(t, http.MethodGet, started.FileAddress, both(admin, withHeader("Sec-Fetch-Site", "same-origin")))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("the starting session's request = %d %s, want 200", response.StatusCode, body)
	}
	exporttest.Check(t, []byte(body))

	response, body = h.do(t, http.MethodGet, started.FileAddress, admin)
	assertRefusal(t, response, body, http.StatusNotFound, "not_found")

	late := h.startExport(t, admin, ids...)
	h.clock.Advance(60 * time.Second)
	response, body = h.do(t, http.MethodGet, late.FileAddress, admin)
	assertRefusal(t, response, body, http.StatusNotFound, "not_found")
}

func TestFileHeaders(t *testing.T) {
	t.Parallel()
	h := newHarness(t, Routes())
	h.createAccount(t, "admin@example.test")
	admin := h.signIn(t, "admin@example.test")
	ids := []int64{h.importMail(t, admin, mail("one"), "one.eml"), h.importMail(t, admin, mail("two"), "two.eml")}
	started := h.startExport(t, admin, ids...)

	response, body := h.do(t, http.MethodGet, started.FileAddress, both(admin, withHeader("Range", "bytes=0-9")))

	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d %s, want 200", response.StatusCode, body)
	}
	assertOne(t, response, "Content-Type", "application/zip")
	assertOne(t, response, "Content-Disposition", `attachment; filename="mailarkiv-export-20261106T155052Z.zip"`)
	assertOne(t, response, "Cache-Control", "no-store")
	assertOne(t, response, "Content-Security-Policy", "frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	for _, header := range []string{"Content-Length", "Accept-Ranges", "Content-Range"} {
		if got := response.Header.Values(header); len(got) != 0 {
			t.Errorf("%s = %q, want none", header, got)
		}
	}
	if response.ContentLength != -1 || len(response.TransferEncoding) != 1 || response.TransferEncoding[0] != "chunked" {
		t.Errorf("length %d with transfer encoding %q, want an unknown length, chunked", response.ContentLength, response.TransferEncoding)
	}
	result := exporttest.Check(t, []byte(body))
	if len(result.Messages) != 2 || !bytes.Equal(result.Messages[0], mail("two")) || !bytes.Equal(result.Messages[1], mail("one")) {
		t.Errorf("the file holds %q, want the two messages, newest first", result.Messages)
	}
}

// An export holds its messages from its start until it ends, so neither
// deletion path can take them while it waits for the browser or sends.
func TestExportBeforeDeletion(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, deletionRoutes(), harnessOptions{smallBuffers: true})
	h.createAccount(t, "admin@example.test")
	admin := h.signIn(t, "admin@example.test")
	// Larger than both socket buffers, so the run waits on its write.
	large, _ := h.importGenerated(t, 1<<20)
	problem := h.importMail(t, admin, mail("Problem"), "problem.eml")
	h.recordProcessed(t, problem, unreadable())
	started := h.startExport(t, admin, large, problem)

	refuse := func(state string) {
		t.Helper()
		if got := h.record(t, admin, started.ID).State; got != state {
			t.Fatalf("export state = %s, want %s", got, state)
		}
		response, body := h.send(t, http.MethodPost, deletePath(large), strings.NewReader(deleteBody("sheet-deletion-key-"+state)), admin)
		assertJSONResponse(t, response, body, http.StatusConflict, `{"error":"selection_busy"}`)
		request := fmt.Sprintf(`{"request_id":"problem-deletion-key-%s","message_ids":[%d]}`, state, problem)
		response, body = h.send(t, http.MethodPost, "/api/processing-problems/delete", strings.NewReader(request), admin)
		assertJSONResponse(t, response, body, http.StatusConflict, `{"error":"selection_busy"}`)
		if n := h.rowCount(t, "SELECT COUNT(*) FROM problem_operation"); n != 0 {
			t.Errorf("%d operations while the export is %s, want none", n, state)
		}
	}
	refuse("waiting")
	response := h.openExport(t, smallBufferClient(), admin, started)
	refuse("sending")

	file, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got := exporttest.Check(t, file).Manifest.Counts; got.Exported != 2 {
		t.Errorf("the file's counts are %+v, want both messages exported", got)
	}
	assertOutcome(t, h.waitForEnd(t, admin, started.ID), "sent", "")

	response, body := h.send(t, http.MethodPost, deletePath(large), strings.NewReader(deleteBody("sheet-deletion-key-ended")), admin)
	assertJSONResponse(t, response, body, http.StatusAccepted, deletedSnapshot("sheet-deletion-key-ended", large))
	request := fmt.Sprintf(`{"request_id":"problem-deletion-key-ended","message_ids":[%d]}`, problem)
	response, body = h.send(t, http.MethodPost, "/api/processing-problems/delete", strings.NewReader(request), admin)
	if response.StatusCode != http.StatusAccepted {
		t.Errorf("problem deletion after the export = %d %s, want 202", response.StatusCode, body)
	}
}

// An export of a selection that a deletion overtook names every missing ID
// and starts nothing. The rest can be exported once chosen again.
func TestDeletionBeforeExport(t *testing.T) {
	t.Parallel()
	h := newHarness(t, deletionRoutes())
	h.createAccount(t, "admin@example.test")
	admin := h.signIn(t, "admin@example.test")
	first := h.importMail(t, admin, mail("First"), "first.eml")
	deleted := h.importMail(t, admin, mail("Deleted"), "deleted.eml")
	last := h.importMail(t, admin, mail("Last"), "last.eml")
	response, body := h.send(t, http.MethodPost, deletePath(deleted), strings.NewReader(deleteBody("sheet-deletion-key-0001")), admin)
	assertJSONResponse(t, response, body, http.StatusAccepted, deletedSnapshot("sheet-deletion-key-0001", deleted))

	request := `{"message_ids":[9223372036854775807,` + fmt.Sprint(first, ",", deleted, ",", last) + `]}`
	response, body = h.send(t, http.MethodPost, "/api/exports", strings.NewReader(request), admin)
	assertJSONResponse(t, response, body, http.StatusConflict,
		fmt.Sprintf(`{"error":"unknown_message","removed_ids":[9223372036854775807,%d]}`, deleted))
	if lines := h.logLines(t, "export started"); len(lines) != 0 {
		t.Errorf("%d exports started, want none", len(lines))
	}

	started := h.startExport(t, admin, first, last)
	if got := exporttest.Check(t, h.fetchExport(t, admin, started)).Manifest.Counts; got.Exported != 2 {
		t.Errorf("the remaining messages' file counts %+v, want 2 exported", got)
	}
}
