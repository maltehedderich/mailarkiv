package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
)

const setupCode = "setup-code-marker-x7"

// setupBody is the body of POST /api/setup.
func setupBody(code, email, password string) string {
	return `{"code":` + quote(code) + `,"email":` + quote(email) + `,"password":` + quote(password) + `}`
}

func (h *harness) setUp(t *testing.T, body string, change func(*http.Request)) (*http.Response, string) {
	t.Helper()
	return h.send(t, http.MethodPost, "/api/setup", strings.NewReader(body), change)
}

func (h *harness) accountCount(t *testing.T) int {
	t.Helper()
	var count int
	if err := h.db.Reader.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM account").Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// Contract: on an archive without an account, GET /api/session says that setup
// is open, and setup answers 204 with the session. After that, setup refuses
// and nothing mentions it.
func TestSetUp(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{setup: true})
	response, body := h.do(t, http.MethodGet, "/api/session", nil)
	assertJSONResponse(t, response, body, http.StatusUnauthorized, `{"error":"no_session","setup":"open"}`)
	// Only this address says so.
	response, body = h.do(t, http.MethodGet, "/api/messages", nil)
	assertJSONResponse(t, response, body, http.StatusUnauthorized, noSession)

	response, body = h.setUp(t, `{"email":"Admin@example.test","password":"correct horse battery"}`, nil)
	if response.StatusCode != http.StatusNoContent || body != "" {
		t.Fatalf("POST /api/setup = %d %q, want 204 without a body", response.StatusCode, body)
	}
	match := sessionCookie.FindStringSubmatch(response.Header.Get("Set-Cookie"))
	if match == nil {
		t.Fatalf("Set-Cookie = %q", response.Header.Get("Set-Cookie"))
	}
	response, body = h.do(t, http.MethodGet, "/api/messages", withSession(match[1]))
	if response.StatusCode != http.StatusOK {
		t.Errorf("GET /api/messages with setup's session = %d %s, want 200", response.StatusCode, body)
	}
	h.signIn(t, "admin@example.test")

	response, body = h.do(t, http.MethodGet, "/api/session", nil)
	assertJSONResponse(t, response, body, http.StatusUnauthorized, noSession)
	response, body = h.setUp(t, setupBody("", "second@example.test", goodPassword), nil)
	assertJSONResponse(t, response, body, http.StatusForbidden, `{"error":"setup_closed"}`)
	if cookie := response.Header.Get("Set-Cookie"); cookie != "" {
		t.Errorf("the refusal sets the cookie %q", cookie)
	}
	if n := h.accountCount(t); n != 1 {
		t.Errorf("%d accounts, want 1", n)
	}
}

// Mail can be in an archive before its first account, because the import
// command needs none. Whoever comes first mustn't get it.
func TestSetupIsClosedOnAnArchiveWithMail(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{setup: true})
	h.storeArchiveEntry(t, mail("already here"),
		archive.ArchiveImportMeta{SourceLabel: "Old server", ArchiveName: "export.zip", EntryPath: "1.eml"})

	response, body := h.do(t, http.MethodGet, "/api/session", nil)
	assertJSONResponse(t, response, body, http.StatusUnauthorized, noSession)
	response, body = h.setUp(t, setupBody("", "admin@example.test", goodPassword), nil)
	assertJSONResponse(t, response, body, http.StatusForbidden, `{"error":"setup_closed"}`)
	if n := h.accountCount(t); n != 0 {
		t.Errorf("%d accounts, want none", n)
	}
}

