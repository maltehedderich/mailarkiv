package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/export"
	"github.com/maltehedderich/mailarkiv/internal/search"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// customer is the sender every message of the 312-result search shares.
const customer = "kunde@example.test"

// datedMail is a message from sender whose Date header is minute minutes
// into October 2026, so the list's order is the minutes', newest first.
func datedMail(sender string, minute int) []byte {
	date := time.Date(2026, 10, 1, 0, minute, 0, 0, time.UTC).Format(time.RFC1123Z)
	return fmt.Appendf(nil, "From: %s\r\nTo: admin@example.test\r\nSubject: Auftrag %d\r\nDate: %s\r\n"+
		"Message-ID: <auftrag%d@example.test>\r\n\r\nAuftrag %d.\r\n", sender, minute, date, minute, minute)
}

// sized is one message's entry in a Select all answer.
type sized struct {
	id   int64
	size int
}

// sizesJSON is the messages list of a Select all answer.
func sizesJSON(messages []sized) string {
	entries := make([]string, len(messages))
	for i, message := range messages {
		entries[i] = fmt.Sprintf(`{"id":%d,"size":%d}`, message.id, message.size)
	}
	return "[" + strings.Join(entries, ",") + "]"
}

// archiveMail imports content straight into the archive, which is quicker
// than the import route for hundreds of messages.
func (h *harness) archiveMail(t *testing.T, content []byte) int64 {
	t.Helper()
	result, err := h.archive.Import(context.Background(), bytes.NewReader(content), archive.ImportMeta{AccountEmail: "admin@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := result.(archive.Stored)
	if !ok {
		t.Fatalf("import = %#v, want Stored", result)
	}
	return stored.Message.ID
}

// idsBody is a search body without its page, the way Select all sends one.
func idsBody(t *testing.T, fields map[string]any) string {
	t.Helper()
	body := map[string]any{
		"words": "", "from": "", "to": "", "subject": "", "attachment": "",
		"list_date_from": nil, "list_date_before": nil, "has_attachments": false,
	}
	for field, value := range fields {
		body[field] = value
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// waitUntilSearchable waits until a search for sender finds total messages
// with none left out.
func (h *harness) waitUntilSearchable(t *testing.T, session func(*http.Request), sender string, total int) {
	t.Helper()
	body := filtered(t, map[string]any{"from": sender})
	waitWithin(t, fmt.Sprintf("%d messages from %s in the index", total, sender), time.Minute, func() bool {
		response, text := h.send(t, http.MethodPost, "/api/search", strings.NewReader(body), session)
		var answer searchAnswer
		return response.StatusCode == http.StatusOK && json.Unmarshal([]byte(text), &answer) == nil &&
			answer.Total == total && answer.NotIncluded == 0
	})
}

// The limit Select all keeps is the export's.
func TestSelectLimitIsTheExportLimit(t *testing.T) {
	t.Parallel()
	if got := newServer(Deps{}).selectLimit; got != export.MaxMessages {
		t.Fatalf("selectLimit = %d, want export.MaxMessages, %d", got, export.MaxMessages)
	}
}

// Select all takes every message of the full list or of a search, from one
// answer, in list order, with each message's size.
func TestSelectAll(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{search: testutil.SearchBinary(t)})
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")

	// 312 messages from the customer, and every 50th minute one from
	// someone else, each a minute newer than the last.
	var all, fromCustomer []sized
	for minute := 0; len(fromCustomer) < 312; minute++ {
		sender := customer
		if minute%50 == 0 {
			sender = "andere@example.test"
		}
		content := datedMail(sender, minute)
		message := sized{h.archiveMail(t, content), len(content)}
		all = append(all, message)
		if sender == customer {
			fromCustomer = append(fromCustomer, message)
		}
	}
	slices.Reverse(all)
	slices.Reverse(fromCustomer)
	h.waitUntilSearchable(t, session, customer, 312)

	response, body := h.do(t, http.MethodGet, "/api/messages/ids", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"messages":`+sizesJSON(all)+`}`)

	byCustomer := idsBody(t, map[string]any{"from": customer})
	response, body = h.send(t, http.MethodPost, "/api/search/ids", strings.NewReader(byCustomer), session)
	assertJSONResponse(t, response, body, http.StatusOK,
		`{"messages":`+sizesJSON(fromCustomer)+`,"not_included":0,"full_list":false}`)

	// Words with no terms and no filter are the full list.
	response, body = h.send(t, http.MethodPost, "/api/search/ids", strings.NewReader(idsBody(t, map[string]any{"words": "--"})), session)
	assertJSONResponse(t, response, body, http.StatusOK,
		`{"messages":`+sizesJSON(all)+`,"not_included":0,"full_list":true}`)

	// A message processing hasn't reached can't be found, and is counted.
	h.stopProcessing()
	h.archiveMail(t, datedMail(customer, 400))
	response, body = h.send(t, http.MethodPost, "/api/search/ids", strings.NewReader(byCustomer), session)
	assertJSONResponse(t, response, body, http.StatusOK,
		`{"messages":`+sizesJSON(fromCustomer)+`,"not_included":1,"full_list":false}`)

	// Neither route logs the words or a message, nor any line of its own.
	log := h.log.String()
	for _, value := range []string{customer, "kunde", "/api/messages/ids", "/api/search/ids"} {
		if strings.Contains(log, value) {
			t.Errorf("the log holds %q", value)
		}
	}
}

// Past the limit, Select all answers only the total, so the page can say
// to narrow the search.
func TestSelectAllPastTheLimit(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{search: testutil.SearchBinary(t), selectLimit: 3})
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	var fromCustomer []sized
	for minute := range 3 {
		content := datedMail(customer, minute)
		fromCustomer = append(fromCustomer, sized{h.archiveMail(t, content), len(content)})
	}
	slices.Reverse(fromCustomer)
	h.archiveMail(t, datedMail("andere@example.test", 10))
	h.waitUntilSearchable(t, session, customer, 3)
	byCustomer := idsBody(t, map[string]any{"from": customer})

	// At the limit, a search answers in full. The list is past it.
	response, body := h.send(t, http.MethodPost, "/api/search/ids", strings.NewReader(byCustomer), session)
	assertJSONResponse(t, response, body, http.StatusOK,
		`{"messages":`+sizesJSON(fromCustomer)+`,"not_included":0,"full_list":false}`)
	response, body = h.do(t, http.MethodGet, "/api/messages/ids", session)
	assertJSONResponse(t, response, body, http.StatusConflict, `{"error":"too_many_messages","total":4}`)
	response, body = h.send(t, http.MethodPost, "/api/search/ids", strings.NewReader(idsBody(t, map[string]any{"words": "--"})), session)
	assertJSONResponse(t, response, body, http.StatusConflict, `{"error":"too_many_messages","total":4}`)

	h.archiveMail(t, datedMail(customer, 20))
	h.waitUntilSearchable(t, session, customer, 4)
	response, body = h.send(t, http.MethodPost, "/api/search/ids", strings.NewReader(byCustomer), session)
	assertJSONResponse(t, response, body, http.StatusConflict, `{"error":"too_many_results","total":4}`)
}

// The body is POST /api/search's without its page, with the same rules and
// the same answers while search can't run. The full list needs no search.
func TestSelectAllWithoutSearch(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")

	content := mail("listed while search is down")
	id := h.importMail(t, session, content, "listed.eml")
	response, body := h.do(t, http.MethodGet, "/api/messages/ids", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"messages":`+sizesJSON([]sized{{id, len(content)}})+`}`)

	const unavailable = `{"error":"search_unavailable","cause":"search_process_did_not_start","next_start_at":null}`
	valid := idsBody(t, map[string]any{"words": "quartals"})
	padded := func(size int) string { return valid + strings.Repeat(" ", size-len(valid)) }
	tests := []struct {
		name   string
		body   string
		status int
		want   string
	}{
		{"valid", valid, http.StatusServiceUnavailable, unavailable},
		{"with a page", idsBody(t, map[string]any{"words": "quartals", "page": 1}), http.StatusBadRequest,
			`{"error":"invalid_fields","fields":[]}`},
		{"not JSON", "{", http.StatusBadRequest, `{"error":"invalid_fields","fields":[]}`},
		{"64 KiB", padded(64 << 10), http.StatusServiceUnavailable, unavailable},
		{"over 64 KiB", padded(64<<10 + 1), http.StatusBadRequest, `{"error":"invalid_fields","fields":[]}`},
		{"1,001 characters", idsBody(t, map[string]any{"words": strings.Repeat("ä", 1001)}), http.StatusBadRequest,
			`{"error":"invalid_fields","fields":["words"]}`},
		{"broken fields, in body order",
			`{"words":"","from":7,"to":"","subject":"","attachment":"","list_date_from":"morgen","list_date_before":null,"has_attachments":"ja"}`,
			http.StatusBadRequest, `{"error":"invalid_fields","fields":["from","list_date_from","has_attachments"]}`},
		{"a field missing", `{"words":"quartals"}`, http.StatusBadRequest,
			`{"error":"invalid_fields","fields":["from","to","subject","attachment","list_date_from","list_date_before","has_attachments"]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response, body := h.send(t, http.MethodPost, "/api/search/ids", strings.NewReader(tt.body), session)
			assertJSONResponse(t, response, body, tt.status, tt.want)
		})
	}
}

// A search the search process stops at its deadline answers as a search
// does.
func TestSelectAllThatTakesTooLong(t *testing.T) {
	h := newHarnessWith(t, routes(), harnessOptions{search: fakeSearchTimeoutProgram(t)})
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	h.importMail(t, session, plainFixture(t, "plain-text.eml"), "plan.eml")
	waitFor(t, "the message in the index", func() bool {
		state := h.search.State()
		return state.Indexing == search.IndexingUpToDate && state.Search == search.SearchAvailable
	})

	response, body := h.send(t, http.MethodPost, "/api/search/ids", strings.NewReader(idsBody(t, map[string]any{"words": "wochenplan"})), session)
	assertJSONResponse(t, response, body, http.StatusUnprocessableEntity, `{"error":"search_took_too_long"}`)
}

// GET /api/processing-problems/ids answers with the ID and size of every
// message on Processing problems, in list order, needs no search process, and
// logs nothing.
func TestSelectAllProcessingProblems(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")

	response, body := h.do(t, http.MethodGet, "/api/processing-problems/ids", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"messages":[]}`)

	read := mail("Gelesen")
	broken := mail("Kaputt")
	partly := mail("Teilweise")
	waiting := mail("Wartet")
	readID := h.importMail(t, session, read, "gelesen.eml")
	brokenID := h.importMail(t, session, broken, "kaputt.eml")
	partlyID := h.importMail(t, session, partly, "teilweise.eml")
	h.importMail(t, session, waiting, "wartet.eml")

	h.recordProcessed(t, readID, archive.ProcessingResult{
		State: archive.Processed, ListDate: testNow.Add(time.Hour),
		Summary: &archive.Summary{SenderAddress: text("sender@example.test"), Subject: text("Gelesen")},
	})
	h.recordProcessed(t, brokenID, unreadable())
	h.recordProcessed(t, partlyID, archive.ProcessingResult{
		State:    archive.ProcessedWithProblems,
		ListDate: time.Date(2026, 11, 2, 8, 14, 55, 0, time.UTC),
		Summary:  &archive.Summary{Subject: text("Teilweise")},
		Problems: []archive.Problem{{Position: "2", Kind: "invalid_encoding"}},
	})

	logBefore := h.log.String()
	// The unreadable message keeps its first archive time, newer than partly's Date.
	want := []sized{{brokenID, len(broken)}, {partlyID, len(partly)}}
	response, body = h.do(t, http.MethodGet, "/api/processing-problems/ids", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"messages":`+sizesJSON(want)+`}`)
	if got := h.log.String(); got != logBefore {
		t.Errorf("GET /api/processing-problems/ids logged %q", strings.TrimPrefix(got, logBefore))
	}
}

// Past the limit, GET /api/processing-problems/ids answers only the problem
// list's total, independent of how many messages the full list holds.
func TestSelectAllProcessingProblemsPastTheLimit(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{selectLimit: 3})
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")

	for i := range 2 {
		id := h.archiveMail(t, datedMail("clean@example.test", 100+i))
		h.recordProcessed(t, id, archive.ProcessingResult{
			State: archive.Processed, ListDate: testNow, Summary: &archive.Summary{},
		})
	}
	var problems []sized
	for i := range 3 {
		content := datedMail("problem@example.test", i)
		id := h.archiveMail(t, content)
		h.recordProcessed(t, id, archive.ProcessingResult{
			State:    archive.ProcessedWithProblems,
			ListDate: time.Date(2026, 10, 1, 0, i, 0, 0, time.UTC),
			Summary:  &archive.Summary{},
			Problems: []archive.Problem{{Position: "1", Kind: "unknown_charset"}},
		})
		problems = append(problems, sized{id, len(content)})
	}
	slices.Reverse(problems)

	// 5 messages total passes the full list's limit, while 3 problems fits.
	response, body := h.do(t, http.MethodGet, "/api/messages/ids", session)
	assertJSONResponse(t, response, body, http.StatusConflict, `{"error":"too_many_messages","total":5}`)
	response, body = h.do(t, http.MethodGet, "/api/processing-problems/ids", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"messages":`+sizesJSON(problems)+`}`)

	fourth := h.archiveMail(t, datedMail("problem@example.test", 10))
	h.recordProcessed(t, fourth, unreadable())
	response, body = h.do(t, http.MethodGet, "/api/processing-problems/ids", session)
	assertJSONResponse(t, response, body, http.StatusConflict, `{"error":"too_many_messages","total":4}`)
}
