package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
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

// removeSMTPSource removes a source as the catalog holds it.
func (h *harness) removeSMTPSource(t *testing.T, id int64) {
	t.Helper()
	for _, statement := range []string{
		"UPDATE smtp_source SET removed_at = 1, address_key = NULL WHERE id = ?",
		"DELETE FROM smtp_source_network WHERE source_id = ?",
	} {
		if _, err := h.db.Writer.Exec(statement, id); err != nil {
			t.Fatal(err)
		}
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

// smtpEntryJSON is an SMTP source's list entry as the contract writes it.
// networks and lastDeliveryAt are JSON.
func smtpEntryJSON(id int64, name, networks string, journalReports bool, archived int, lastDeliveryAt string) string {
	return fmt.Sprintf(`{"type":"smtp","id":%d,"name":%s,"networks":%s,"journal_reports":%t,"created_at":%q,"archived":%d,"last_delivery_at":%s}`,
		id, quote(name), networks, journalReports, testTime, archived, lastDeliveryAt)
}

// withAddress is an SMTP source's own answer: its list entry and its address.
func withAddress(entry, address string) string {
	return strings.TrimSuffix(entry, "}") + fmt.Sprintf(`,"address":%q}`, address)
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

// Contract: without an SMTP listen address no source can be added, and the
// ones there are stay readable.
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