// Contract: a refused request names its fields, and creates nothing.
func TestSetUpRefusesInvalidFields(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{setup: true})
	valid := setupBody("", "admin@example.test", goodPassword)
	for _, tt := range []struct {
		name, body, fields string
	}{
		{"address", setupBody("", "admin", goodPassword), `["email"]`},
		{"password", setupBody("", "admin@example.test", "eleven char"), `["password"]`},
		{"both", setupBody("", "", ""), `["email","password"]`},
		{"missing", `{}`, `["email","password"]`},
		{"wrong types", `{"email":1,"password":["correct horse battery"]}`, `["email","password"]`},
		{"not UTF-8", `{"email":"admin@example.test","password":"correct horse ` + "\xff" + `"}`, `["password"]`},
		{"an unknown field", `{"name":"x","email":"admin@example.test","password":"correct horse battery"}`, `[]`},
		{"not JSON", "email=admin", `[]`},
		{"over 64 KiB", valid + strings.Repeat(" ", 64<<10), `[]`},
	} {
		response, body := h.setUp(t, tt.body, nil)
		t.Run(tt.name, func(t *testing.T) {
			assertJSONResponse(t, response, body, http.StatusBadRequest, `{"error":"invalid_fields","fields":`+tt.fields+`}`)
		})
	}
	if n := h.accountCount(t); n != 0 {
		t.Errorf("%d accounts, want none", n)
	}
}

// Contract: with a code, GET /api/session asks for it, a wrong or missing one
// answers 401, and ten of them block setup. No answer or log line has the code.
func TestSetUpWithACode(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{setup: true, setupCode: setupCode})
	var answers strings.Builder
	setUp := func(t *testing.T, code string) (*http.Response, string) {
		t.Helper()
		response, body := h.setUp(t, setupBody(code, "admin@example.test", goodPassword), nil)
		if err := response.Header.Write(&answers); err != nil {
			t.Fatal(err)
		}
		answers.WriteString(body)
		return response, body
	}

	response, body := h.do(t, http.MethodGet, "/api/session", nil)
	assertJSONResponse(t, response, body, http.StatusUnauthorized, `{"error":"no_session","setup":"code_required"}`)
	response, body = h.setUp(t, `{"email":"admin@example.test","password":"correct horse battery"}`, nil)
	assertJSONResponse(t, response, body, http.StatusUnauthorized, `{"error":"invalid_code"}`)
	for range 9 {
		response, body = setUp(t, "wrong-marker-q4")
		assertJSONResponse(t, response, body, http.StatusUnauthorized, `{"error":"invalid_code"}`)
	}
	response, body = setUp(t, setupCode)
	assertJSONResponse(t, response, body, http.StatusTooManyRequests, `{"error":"setup_blocked"}`)
	if n := h.accountCount(t); n != 0 {
		t.Fatalf("%d accounts, want none", n)
	}

	h.clock.Advance(15 * time.Minute)
	if response, body = setUp(t, setupCode); response.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /api/setup after the block = %d %s, want 204", response.StatusCode, body)
	}
	for _, code := range []string{setupCode, "wrong-marker-q4"} {
		for _, form := range encodedForms(code) {
			if strings.Contains(answers.String(), form) || strings.Contains(h.log.String(), form) {
				t.Errorf("an answer or the log has %q, a form of a code", form)
			}
		}
	}
}

// Another site mustn't create the account from the operator's browser.
func TestSetUpRefusesAnotherSite(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{setup: true})
	response, body := h.setUp(t, setupBody("", "admin@example.test", goodPassword), withHeader("Sec-Fetch-Site", "cross-site"))
	assertJSONResponse(t, response, body, http.StatusForbidden, `{"error":"cross_origin"}`)
	if n := h.accountCount(t); n != 0 {
		t.Errorf("%d accounts, want none", n)
	}
}

// The longest credentials the identity module takes fit the body limit, also
// when JSON escapes each byte.
func TestSetUpTakesTheLongestCredentials(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{setup: true, setupCode: strings.Repeat("\x02", 1000)})
	body := setupBody(strings.Repeat("\x02", 1000), strings.Repeat("\x01", 1011)+"@example.test", strings.Repeat("\x01", 4096))
	if response, read := h.setUp(t, body, nil); response.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /api/setup = %d %s, want 204", response.StatusCode, read)
	}
}
