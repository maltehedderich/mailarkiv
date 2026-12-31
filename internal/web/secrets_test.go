package web

import (
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
)

// encodedForms returns marker and the ways an encoder could have written it:
// lowercase and uppercase hex, and standard and URL-safe base64 at each of
// the three byte offsets a longer encoded value could hold it at.
func encodedForms(marker string) []string {
	hexForm := hex.EncodeToString([]byte(marker))
	forms := []string{marker, hexForm, strings.ToUpper(hexForm)}
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
		for offset := range 3 {
			encoded := encoding.EncodeToString(append(make([]byte, offset), marker...))
			// The first group of four holds bytes from before the marker,
			// and the last group bytes from after it.
			start := 0
			if offset > 0 {
				start = 4
			}
			forms = append(forms, encoded[start:len(encoded)-4])
		}
	}
	return forms
}

// No answer carries a mailbox password, or a token, code, or client secret of a
// sign-in at Google. Every source route gets a request that sends the marker
// password where the route takes one, and each answer's body and headers are
// searched for it, as are the answers that show collected mail, the session,
// and the status.
func TestSourceResponsesHaveNoPassword(t *testing.T) {
	t.Parallel()
	double := newMailbox(t)
	if err := double.AddFolder("Archiv"); err != nil {
		t.Fatal(err)
	}
	if _, err := double.AddMessage("INBOX", mail("collected for the secrets test"), testNow); err != nil {
		t.Fatal(err)
	}
	google := newGoogleMailbox(t)
	roots := trusting(t, double)
	roots.AppendCertsFromPEM(google.mail.CAPEM())
	h := newHarnessWith(t, routes(), harnessOptions{key: true, roots: roots, google: google.provider(t), start: true})
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")

	assertNoPassword := func(t *testing.T, label string, response *http.Response, body string) {
		t.Helper()
		if response.StatusCode >= 300 {
			t.Fatalf("%s = %d %s, want success, so the answer shows a source", label, response.StatusCode, body)
		}
		var headers strings.Builder
		if err := response.Header.Write(&headers); err != nil {
			t.Fatal(err)
		}
		for _, secret := range append(google.signIn.Secrets(), mailboxPassword) {
			for _, form := range encodedForms(secret) {
				if strings.Contains(body, form) || strings.Contains(headers.String(), form) {
					t.Errorf("%s answers with %q, a form of a secret", label, form)
				}
			}
		}
	}

	// Each source route's request, in an order where each answers with
	// success: the add first, so the others have a source, and the removal
	// last. then waits for what the request started. A new route must add a
	// step here, or the test fails.
	check := sourceBody(t, double)
	delete(check, "name")
	delete(check, "folders")
	// localhost names the same double, and isn't a duplicate of 127.0.0.1.
	check["host"] = "localhost"
	var id int64
	waiting := func(t *testing.T) { h.waitUntilWaiting(t, session, id) }
	marker := quote(mailboxPassword)
	// Google's page and the sign-in that comes back from it, from the answers.
	var page, signInID string
	keep := func(field string, value *string) func(*testing.T, string) {
		return func(t *testing.T, body string) { *value = stringField(t, body, field) }
	}
	steps := []struct {
		pattern string
		body    string
		then    func(t *testing.T)
		// bodyNow replaces body with one from an earlier answer.
		bodyNow func() string
		read    func(t *testing.T, body string)
	}{
		{pattern: "POST /api/sources", body: string(encode(t, sourceBody(t, double))), then: waiting},
		{pattern: "POST /api/sources/check", body: string(encode(t, check))},
		{pattern: "POST /api/sources/google/client", body: oauthClientBody},
		{pattern: "GET /api/sources/google"},
		{pattern: "POST /api/sources/google/sign-in", body: `{}`, read: keep("url", &page)},
		{pattern: "POST /api/sources/google/finish", bodyNow: func() string { return google.finishBody(t, page) }, read: keep("sign_in_id", &signInID)},
		{pattern: "POST /api/sources/google", bodyNow: func() string { return googleSourceBody(signInID) }},
		// The first of its kind too, so it has the ID of the mailbox.
		{pattern: "POST /api/sources/smtp", body: smtpSourceBody},
		{pattern: "GET /api/sources/smtp/{id}"},
		{pattern: "PATCH /api/sources/smtp/{id}", body: smtpSourceBody},
		{pattern: "POST /api/sources/smtp/{id}/replace-address"},
		{pattern: "DELETE /api/sources/smtp/{id}"},
		{pattern: "GET /api/sources"},
		{pattern: "GET /api/sources/{id}"},
		{pattern: "POST /api/sources/{id}/check", body: `{"password":` + marker + `}`},
		// Saves the marker password, which signs in and syncs.
		{pattern: "PATCH /api/sources/{id}", body: `{"name":"Anna","password":` + marker + `}`, then: waiting},
		{pattern: "POST /api/sources/{id}/pause"},
		{pattern: "POST /api/sources/{id}/resume", then: waiting},
		{pattern: "POST /api/sources/{id}/sync", then: waiting},
		{pattern: "DELETE /api/sources/{id}"},
	}

	byPattern := map[string]route{}
	for _, r := range routes() {
		if strings.HasPrefix(r.path, "/api/sources") {
			byPattern[r.pattern()] = r
		}
	}
	covered := map[string]bool{}
	for _, step := range steps {
		covered[step.pattern] = true
	}
	for pattern := range byPattern {
		if !covered[pattern] {
			t.Errorf("%s has no step, so its answer isn't searched", pattern)
		}
	}

	for _, step := range steps {
		r, ok := byPattern[step.pattern]
		if !ok {
			t.Fatalf("the step %s names no route", step.pattern)
		}
		if step.bodyNow != nil {
			step.body = step.bodyNow()
		}
		response, body := h.send(t, r.method, concretePath(r.path, id), strings.NewReader(step.body), fromBrowser(session))
		assertNoPassword(t, step.pattern, response, body)
		if step.read != nil {
			step.read(t, body)
		}
		if id == 0 {
			id = createdID(t, body)
		}
		if step.then != nil {
			step.then(t)
		}
	}

	for _, path := range []string{"/api/status", "/api/session", "/api/messages"} {
		t.Run(path, func(t *testing.T) {
			response, body := h.do(t, http.MethodGet, path, session)
			assertNoPassword(t, path, response, body)
		})
	}

	// The list shows the collected message, so its answer had a source to
	// leak.
	response, body := h.do(t, http.MethodGet, "/api/messages", session)
	if !strings.Contains(body, `"source_type":"imap_collection"`) {
		t.Errorf("GET /api/messages = %d %s, want a collected message", response.StatusCode, body)
	}
}
