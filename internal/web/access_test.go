package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/testkit/exporttest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

const noSession = `{"error":"no_session"}`

// wildcard matches a path wildcard such as {id} in a route pattern.
var wildcard = regexp.MustCompile(`\{[^}]+\}`)

// concretePath fills each wildcard in a route's path with id.
func concretePath(path string, id int64) string {
	return wildcard.ReplaceAllString(path, strconv.FormatInt(id, 10))
}

// routePath fills a route's wildcards: with sourceID under /api/sources/,
// with exportID under /api/exports/, and with messageID elsewhere.
func routePath(r route, messageID, sourceID int64, exportID string) string {
	switch {
	case strings.HasPrefix(r.path, "/api/sources/"):
		return concretePath(r.path, sourceID)
	case strings.HasPrefix(r.path, "/api/exports/"):
		return wildcard.ReplaceAllLiteralString(r.path, exportID)
	}
	return concretePath(r.path, messageID)
}

// requestBody is what a direct request to the route sends, so a request
// that got through would change or reveal something: a valid source for the
// source routes, for the mailbox at addr or a mail server; an export of
// messageID; a Select all of every message; a deletion key for the path's
// message; and new mail for any other route that takes a body.
// The host is localhost, so a source for 127.0.0.1 isn't a duplicate. An
// empty addr stands for port 993.
func requestBody(t *testing.T, r route, messageID int64, addr string) io.Reader {
	t.Helper()
	port := 993
	if addr != "" {
		_, portText, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatal(err)
		}
		if port, err = strconv.Atoi(portText); err != nil {
			t.Fatal(err)
		}
	}
	mailbox := map[string]any{
		"host": "localhost", "port": port, "security": "tls", "user_name": mailboxUser, "password": mailboxPassword,
	}
	switch r.pattern() {
	case "POST /api/sources":
		mailbox["name"] = "Sent directly"
		mailbox["folders"] = []string{"INBOX"}
		return bytes.NewReader(encode(t, mailbox))
	case "POST /api/sources/check":
		return bytes.NewReader(encode(t, mailbox))
	case "PATCH /api/sources/{id}":
		return strings.NewReader(`{"name":"Changed directly","folders":["INBOX","Sent directly"]}`)
	case "POST /api/sources/google/client":
		return strings.NewReader(oauthClientBody)
	case "POST /api/sources/google/sign-in":
		return strings.NewReader(`{}`)
	case "POST /api/sources/google/finish":
		return strings.NewReader(`{"state":"sent directly","code":"sent directly"}`)
	case "POST /api/sources/google":
		return strings.NewReader(`{"sign_in_id":"sent directly","name":"Sent directly","folders":["INBOX"]}`)
	case "POST /api/sources/smtp":
		return strings.NewReader(smtpSourceBody)
	case "PATCH /api/sources/smtp/{id}":
		return strings.NewReader(`{"name":"Changed directly","networks":["192.0.2.99"],"journal_reports":true}`)
	case "POST /api/sources/{id}/check":
		return strings.NewReader(`{}`)
	case "POST /api/exports":
		return strings.NewReader(exportBody(messageID))
	case "POST /api/search/ids":
		return strings.NewReader(idsBody(t, nil))
	case "POST /api/messages/{id}/delete":
		return strings.NewReader(deleteBody("direct-deletion-key-0001"))
	}
	if r.method == http.MethodPost && !strings.HasPrefix(r.path, "/api/sources/") {
		return bytes.NewReader(mail("sent without a session"))
	}
	return nil
}

// sourceState dumps every source, folder, and network row, sealed passwords
// and addresses included, so a test can tell whether a request changed any.
func (h *harness) sourceState(t *testing.T) string {
	t.Helper()
	var dump strings.Builder
	for _, table := range []string{
		"imap_source", "imap_folder", "imap_message_problem", "imap_journal_source", "oauth_client",
		"smtp_source", "smtp_source_network", "smtp_journal_source", "smtp_source_delivery",
	} {
		rows, err := h.db.Reader.Query("SELECT * FROM " + table + " ORDER BY rowid")
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&dump, "%s %v\n", table, values)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	return dump.String()
}

