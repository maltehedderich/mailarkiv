package web

import (
	"bytes"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/testkit/exporttest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// globalPolicy is the Content-Security-Policy on every answer but a preview's.
const globalPolicy = "frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

// fileWords are what only an export's file holds: the ZIP local header's
// signature, the names of its two closing entries, and manifest fields. They
// are lowercase, as answerText is.
var fileWords = []string{"pk\x03\x04", "sha256sums", "manifest.json", "format_version", "exported_by"}

// assertClosed checks a refusal: only its JSON error, nothing for the browser
// to save, the policy that keeps it out of frames, and nothing from the mail
// or an export's file in its headers or body.
func assertClosed(t *testing.T, response *http.Response, body string, status int, code string) {
	t.Helper()
	assertRefusal(t, response, body, status, code)
	assertOne(t, response, "Content-Security-Policy", globalPolicy)
	text := answerText(response, body)
	for _, word := range slices.Concat(fileWords, leakMarkers) {
		if strings.Contains(text, word) {
			t.Errorf("the refusal holds %q:\n%s", word, text)
		}
	}
}

// requestLines returns the log lines written after before that a request
// could have caused. Processing and the search process log on their own.
func requestLines(log, before string) []string {
	var lines []string
	for line := range strings.Lines(strings.TrimPrefix(log, before)) {
		if strings.Contains(line, `"msg":"export started"`) || strings.Contains(line, `"msg":"request failed"`) {
			lines = append(lines, line)
		}
	}
	return lines
}

// The routes that start, follow, and fetch an export, and the two Select all
// routes, deny every caller without a valid session and refuse requests from
// another site. No refusal holds a byte of mail or of an export's file. Every
// administrator may export every message, and only the session that started
// an export gets its file.
func TestExportAccess(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{search: testutil.SearchBinary(t)})
	h.createAccount(t, "admin@example.test")
	h.createAccount(t, "second@example.test")

	// Expiry comes first, because moving the clock ends every session started
	// before it.
	expired := h.signInToken(t, "admin@example.test")
	h.clock.Advance(12 * time.Hour)
	admin := h.signIn(t, "admin@example.test")
	second := h.signIn(t, "second@example.test")
	signedOut := h.signInToken(t, "admin@example.test")
	if response, body := h.do(t, http.MethodDelete, "/api/session", withSession(signedOut)); response.StatusCode != http.StatusNoContent {
		t.Fatalf("sign out = %d %s, want 204", response.StatusCode, body)
	}

	leakID := h.importMail(t, admin, leakMail(), leakFileName+".eml")
	secondMail := mail("imported by the second administrator")
	secondID := h.importMail(t, second, secondMail, "second.eml")
	h.waitUntilFound(t, admin, leakSubject)
	started := h.startExport(t, admin, leakID)

	// Each route is named by its pattern, because export IDs are random.
	routes := []struct{ pattern, method, path, body string }{
		{"POST /api/exports", http.MethodPost, "/api/exports", exportBody(leakID)},
		{"GET /api/exports/{id}", http.MethodGet, "/api/exports/" + started.ID, ""},
		{"GET /api/exports/{id}/file", http.MethodGet, started.FileAddress, ""},
		{"GET /api/messages/ids", http.MethodGet, "/api/messages/ids", ""},
		{"POST /api/search/ids", http.MethodPost, "/api/search/ids", idsBody(t, map[string]any{"words": leakSubject})},
	}
	send := func(t *testing.T, method, path, body string, change func(*http.Request)) (*http.Response, string) {
		t.Helper()
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		return h.send(t, method, path, reader, change)
	}

	// With a valid session, each request but the file's, which can be taken
	// only once, gets through, so the denials below are about the session.
	for _, route := range routes {
		if route.path == started.FileAddress {
			continue
		}
		t.Run("with a session "+route.pattern, func(t *testing.T) {
			response, body := send(t, route.method, route.path, route.body, admin)
			if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated {
				t.Fatalf("status = %d %s, want 200 or 201", response.StatusCode, body)
			}
			if strings.HasSuffix(route.path, "/ids") && !strings.Contains(body, `"id":`+strconv.FormatInt(leakID, 10)+`,`) {
				t.Errorf("the answer lacks message %d: %s", leakID, body)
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
	// A browser that saved the answer to a navigation would save a redirect's
	// sign-in page as the export, so a navigation gets the 401 too.
	asks := []struct {
		name   string
		change func(*http.Request)
	}{
		{"fetched", unchanged},
		{"opened as a page or a download", both(
			withHeader("Sec-Fetch-Site", "same-origin"), withHeader("Sec-Fetch-Mode", "navigate"),
			withHeader("Sec-Fetch-Dest", "document"), withHeader("Referer", h.server.URL+"/"),
		)},
		{"in a frame", both(withHeader("Sec-Fetch-Mode", "navigate"), withHeader("Sec-Fetch-Dest", "iframe"))},
	}
	for _, route := range routes {
		for _, session := range sessions {
			for _, ask := range asks {
				t.Run(route.pattern+"/"+session.name+"/"+ask.name, func(t *testing.T) {
					response, body := send(t, route.method, route.path, route.body, both(session.change, ask.change))
					assertClosed(t, response, body, http.StatusUnauthorized, "no_session")
				})
			}
		}
	}

	// Another site's form is refused before the session is read, so it gets
	// 403 with or without one.
	logBefore := h.log.String()
	forgeries := []struct {
		name   string
		change func(*http.Request)
	}{
		{"Sec-Fetch-Site cross-site", withHeader("Sec-Fetch-Site", "cross-site")},
		{"Sec-Fetch-Site same-site", withHeader("Sec-Fetch-Site", "same-site")},
		{"Origin of another site", withHeader("Origin", "http://elsewhere.test")},
		{"both", both(withHeader("Sec-Fetch-Site", "cross-site"), withHeader("Origin", "http://elsewhere.test"))},
	}
	for _, route := range routes {
		if route.method != http.MethodPost {
			continue
		}
		for _, forgery := range forgeries {
			for _, session := range []struct {
				name   string
				change func(*http.Request)
			}{{"no session", unchanged}, {"with a session", admin}} {
				t.Run(route.pattern+"/"+forgery.name+"/"+session.name, func(t *testing.T) {
					response, body := send(t, route.method, route.path, route.body, both(session.change, forgery.change))
					assertClosed(t, response, body, http.StatusForbidden, "cross_origin")
				})
			}
		}
	}
	if lines := requestLines(h.log.String(), logBefore); len(lines) > 0 {
		t.Errorf("the forged requests logged %q", lines)
	}

	// Each administrator exports the message the other imported. The second
	// can follow the first's export, but its file goes only to the session
	// that started it.
	ofSecond := h.startExport(t, admin, secondID)
	ofAdmin := h.startExport(t, second, leakID)
	response, body := h.do(t, http.MethodGet, "/api/exports/"+ofSecond.ID, second)
	if response.StatusCode != http.StatusOK || !strings.Contains(body, `"id":"`+ofSecond.ID+`"`) {
		t.Fatalf("the second administrator reads the first's export = %d %s, want 200 with its record", response.StatusCode, body)
	}
	response, body = h.do(t, http.MethodGet, ofSecond.FileAddress, second)
	assertClosed(t, response, body, http.StatusNotFound, "not_found")

	// The refusals took no file, so each starting session still gets its own.
	for _, export := range []struct {
		name    string
		session func(*http.Request)
		started exportView
		content []byte
	}{
		{"the first administrator's export of the second's message", admin, ofSecond, secondMail},
		{"the second administrator's export of the first's message", second, ofAdmin, leakMail()},
		{"the export the denied requests named", admin, started, leakMail()},
	} {
		t.Run(export.name, func(t *testing.T) {
			response, body := h.do(t, http.MethodGet, export.started.FileAddress, export.session)
			if response.StatusCode != http.StatusOK {
				t.Fatalf("status = %d %s, want 200", response.StatusCode, body)
			}
			assertOne(t, response, "Content-Security-Policy", globalPolicy)
			result := exporttest.Check(t, []byte(body))
			if len(result.Messages) != 1 || !bytes.Equal(result.Messages[0], export.content) {
				t.Errorf("the file holds %d messages, want exactly the exported one", len(result.Messages))
			}
		})
	}
}
