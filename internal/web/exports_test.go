package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/exporttest"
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

		{"an unknown ID", exportBody(known, known+1), http.StatusConflict, `{"error":"unknown_message"}`},
		{"2^63-1", `{"message_ids":[9223372036854775807]}`, http.StatusConflict, `{"error":"unknown_message"}`},
		// The longest IDs fit the body limit: 10,000 of 19 digits each.
		{"10,000 IDs of 19 digits", `{"message_ids":[` + idList(9_223_372_036_854_765_808, 10_000) + `]}`, http.StatusConflict, `{"error":"unknown_message"}`},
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