// withSource is a harness whose collector has a key and trusts a double,
// with one source for it, saved over the API, and one SMTP source. As the
// first of their kinds, both have the ID it returns. The collector doesn't
// start, so nothing syncs.
func withSource(t *testing.T) (*harness, *imaptest.Server, int64) {
	t.Helper()
	double := newMailbox(t)
	h := newHarnessWith(t, routes(), harnessOptions{key: true, roots: trusting(t, double)})
	h.createAccount(t, "source-owner@example.test")
	owner := h.signIn(t, "source-owner@example.test")
	response, body := h.send(t, http.MethodPost, "/api/sources", bytes.NewReader(encode(t, sourceBody(t, double))), owner)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sources = %d %s, want 201", response.StatusCode, body)
	}
	id := createdID(t, body)
	if smtp := h.addSMTPSource(t, owner, smtpSourceBody); smtp.ID != id {
		t.Fatalf("the SMTP source has ID %d, want %d, so one ID fills every source route", smtp.ID, id)
	}
	return h, double, id
}

// createdID reads the id from a source answer.
func createdID(t *testing.T, body string) int64 {
	t.Helper()
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil || created.ID == 0 {
		t.Fatalf("no source ID in %q: %v", body, err)
	}
	return created.ID
}

// Generated from the route table, so a new route is covered as soon as it's
// added.
func TestEveryRouteDeniesWithoutSession(t *testing.T) {
	t.Parallel()
	h, double, sourceID := withSource(t)
	h.createAccount(t, "admin@example.test")
	h.createAccount(t, "second@example.test")

	// Each way a session ends, set up in turn. Expiry comes first, because
	// moving the clock ends every session started before it.
	expired := h.signInToken(t, "admin@example.test")
	h.clock.Advance(12 * time.Hour)

	valid := h.signIn(t, "admin@example.test")
	response, body := h.send(t, http.MethodPost, "/api/imports", bytes.NewReader(mail("already here")), valid)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("import = %d %s, want 201", response.StatusCode, body)
	}
	id := messageID(t, body)
	started := h.startExport(t, valid, id)

	signedOut := h.signInToken(t, "admin@example.test")
	response, body = h.do(t, http.MethodDelete, "/api/session", withSession(signedOut))
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("sign out = %d %s, want 204", response.StatusCode, body)
	}

	passwordChanged := h.signInToken(t, "second@example.test")
	if _, err := h.identity.SetPassword(context.Background(), "second@example.test", "a brand new password"); err != nil {
		t.Fatal(err)
	}

	without := []struct {
		name   string
		change func(*http.Request)
	}{
		{"no cookie", nil},
		{"garbage token", withGarbageCookie},
		{"expired session", withSession(expired)},
		{"signed-out session", withSession(signedOut)},
		{"session ended by a password change", withSession(passwordChanged)},
	}

	before := h.counts(t)
	sourcesBefore := h.sourceState(t)
	logBefore := h.log.String()
	var checked int
	for _, r := range routes() {
		if r.access != signedIn {
			continue
		}
		checked++
		path := routePath(r, id, sourceID, started.ID)
		for _, tt := range without {
			t.Run(r.pattern()+"/"+tt.name, func(t *testing.T) {
				response, body := h.send(t, r.method, path, requestBody(t, r, id, double.Addr()), tt.change)

				want := noSession
				if r.path == "/api/messages/{id}/html" {
					// The preview loads in a frame, which shows a body as a
					// page, so its 401 is empty.
					want = ""
				}
				if response.StatusCode != http.StatusUnauthorized || body != want {
					t.Fatalf("%s %s = %d %q, want 401 %q", r.method, path, response.StatusCode, body, want)
				}
			})
		}
	}
	if checked == 0 {
		t.Fatal("the route table has no SignedIn route")
	}
	if after := h.counts(t); after != before {
		t.Fatalf("the archive changed: %+v, then %+v", before, after)
	}
	if after := h.sourceState(t); after != sourcesBefore {
		t.Fatalf("the sources changed:\n%s\nthen\n%s", sourcesBefore, after)
	}
	if n := double.Logins(); n != 1 {
		t.Errorf("the double saw %d LOGIN commands, want 1: the source's own", n)
	}
	if lines := requestLines(h.log.String(), logBefore); len(lines) > 0 {
		t.Errorf("the denied requests logged %q", lines)
	}

	// The valid session still works, so the denials above weren't about it.
	response, body = h.do(t, http.MethodGet, "/api/session", valid)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/session with a valid session = %d %s", response.StatusCode, body)
	}
	// No denied request took the export's file.
	exporttest.Check(t, h.fetchExport(t, valid, started))
}

