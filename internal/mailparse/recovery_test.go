package mailparse

import (
	"strings"
	"testing"
)

func TestRecoverableParts(t *testing.T) {
	const named = "Content-Type: ; name=event.bin\r\nContent-Disposition: attachment; filename=event.bin\r\nContent-Transfer-Encoding: base64\r\n\r\n"
	const html = "Content-Type: text/html; charset=utf-8; boundary=unused\r\n\r\n"
	message := func(parts ...string) []byte {
		return crlf("From: a@example.test", "Content-Type: multipart/mixed; boundary=b", "", "--b", strings.Join(parts, "\r\n--b\r\n"), "--b--", "")
	}
	raw := message("\r\n", html+"Hello", named+"YWJj")
	m, _ := ReadView(raw, false)
	if len(m.Problems) != 0 || m.HTML == nil || m.HTML.Position != "2" || m.HTML.Content != "Hello" || len(m.Attachments) != 1 {
		t.Fatalf("unexpected recovery %s", describe(m))
	}
	a, b, ok := AttachmentContent(raw, "3", false)
	if !ok || a.Name == nil || *a.Name != "event.bin" || a.DeclaredType != "" || string(b) != "abc" {
		t.Fatalf("download %v %q", a, b)
	}
	if _, _, ok := AttachmentContent(raw, "1", false); ok {
		t.Error("empty slot downloadable")
	}
	for _, bad := range []string{html + "--unused\r\nx", html, named + "!!!", "\r\n ", "Content-Type: ; name=x\r\n\r\nx", "Content-Type: multipart/mixed\r\n\r\nx"} {
		if got := Read(message(bad), false); len(got.Problems) == 0 {
			t.Errorf("lost warning for %q", bad)
		}
	}
	m = Read(message(html+"Hello", "Content-Type: application/pdf\r\n\r\n", "\r\nx"), false)
	if len(m.Attachments) != 2 || len(m.Problems) != 1 || m.Problems[0].Position != "3" {
		t.Errorf("mixed %s", describe(m))
	}
}
