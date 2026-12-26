package web

import (
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// Contract: GET /api/messages lists messages by list date, then first archive
// time, then ID, all newest first. page starts at 1 and defaults to 1,
// anything else is 400 bad_page, and a page past the end has no items and the
// real total.
func TestListMessages(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")

	older := mail("older")
	newer := mail("newer")
	ids := map[string]int64{}
	for _, step := range []struct {
		content []byte
		name    string
	}{
		{older, "older.eml"},
		{newer, "newer.eml"},
		// Importing the older bytes again adds an entry and doesn't move them.
		{older, "older-again.eml"},
	} {
		response, body := h.send(t, http.MethodPost, "/api/imports", bytes.NewReader(step.content), both(session, withFileName(step.name)))
		if response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusOK {
			t.Fatalf("import %s = %d %s", step.name, response.StatusCode, body)
		}
		ids[string(step.content)] = messageID(t, body)
	}

	// The test clock gives every capture the same time, so the newer
	// message's higher ID puts it first.
	firstPage := `{"items":[` +
		notProcessedRow(ids[string(newer)], newer, testTime, 1, importEntry(testTime, "admin@example.test", `"newer.eml"`)) + "," +
		notProcessedRow(ids[string(older)], older, testTime, 2, importEntry(testTime, "admin@example.test", `"older-again.eml"`)) +
		`],"page":1,"page_size":50,"total":2}`

	for _, tt := range []struct {
		name   string
		query  string
		status int
		want   string
	}{
		{"no page", "", http.StatusOK, firstPage},
		{"page 1", "?page=1", http.StatusOK, firstPage},
		{"page past the end", "?page=2", http.StatusOK, `{"items":[],"page":2,"page_size":50,"total":2}`},
		{"largest page", "?page=9223372036854775807", http.StatusOK, `{"items":[],"page":9223372036854775807,"page_size":50,"total":2}`},
		{"page 0", "?page=0", http.StatusBadRequest, `{"error":"bad_page"}`},
		{"negative page", "?page=-1", http.StatusBadRequest, `{"error":"bad_page"}`},
		{"fraction", "?page=1.5", http.StatusBadRequest, `{"error":"bad_page"}`},
		{"word", "?page=two", http.StatusBadRequest, `{"error":"bad_page"}`},
		{"empty", "?page=", http.StatusBadRequest, `{"error":"bad_page"}`},
		{"two pages", "?page=1&page=2", http.StatusBadRequest, `{"error":"bad_page"}`},
		{"too large for a number", "?page=99999999999999999999", http.StatusBadRequest, `{"error":"bad_page"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			response, body := h.do(t, http.MethodGet, "/api/messages"+tt.query, session)
			assertJSONResponse(t, response, body, tt.status, tt.want)
		})
	}
}

// Contract: a row without a summary has no sender or subject, keeps its
// latest entry, and marks its list date as the archive time, whether it waits
// for processing or couldn't be read.
func TestListUnreadableRow(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")

	broken := mail("Kaputt")
	id := h.importMail(t, session, broken, "kaputt.eml")
	h.recordProcessed(t, id, unreadable())

	response, body := h.do(t, http.MethodGet, "/api/messages", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"items":[`+
		summaryLessRow("unreadable", id, broken, testTime, 1, importEntry(testTime, "admin@example.test", `"kaputt.eml"`))+
		`],"page":1,"page_size":50,"total":1}`)
}

// Contract: a delivery's entry names its source, whether that was removed,
// and the envelope sender or null, in the list and in the history. Neither
// holds the source's address.
func TestDeliveryEntries(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	postfix := h.addSMTPSource(t, session, `{"name":"Office Postfix","networks":["192.0.2.1"]}`)
	exchange := h.addSMTPSource(t, session, `{"name":"Exchange","networks":["192.0.2.1"]}`)
	delivered := func(minute int, source smtpSource, name string, removed bool, sender string) string {
		return fmt.Sprintf(`{"source_type":"smtp_delivery","observed_at":%q,"source":{"id":%d,"name":%q,"removed":%t},"envelope_sender":%s}`,
			formatTime(testNow.Add(time.Duration(minute)*time.Minute)), source.ID, name, removed, sender)
	}
	const hostile = "\x1b[2J\u202e<script>@example.test"

	content := mail("delivered twice")
	id := h.deliver(t, content, "", exchange)
	h.clock.Advance(time.Minute)
	h.deliver(t, content, hostile, postfix)
	h.removeSMTPSource(t, exchange.ID)
	latest := delivered(1, postfix, "Office Postfix", false, quote(hostile))

	response, list := h.do(t, http.MethodGet, "/api/messages", session)
	assertJSONResponse(t, response, list, http.StatusOK,
		`{"items":[`+notProcessedRow(id, content, testTime, 2, latest)+`],"page":1,"page_size":50,"total":1}`)
	response, history := h.do(t, http.MethodGet, "/api/messages/"+strconv.FormatInt(id, 10), session)
	assertJSONResponse(t, response, history, http.StatusOK, fmt.Sprintf(
		`{"id":%d,"content_hash":%q,"size":%d,"observations":[%s,%s]}`,
		id, testutil.SHA256Hex(content), len(content), latest, delivered(0, exchange, "Exchange", true, "null")))
	for _, source := range []smtpSource{postfix, exchange} {
		if strings.Contains(list+history, source.Address) {
			t.Errorf("an answer about messages holds the address of source %d", source.ID)
		}
	}
}