// Each leak marker sits in one place a mail route could answer from. They're
// single lowercase words, so search finds them and a check on a lowercased
// answer also catches a copy whose case changed.
const (
	leakSubject  = "subjectleakq3m8"
	leakName     = "nameleakv5k2"
	leakFrom     = "fromleakd7w4"
	leakTo       = "toleakj2p6"
	leakText     = "textleakn8c1"
	leakHTML     = "htmlleakf4x9"
	leakFileName = "fileleakr6b3"
	leakBytes    = "bytesleakh1t7"
)

var leakMarkers = []string{leakSubject, leakName, leakFrom, leakTo, leakText, leakHTML, leakFileName, leakBytes}

// leakMail has a marker in its subject, the sender's name, both addresses,
// both bodies, its attachment's name, and the attachment's bytes, which are
// part 2. The name is capitalized, as names are. The text body's unknown
// character set puts it on the problem list.
func leakMail() []byte {
	return []byte(strings.Join([]string{
		"From: Nameleakv5k2 <" + leakFrom + "@example.test>",
		"To: " + leakTo + "@example.test",
		"Subject: " + leakSubject,
		"Date: Mon, 2 Nov 2026 09:14:55 +0100",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="mix"`,
		"",
		"--mix",
		`Content-Type: multipart/alternative; boundary="alt"`,
		"",
		"--alt",
		"Content-Type: text/plain; charset=x-unknown",
		"",
		leakText,
		"--alt",
		"Content-Type: text/html; charset=utf-8",
		"",
		"<p>" + leakHTML + "</p>",
		"--alt--",
		"--mix",
		"Content-Type: application/octet-stream",
		`Content-Disposition: attachment; filename="` + leakFileName + `.bin"`,
		"",
		leakBytes,
		"--mix--",
		"",
	}, "\r\n"))
}

// answerText is a response's headers and body, lowercased, for a marker
// search.
func answerText(response *http.Response, body string) string {
	var text strings.Builder
	for name, values := range response.Header {
		fmt.Fprintf(&text, "%s: %s\n", name, strings.Join(values, ", "))
	}
	text.WriteString(body)
	return strings.ToLower(text.String())
}

// waitUntilFound searches for word until the answer finds a message and
// leaves none out, so processing and indexing have reached every message.
func (h *harness) waitUntilFound(t *testing.T, session func(*http.Request), word string) {
	t.Helper()
	waitFor(t, "the message in the index", func() bool {
		response, body := h.send(t, http.MethodPost, "/api/search", strings.NewReader(searchBody(word, 1)), session)
		var answer struct {
			Total       int `json:"total"`
			NotIncluded int `json:"not_included"`
		}
		return response.StatusCode == http.StatusOK && json.Unmarshal([]byte(body), &answer) == nil &&
			answer.Total == 1 && answer.NotIncluded == 0
	})
}

// unchanged leaves a request as it is.
func unchanged(*http.Request) {}

// rebuildCount counts the rebuilds ever started.
func (h *harness) rebuildCount(t *testing.T) int {
	t.Helper()
	var count int
	if err := h.db.Reader.QueryRow("SELECT COUNT(*) FROM search_rebuild").Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// The routes that read mail or start a rebuild or a check deny a caller whose session is
// missing, expired, or signed out, however the browser asks, and no answer
// carries anything from the message. With a valid session, the same requests
// return the markers, so a leak would show.
func TestPreviewWithoutSession(t *testing.T) {
	t.Parallel()
	// Room for a rebuild, so one that got through would start.
	disk := &fakeDisk{free: 100 * gib}
	h := newHarnessWith(t, routes(), harnessOptions{search: testutil.SearchBinary(t), freeSpace: disk.read, views: "1"})
	h.createAccount(t, "admin@example.test")

	// Expiry comes first, because moving the clock ends every session started
	// before it.
	expired := h.signInToken(t, "admin@example.test")
	h.clock.Advance(12 * time.Hour)
	valid := h.signIn(t, "admin@example.test")
	signedOut := h.signInToken(t, "admin@example.test")
	if response, body := h.do(t, http.MethodDelete, "/api/session", withSession(signedOut)); response.StatusCode != http.StatusNoContent {
		t.Fatalf("sign out = %d %s, want 204", response.StatusCode, body)
	}

	id := h.importMail(t, valid, leakMail(), "leak.eml")
	h.waitUntilFound(t, valid, leakSubject)
	message := "/api/messages/" + strconv.FormatInt(id, 10)

	type mailRoute struct {
		method, path, body string
		// shows are the markers a valid session's answer holds.
		shows []string
	}
	routes := []mailRoute{
		{http.MethodPost, "/api/search", searchBody(leakSubject, 1), []string{leakSubject, leakName, leakFrom}},
		{http.MethodGet, "/api/messages", "", []string{leakSubject, leakName, leakFrom}},
		{http.MethodGet, "/api/processing-problems", "", []string{leakSubject, leakName, leakFrom}},
		{http.MethodGet, message + "/content", "", []string{leakSubject, leakName, leakFrom, leakTo, leakFileName}},
		{http.MethodGet, message + "/text", "", []string{leakText}},
		{http.MethodGet, message + "/html", "", []string{leakHTML}},
		{http.MethodGet, message + "/html?images=1", "", []string{leakHTML}},
		{http.MethodGet, message + "/attachments/2", "", []string{leakFileName, leakBytes}},
		{http.MethodGet, "/api/status", "", nil},
	}
	send := func(t *testing.T, method, path, body string, change func(*http.Request)) (*http.Response, string) {
		t.Helper()
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		return h.send(t, method, path, reader, change)
	}

	for _, route := range routes {
		t.Run("with a session "+route.method+" "+route.path, func(t *testing.T) {
			response, body := send(t, route.method, route.path, route.body, valid)
			if response.StatusCode != http.StatusOK {
				t.Fatalf("status = %d %s, want 200", response.StatusCode, body)
			}
			text := answerText(response, body)
			for _, marker := range route.shows {
				if !strings.Contains(text, marker) {
					t.Errorf("the answer lacks %s, so a leak wouldn't show: %s", marker, body)
				}
			}
		})
	}

	sessions := []struct {
		name   string
		change func(*http.Request)
	}{
		{"no session", unchanged},
		{"expired session", withSession(expired)},
		{"signed-out session", withSession(signedOut)},
	}
	asks := []struct {
		name   string
		change func(*http.Request)
	}{
		{"fetched", unchanged},
		{"opened as a page", both(
			withHeader("Sec-Fetch-Mode", "navigate"), withHeader("Sec-Fetch-Dest", "document"),
			withHeader("Referer", h.server.URL+"/messages/"+strconv.FormatInt(id, 10)),
		)},
		{"in a frame", both(withHeader("Sec-Fetch-Mode", "navigate"), withHeader("Sec-Fetch-Dest", "iframe"))},
	}
	denied := append(routes,
		mailRoute{http.MethodPost, "/api/search/rebuild", "", nil},
		mailRoute{http.MethodPost, "/api/integrity/check", "", nil})
	for _, route := range denied {
		for _, session := range sessions {
			for _, ask := range asks {
				t.Run(route.method+" "+route.path+"/"+session.name+"/"+ask.name, func(t *testing.T) {
					response, body := send(t, route.method, route.path, route.body, both(session.change, ask.change))

					redirected := response.StatusCode == http.StatusSeeOther &&
						strings.HasPrefix(response.Header.Get("Location"), "/sign-in?ended=1&next=")
					if response.StatusCode != http.StatusUnauthorized && !redirected {
						t.Fatalf("status = %d to %q, want 401 or 303 to sign-in", response.StatusCode, response.Header.Get("Location"))
					}
					text := answerText(response, body)
					for _, marker := range leakMarkers {
						if strings.Contains(text, marker) {
							t.Errorf("the answer holds %s:\n%s", marker, text)
						}
					}
				})
			}
		}
	}

	if n := h.rebuildCount(t); n != 0 {
		t.Errorf("%d rebuilds started, want none", n)
	}
	if state := h.integrity(t, valid).State; state != "not_run" {
		t.Errorf("the integrity check is %s, want not_run", state)
	}
	// The valid session still searches, so the denials weren't about search.
	response, body := send(t, http.MethodPost, "/api/search", searchBody(leakSubject, 1), valid)
	if response.StatusCode != http.StatusOK || !strings.Contains(body, leakSubject) {
		t.Fatalf("search with the valid session = %d %s, want 200 with the message", response.StatusCode, body)
	}
}

// Another site can't make a signed-in administrator's browser search, or
// start a rebuild or a check. The same rebuild from this site starts one, so the refusal
// is what kept the row out.
func TestForgedSearchAndRebuildAreRefused(t *testing.T) {
	t.Parallel()
	// Room for a rebuild, so one that got through would start.
	disk := &fakeDisk{free: 100 * gib}
	h := newHarnessWith(t, routes(), harnessOptions{search: testutil.SearchBinary(t), freeSpace: disk.read})
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	h.importMail(t, session, leakMail(), "leak.eml")
	h.waitUntilFound(t, session, leakSubject)

	forgeries := []struct {
		name   string
		change func(*http.Request)
	}{
		{"Sec-Fetch-Site cross-site", withHeader("Sec-Fetch-Site", "cross-site")},
		{"Origin of another site", withHeader("Origin", "http://elsewhere.test")},
		{"both", both(withHeader("Sec-Fetch-Site", "cross-site"), withHeader("Origin", "http://elsewhere.test"))},
	}
	for _, route := range []struct{ path, body string }{
		{"/api/search/rebuild", ""},
		{"/api/integrity/check", ""},
		{"/api/processing-problems/retry", exportBody(1)}, {"/api/processing-problems/delete", exportBody(1)},
		{"/api/search", searchBody(leakSubject, 1)},
	} {
		for _, forgery := range forgeries {
			t.Run(route.path+"/"+forgery.name, func(t *testing.T) {
				response, body := h.send(t, http.MethodPost, route.path, strings.NewReader(route.body), both(session, forgery.change))

				assertJSONResponse(t, response, body, http.StatusForbidden, crossOrigin)
				if strings.Contains(strings.ToLower(body), leakSubject) {
					t.Errorf("the answer holds the subject: %s", body)
				}
			})
		}
	}
	if n := h.rebuildCount(t); n != 0 {
		t.Fatalf("%d rebuilds started, want none", n)
	}
	if state := h.integrity(t, session).State; state != "not_run" {
		t.Errorf("the integrity check is %s, want not_run", state)
	}

	response, body := h.send(t, http.MethodPost, "/api/search/rebuild", nil, both(session, withHeader("Sec-Fetch-Site", "same-origin")))
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("a rebuild from this site = %d %s, want 202", response.StatusCode, body)
	}
	if n := h.rebuildCount(t); n != 1 {
		t.Fatalf("%d rebuilds after one from this site, want 1", n)
	}
}

// Only sign-in and the static application files are reachable without a
// session. Adding another Public route, or one with no rule, fails here.
func TestOnlyTheAllowlistIsPublic(t *testing.T) {
	t.Parallel()
	allowlist := map[string]bool{
		"POST /api/session": true,
		"/":                 true, // The static files. Their handler takes GET and HEAD only.
	}

	seen := map[string]bool{}
	for _, r := range routes() {
		pattern := r.pattern()
		switch r.access {
		case public:
			if !allowlist[pattern] {
				t.Errorf("%s is Public; only sign-in and static files may be public", pattern)
			}
			seen[pattern] = true
		case signedIn:
		default:
			t.Errorf("%s declares no access rule", pattern)
		}
		if r.handler == nil {
			t.Errorf("%s has no handler", pattern)
		}
	}
	for pattern := range allowlist {
		if !seen[pattern] {
			t.Errorf("the allowlist names %s, which isn't a Public route", pattern)
		}
	}
}

// A route with no declared rule answers 403, even to a caller with a valid
// session.
func TestUndeclaredRouteRefusesASignedInCaller(t *testing.T) {
	t.Parallel()
	var ran atomic.Bool
	h := newHarness(t, append(routes(),
		route{method: http.MethodGet, path: "/api/undeclared", handler: recordRun(&ran)},
	))
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")

	response, body := h.do(t, http.MethodGet, "/api/undeclared", session)

	assertJSONResponse(t, response, body, http.StatusForbidden, `{"error":"no_access_rule"}`)
	if ran.Load() {
		t.Fatal("the handler ran")
	}
}

// Contract: a path under /api/ with no route answers 401 without a session and
// 404 with one.
func TestUnknownAPIPath(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")

	for _, tt := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/nothing-here"},
		{http.MethodGet, "/api/messages/1/elsewhere"},
		{http.MethodPut, "/api/messages"},
		{http.MethodPatch, "/api/session"},
	} {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			response, body := h.do(t, tt.method, tt.path, nil)
			assertJSONResponse(t, response, body, http.StatusUnauthorized, noSession)

			response, body = h.do(t, tt.method, tt.path, session)
			assertJSONResponse(t, response, body, http.StatusNotFound, `{"error":"not_found"}`)
		})
	}
}

func withHeader(name, value string) func(*http.Request) {
	return func(request *http.Request) {
		request.Header.Set(name, value)
	}
}

// Contract, Download: the address opened in a tab with no session lands on sign-in
// with the session-ended message, and returns to the page it came from. Any
// other request without a session gets 401.
func TestDownloadWithoutSessionRedirectsANavigation(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	expired := h.signInToken(t, "admin@example.test")
	h.clock.Advance(12 * time.Hour)
	session := h.signIn(t, "admin@example.test")
	content := mail("linked")
	response, body := h.send(t, http.MethodPost, "/api/imports", bytes.NewReader(content), session)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("import = %d %s, want 201", response.StatusCode, body)
	}
	path := "/api/messages/" + strconv.FormatInt(messageID(t, body), 10) + "/original"
	navigate := withHeader("Sec-Fetch-Mode", "navigate")
	sameOrigin := h.server.URL

	redirects := []struct {
		name     string
		change   func(*http.Request)
		location string
	}{
		{"same-origin Referer with a query", both(navigate, withHeader("Referer", sameOrigin+"/?page=3")), "/sign-in?ended=1&next=%2F%3Fpage%3D3"},
		{"same-origin Referer at the root", both(navigate, withHeader("Referer", sameOrigin+"/")), "/sign-in?ended=1&next=%2F"},
		{"same-origin Referer with two parameters", both(navigate, withHeader("Referer", sameOrigin+"/?message=5&page=2")), "/sign-in?ended=1&next=%2F%3Fmessage%3D5%26page%3D2"},
		{"Referer from another site", both(navigate, withHeader("Referer", "http://elsewhere.test/?page=3")), "/sign-in?ended=1&next=%2F"},
		{"Referer from another port on the same host", both(navigate, withHeader("Referer", "http://127.0.0.1:1/?page=3")), "/sign-in?ended=1&next=%2F"},
		{"no Referer", navigate, "/sign-in?ended=1&next=%2F"},
		{"garbage token", both(navigate, withGarbageCookie, withHeader("Referer", sameOrigin+"/?page=3")), "/sign-in?ended=1&next=%2F%3Fpage%3D3"},
		{"expired session", both(navigate, withSession(expired), withHeader("Referer", sameOrigin+"/?page=3")), "/sign-in?ended=1&next=%2F%3Fpage%3D3"},
	}
	for _, tt := range redirects {
		t.Run(tt.name, func(t *testing.T) {
			response, body := h.do(t, http.MethodGet, path, tt.change)

			if response.StatusCode != http.StatusSeeOther {
				t.Fatalf("status = %d %q, want 303", response.StatusCode, body)
			}
			if got := response.Header.Get("Location"); got != tt.location {
				t.Errorf("Location = %q, want %q", got, tt.location)
			}
			if got := response.Header.Get("MailArkiv-Response"); got != "1" {
				t.Errorf("MailArkiv-Response = %q, want 1", got)
			}
			if response.Header.Get("Content-Disposition") != "" || strings.Contains(body, "linked") {
				t.Errorf("the redirect carries the message: %q", body)
			}
		})
	}

	t.Run("a request that isn't a navigation", func(t *testing.T) {
		response, body := h.do(t, http.MethodGet, path, both(withHeader("Sec-Fetch-Mode", "cors"), withHeader("Referer", sameOrigin+"/?page=3")))
		assertJSONResponse(t, response, body, http.StatusUnauthorized, noSession)
	})

	t.Run("a navigation with a session downloads", func(t *testing.T) {
		response, body := h.do(t, http.MethodGet, path, both(navigate, session, withHeader("Referer", sameOrigin+"/")))
		if response.StatusCode != http.StatusOK || body != string(content) {
			t.Fatalf("status = %d, want 200 with the original", response.StatusCode)
		}
	})
}

// Contract: a failed session lookup answers 500 and doesn't run the route. It
// never answers 401 or redirects, because the session may still be valid.
func TestEverySignedInRouteFailsClosedWhenTheCatalogFails(t *testing.T) {
	t.Parallel()
	var ran atomic.Bool
	table := routes()
	for i := range table {
		if table[i].access == signedIn {
			table[i].handler = recordRun(&ran)
		}
	}
	h := newHarness(t, table)
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	if err := h.db.Close(); err != nil {
		t.Fatal(err)
	}

	for _, r := range table {
		if r.access != signedIn {
			continue
		}
		path := concretePath(r.path, 1)
		t.Run(r.pattern(), func(t *testing.T) {
			change := both(session, withHeader("Sec-Fetch-Mode", "navigate"), withHeader("Referer", h.server.URL+"/"))
			response, body := h.send(t, r.method, path, requestBody(t, r, 1, ""), change)

			assertJSONResponse(t, response, body, http.StatusInternalServerError, `{"error":"internal_error"}`)
			if ran.Load() {
				t.Fatal("the handler ran")
			}
		})
	}
}
