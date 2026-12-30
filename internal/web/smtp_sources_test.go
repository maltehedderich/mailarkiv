package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/smtpserver"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// smtpSourceBody is a request body that keeps every input rule.
const smtpSourceBody = `{"name":"Office Postfix","networks":["192.0.2.10","2001:db8::7/64"]}`

type smtpSource struct {
	ID      int64  `json:"id"`
	Address string `json:"address"`
}

func (h *harness) addSMTPSource(t *testing.T, session func(*http.Request), body string) smtpSource {
	t.Helper()
	response, answer := h.send(t, http.MethodPost, "/api/sources/smtp", strings.NewReader(body), session)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sources/smtp = %d %s, want 201", response.StatusCode, answer)
	}
	var source smtpSource
	if err := json.Unmarshal([]byte(answer), &source); err != nil || source.ID == 0 || source.Address == "" {
		t.Fatalf("no source in %q: %v", answer, err)
	}
	return source
}

func (h *harness) removeSMTPSource(t *testing.T, id int64) {
	t.Helper()
	if err := h.intake.Remove(context.Background(), id); err != nil {
		t.Fatal(err)
	}
}

// deliver delivers content from 192.0.2.1, which every source has to allow,
// and returns its message ID.
func (h *harness) deliver(t *testing.T, content []byte, sender string, sources ...smtpSource) int64 {
	t.Helper()
	recipients := make([]string, len(sources))
	for i, source := range sources {
		recipients[i] = source.Address
	}
	outcome := h.intake.Store(smtpserver.Delivery{
		From: netip.MustParseAddr("192.0.2.1"), Sender: sender, Recipients: recipients, Body: bytes.NewReader(content),
	})
	if outcome != smtpserver.Stored {
		t.Fatalf("the delivery ended as %v, want stored", outcome)
	}
	var id int64
	if err := h.db.Reader.QueryRow("SELECT id FROM message WHERE content_hash = ?", testutil.SHA256Hex(content)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// smtpEntryJSON is the list entry of an SMTP source that isn't quiet, as the
// contract writes it. networks and lastDeliveryAt are JSON.
func smtpEntryJSON(id int64, name, networks string, journalReports bool, archived int, lastDeliveryAt string) string {
	return fmt.Sprintf(`{"type":"smtp","id":%d,"name":%s,"networks":%s,"journal_reports":%t,"created_at":%q,"archived":%d,"last_delivery_at":%s,"quiet":false}`,
		id, quote(name), networks, journalReports, testTime, archived, lastDeliveryAt)
}

// withAddress is an SMTP source's own answer when nothing was refused: its
// list entry and its address.
func withAddress(entry, address string) string {
	return withRefusals(entry, address, "[]")
}

// withRefusals is an SMTP source's own answer. refused is JSON.
func withRefusals(entry, address, refused string) string {
	return strings.TrimSuffix(entry, "}") + fmt.Sprintf(`,"address":%q,"refused":%s}`, address, refused)
}

// Contract: POST /api/sources/smtp saves a source and answers it with its
// address, and GET /api/sources/smtp/{id} reads it.
func TestAddSMTPSource(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")

	for _, tt := range []struct {
		name, setting string
		want          bool
	}{
		{"without the journal report setting", "", false},
		{"without journal reports", `,"journal_reports":false`, false},
		{"with journal reports", `,"journal_reports":true`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			response, answer := h.send(t, http.MethodPost, "/api/sources/smtp",
				strings.NewReader(`{"name":" Büro \u200b","networks":["192.0.2.10","2001:db8::7/64"]`+tt.setting+`}`), session)

			var created smtpSource
			if err := json.Unmarshal([]byte(answer), &created); err != nil {
				t.Fatalf("%q isn't JSON: %v", answer, err)
			}
			if !regexp.MustCompile(`^[a-z2-7]{26}$`).MatchString(created.Address) {
				t.Errorf("the address is %q, want 26 lowercase letters and digits", created.Address)
			}
			want := withAddress(smtpEntryJSON(created.ID, "Büro", `["192.0.2.10/32","2001:db8::/64"]`, tt.want, 0, "null"), created.Address)
			assertJSONResponse(t, response, answer, http.StatusCreated, want)

			response, answer = h.do(t, http.MethodGet, "/api/sources/smtp/"+strconv.FormatInt(created.ID, 10), session)
			assertJSONResponse(t, response, answer, http.StatusOK, want)
		})
	}
}

// Contract: a broken rule answers 400 invalid_fields, naming each field that
// broke one, and saves nothing.
func TestAddSMTPSourceInputRules(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	const networks = `"networks":["192.0.2.1"]`

	for _, tt := range []struct {
		name, body string
		fields     string
	}{
		{"no name", `{` + networks + `}`, `["name"]`},
		{"an empty name", `{"name":" ",` + networks + `}`, `["name"]`},
		{"a long name", `{"name":"` + strings.Repeat("ä", 101) + `",` + networks + `}`, `["name"]`},
		{"a name that is a number", `{"name":7,` + networks + `}`, `["name"]`},
		{"a name that isn't UTF-8", "{\"name\":\"Post\xfffix\"," + networks + `}`, `["name"]`},
		{"no networks", `{"name":"Postfix"}`, `["networks"]`},
		{"an empty list of networks", `{"name":"Postfix","networks":[]}`, `["networks"]`},
		{"null networks", `{"name":"Postfix","networks":null}`, `["networks"]`},
		{"one network as text", `{"name":"Postfix","networks":"192.0.2.1"}`, `["networks"]`},
		{"every address", `{"name":"Postfix","networks":["0.0.0.0/0"]}`, `["networks"]`},
		{"a repeated network", `{"name":"Postfix","networks":["192.0.2.0/24","192.0.2.9/24"]}`, `["networks"]`},
		{"name and networks", `{}`, `["name","networks"]`},
		{"journal reports as text", `{"name":"","journal_reports":"true"}`, `["journal_reports"]`},
		{"null journal reports", `{"name":"Postfix",` + networks + `,"journal_reports":null}`, `["journal_reports"]`},
		{"an unknown field", `{"name":"Postfix",` + networks + `,"address":"abc"}`, `[]`},
		{"no JSON", `name=Postfix`, `[]`},
		{"two values", `{"name":"Postfix",` + networks + `} {}`, `[]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			response, body := h.send(t, http.MethodPost, "/api/sources/smtp", strings.NewReader(tt.body), session)
			assertJSONResponse(t, response, body, http.StatusBadRequest, `{"error":"invalid_fields","fields":`+tt.fields+`}`)
		})
	}
	response, body := h.do(t, http.MethodGet, "/api/sources", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"collection":"no_key","intake":"listening","sources":[]}`)
}

// Contract: PATCH /api/sources/smtp/{id} changes the fields it gets and
// answers the source with its address. A broken rule changes nothing.
func TestEditSMTPSource(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	source := h.addSMTPSource(t, session, smtpSourceBody)
	path := "/api/sources/smtp/" + strconv.FormatInt(source.ID, 10)
	const before = `["192.0.2.10/32","2001:db8::/64"]`
	const after = `["198.51.100.0/24","192.0.2.1/32"]`

	// Each step starts from what the one before it left.
	for _, tt := range []struct {
		name, body     string
		sourceName     string
		networks       string
		journalReports bool
	}{
		{"nothing", `{}`, "Office Postfix", before, false},
		{"the name", `{"name":" Büro \u200b"}`, "Büro", before, false},
		{"the networks", `{"networks":["198.51.100.9/24","::ffff:192.0.2.1"]}`, "Büro", after, false},
		{"journal reports on", `{"journal_reports":true}`, "Büro", after, true},
		{"the name again", `{"name":"Exchange"}`, "Exchange", after, true},
		{"journal reports off", `{"journal_reports":false}`, "Exchange", after, false},
		{"everything", `{"name":"Office Postfix","networks":["192.0.2.10","2001:db8::/64"],"journal_reports":true}`,
			"Office Postfix", before, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := withAddress(smtpEntryJSON(source.ID, tt.sourceName, tt.networks, tt.journalReports, 0, "null"), source.Address)
			response, body := h.send(t, http.MethodPatch, path, strings.NewReader(tt.body), session)
			assertJSONResponse(t, response, body, http.StatusOK, want)
			response, body = h.do(t, http.MethodGet, path, session)
			assertJSONResponse(t, response, body, http.StatusOK, want)
		})
	}

	unchanged := withAddress(smtpEntryJSON(source.ID, "Office Postfix", before, true, 0, "null"), source.Address)
	for _, tt := range []struct{ name, body, fields string }{
		{"an empty name", `{"name":" ","journal_reports":false}`, `["name"]`},
		{"a null name", `{"name":null}`, `["name"]`},
		{"an empty list of networks", `{"name":"Changed","networks":[]}`, `["networks"]`},
		{"null networks", `{"networks":null}`, `["networks"]`},
		{"every address", `{"networks":["::/0"]}`, `["networks"]`},
		{"name and networks", `{"name":7,"networks":"192.0.2.1"}`, `["name","networks"]`},
		{"journal reports as text", `{"name":"Changed","journal_reports":"false"}`, `["journal_reports"]`},
		{"null journal reports", `{"journal_reports":null}`, `["journal_reports"]`},
		{"an address of the administrator's own", `{"address":"abcdefghijklmnopqrstuvwxyz"}`, `[]`},
		{"no body", ``, `[]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			response, body := h.send(t, http.MethodPatch, path, strings.NewReader(tt.body), session)
			assertJSONResponse(t, response, body, http.StatusBadRequest, `{"error":"invalid_fields","fields":`+tt.fields+`}`)
			response, body = h.do(t, http.MethodGet, path, session)
			assertJSONResponse(t, response, body, http.StatusOK, unchanged)
		})
	}
}

// Contract: replacing the address answers the source with its new one, and
// removing answers 204. After that, every route of the source answers 404.
func TestReplaceAddressAndRemoveSMTPSource(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	source := h.addSMTPSource(t, session, `{"name":"Postfix","networks":["192.0.2.1"],"journal_reports":true}`)
	kept := h.addSMTPSource(t, session, `{"name":"Kept","networks":["192.0.2.1"]}`)
	h.deliver(t, mail("one"), "", source)
	path := "/api/sources/smtp/" + strconv.FormatInt(source.ID, 10)

	response, body := h.do(t, http.MethodPost, path+"/replace-address", session)
	var replaced smtpSource
	if err := json.Unmarshal([]byte(body), &replaced); err != nil {
		t.Fatalf("%q isn't JSON: %v", body, err)
	}
	if replaced.Address == source.Address || !regexp.MustCompile(`^[a-z2-7]{26}$`).MatchString(replaced.Address) {
		t.Errorf("the address changed from %q to %q, want another one", source.Address, replaced.Address)
	}
	want := withAddress(smtpEntryJSON(source.ID, "Postfix", `["192.0.2.1/32"]`, true, 1, quote(testTime)), replaced.Address)
	assertJSONResponse(t, response, body, http.StatusOK, want)
	response, body = h.do(t, http.MethodGet, path, session)
	assertJSONResponse(t, response, body, http.StatusOK, want)

	response, body = h.do(t, http.MethodDelete, path, session)
	if response.StatusCode != http.StatusNoContent || body != "" {
		t.Errorf("DELETE %s = %d %q, want 204 and no body", path, response.StatusCode, body)
	}
	for _, id := range []string{strconv.FormatInt(source.ID, 10), "999", "abc", "0"} {
		path := "/api/sources/smtp/" + id
		for _, request := range []struct{ method, path, body string }{
			{http.MethodGet, path, ""},
			{http.MethodPatch, path, smtpSourceBody},
			{http.MethodPost, path + "/replace-address", ""},
			{http.MethodDelete, path, ""},
		} {
			response, body := h.send(t, request.method, request.path, strings.NewReader(request.body), session)
			assertJSONResponse(t, response, body, http.StatusNotFound, `{"error":"not_found"}`)
		}
	}
	response, body = h.do(t, http.MethodGet, "/api/sources", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"collection":"no_key","intake":"listening","sources":[`+
		smtpEntryJSON(kept.ID, "Kept", `["192.0.2.1/32"]`, false, 0, "null")+`]}`)
}

// Contract: without an SMTP listen address no source can be added. The ones
// there are stay readable, and can still be changed and removed.
func TestSMTPSourcesWhileOff(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{smtpOff: true})
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	const address = "abcdefghijklmnopqrstuvwxyz"
	for _, statement := range []string{
		fmt.Sprintf("INSERT INTO smtp_source (id, name, address_key, created_at) VALUES (4, 'Postfix', '%s', %d)", address, testNow.UnixMilli()),
		"INSERT INTO smtp_source_network (source_id, network) VALUES (4, '192.0.2.1/32')",
	} {
		if _, err := h.db.Writer.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	entry := smtpEntryJSON(4, "Postfix", `["192.0.2.1/32"]`, false, 0, "null")

	response, body := h.send(t, http.MethodPost, "/api/sources/smtp", strings.NewReader(smtpSourceBody), session)
	assertJSONResponse(t, response, body, http.StatusConflict, `{"error":"intake_off"}`)
	response, body = h.do(t, http.MethodGet, "/api/sources", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"collection":"no_key","intake":"off","sources":[`+entry+`]}`)
	response, body = h.do(t, http.MethodGet, "/api/sources/smtp/4", session)
	assertJSONResponse(t, response, body, http.StatusOK, withAddress(entry, address))

	entry = smtpEntryJSON(4, "Office", `["192.0.2.1/32"]`, false, 0, "null")
	response, body = h.send(t, http.MethodPatch, "/api/sources/smtp/4", strings.NewReader(`{"name":"Office"}`), session)
	assertJSONResponse(t, response, body, http.StatusOK, withAddress(entry, address))
	response, body = h.do(t, http.MethodPost, "/api/sources/smtp/4/replace-address", session)
	if response.StatusCode != http.StatusOK || strings.Contains(body, address) {
		t.Errorf("replacing the address = %d %s, want 200 with another address", response.StatusCode, body)
	}
	response, body = h.do(t, http.MethodDelete, "/api/sources/smtp/4", session)
	if response.StatusCode != http.StatusNoContent {
		t.Errorf("DELETE /api/sources/smtp/4 = %d %s, want 204", response.StatusCode, body)
	}
}

// deadlineRecorder records the write deadline a handler asks for.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (r *deadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	r.deadline = deadline
	return nil
}

// Changing the journal report setting queues each of the source's messages.
// With 5,000,000 of them, the supported size, that can take 2 minutes, and the
// server's own limit of 30 seconds would cut the answer off.
func TestEditSMTPSourceHasTimeForALargeSource(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	source := h.addSMTPSource(t, session, smtpSourceBody)

	request := httptest.NewRequest(http.MethodPatch, "/api/sources/smtp/"+strconv.FormatInt(source.ID, 10),
		strings.NewReader(`{"journal_reports":true}`))
	request.Header.Set("Content-Type", "application/json")
	session(request)
	recorder := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	start := time.Now()
	h.server.Config.Handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s, want 200", recorder.Code, recorder.Body)
	}
	if limit := recorder.deadline.Sub(start); limit < 2*time.Minute {
		t.Errorf("the answer may take %s, want at least 2 minutes", limit)
	}
}

// Contract: the list and the source's own answer mark a quiet source, until
// its next delivery.
func TestQuietSMTPSource(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	source := h.addSMTPSource(t, h.signIn(t, "admin@example.test"), `{"name":"Postfix","networks":["192.0.2.1"]}`)
	h.clock.Advance(24 * time.Hour)
	// The first session ended meanwhile.
	session := h.signIn(t, "admin@example.test")
	assert := func(entry string) {
		t.Helper()
		response, body := h.do(t, http.MethodGet, "/api/sources", session)
		assertJSONResponse(t, response, body, http.StatusOK, `{"collection":"no_key","intake":"listening","sources":[`+entry+`]}`)
		response, body = h.do(t, http.MethodGet, "/api/sources/smtp/"+strconv.FormatInt(source.ID, 10), session)
		assertJSONResponse(t, response, body, http.StatusOK, withAddress(entry, source.Address))
	}

	assert(strings.Replace(smtpEntryJSON(source.ID, "Postfix", `["192.0.2.1/32"]`, false, 0, "null"), `"quiet":false`, `"quiet":true`, 1))
	h.deliver(t, mail("one"), "", source)
	assert(smtpEntryJSON(source.ID, "Postfix", `["192.0.2.1/32"]`, false, 1, quote(formatTime(testNow.Add(24*time.Hour)))))
}

// Contract: until a source's first delivery, its own answer has the reasons why
// deliveries were refused since it was added, and the list has none of them.
func TestSMTPSourceRefusalsWhileWaiting(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	source := h.addSMTPSource(t, session, `{"name":"Exchange Online","networks":["192.0.2.1"],"journal_reports":true}`)
	path := "/api/sources/smtp/" + strconv.FormatInt(source.ID, 10)
	entry := func(archived int, lastDeliveryAt string) string {
		return smtpEntryJSON(source.ID, "Exchange Online", `["192.0.2.1/32"]`, true, archived, lastDeliveryAt)
	}
	h.clock.Advance(time.Minute)
	h.intake.Accepts(strings.Repeat("a", 26), netip.MustParseAddr("192.0.2.1"))
	h.clock.Advance(time.Minute)
	h.intake.Refused(smtpserver.NoEncryption, nil)

	response, body := h.do(t, http.MethodGet, path, session)
	assertJSONResponse(t, response, body, http.StatusOK, withRefusals(entry(0, "null"), source.Address,
		fmt.Sprintf(`[{"reason":"unknown_address","last_at":%q},{"reason":"no_encryption","last_at":%q}]`,
			formatTime(testNow.Add(time.Minute)), formatTime(testNow.Add(2*time.Minute)))))
	response, body = h.do(t, http.MethodGet, "/api/sources", session)
	assertJSONResponse(t, response, body, http.StatusOK,
		`{"collection":"no_key","intake":"listening","sources":[`+entry(0, "null")+`]}`)

	h.deliver(t, mail("one"), "", source)
	response, body = h.do(t, http.MethodGet, path, session)
	assertJSONResponse(t, response, body, http.StatusOK,
		withAddress(entry(1, quote(formatTime(testNow.Add(2*time.Minute)))), source.Address))
}

// Contract: the list holds both kinds, sorted by name, then type, then ID.
// The kinds have separate IDs, so one of each can have the same.
func TestListBothKindsOfSource(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	mailboxID := h.insertKeylessSource(t)
	anna := h.addSMTPSource(t, session, `{"name":"Anna","networks":["192.0.2.1"],"journal_reports":true}`)
	second := h.addSMTPSource(t, session, `{"name":"Anna","networks":["192.0.2.1"]}`)
	alt := h.addSMTPSource(t, session, `{"name":"Alt","networks":["192.0.2.1"]}`)
	removed := h.addSMTPSource(t, session, `{"name":"Removed","networks":["192.0.2.1"]}`)
	h.removeSMTPSource(t, removed.ID)
	if mailboxID != anna.ID {
		t.Fatalf("the mailbox has ID %d and the mail server %d, want the same", mailboxID, anna.ID)
	}
	h.clock.Advance(time.Minute)
	h.deliver(t, mail("one"), "", anna)
	h.deliver(t, mail("two"), "", anna)
	h.clock.Advance(time.Minute)
	h.deliver(t, mail("two"), "", anna)
	delivered := quote(formatTime(testNow.Add(2 * time.Minute)))

	response, body := h.do(t, http.MethodGet, "/api/sources", session)

	// The collector has no key, so the mailbox can't sync.
	var listed struct {
		Sources []json.RawMessage `json:"sources"`
	}
	if err := json.Unmarshal([]byte(body), &listed); err != nil || len(listed.Sources) != 4 {
		t.Fatalf("GET /api/sources = %d %s, want four sources", response.StatusCode, body)
	}
	var mailbox struct {
		Type string `json:"type"`
		ID   int64  `json:"id"`
		Host string `json:"host"`
	}
	if err := json.Unmarshal(listed.Sources[1], &mailbox); err != nil || mailbox.Type != "imap" || mailbox.ID != mailboxID || mailbox.Host == "" {
		t.Errorf("the second source is %s, want the mailbox", listed.Sources[1])
	}
	networks := `["192.0.2.1/32"]`
	assertJSONResponse(t, response, body, http.StatusOK, `{"collection":"no_key","intake":"listening","sources":[`+
		smtpEntryJSON(alt.ID, "Alt", networks, false, 0, "null")+","+
		string(listed.Sources[1])+","+
		smtpEntryJSON(anna.ID, "Anna", networks, true, 2, delivered)+","+
		smtpEntryJSON(second.ID, "Anna", networks, false, 0, "null")+`]}`)
	for _, source := range []smtpSource{anna, second, alt, removed} {
		if strings.Contains(body, source.Address) {
			t.Errorf("the list holds the address of source %d", source.ID)
		}
	}

	// Each kind's route reads its own source.
	response, body = h.do(t, http.MethodGet, "/api/sources/smtp/"+strconv.FormatInt(anna.ID, 10), session)
	assertJSONResponse(t, response, body, http.StatusOK,
		withAddress(smtpEntryJSON(anna.ID, "Anna", networks, true, 2, delivered), anna.Address))
	response, body = h.do(t, http.MethodGet, "/api/sources/"+strconv.FormatInt(mailboxID, 10), session)
	if response.StatusCode != http.StatusOK || !strings.Contains(body, `"type":"imap"`) || strings.Contains(body, anna.Address) {
		t.Errorf("GET /api/sources/%d = %d %s, want the mailbox", mailboxID, response.StatusCode, body)
	}

	for _, id := range []string{strconv.FormatInt(removed.ID, 10), "999", "abc", "-1", "0"} {
		response, body := h.do(t, http.MethodGet, "/api/sources/smtp/"+id, session)
		assertJSONResponse(t, response, body, http.StatusNotFound, `{"error":"not_found"}`)
	}
}
