package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

const smtpArchived = "250 2.0.0 Archived"

// startSMTPServer starts a server with an SMTP port and returns the port's
// address.
func startSMTPServer(t *testing.T, dataDir string) (*serverProcess, string) {
	t.Helper()
	server := startServerWith(t, serverOpts{dataDir: dataDir, args: []string{"--smtp-listen", "127.0.0.1:0"}})
	lines := server.logLines("smtp listening")
	if len(lines) != 1 {
		t.Fatalf("the log has %d \"smtp listening\" lines once the server listens, want 1:\n%s", len(lines), server.stderr())
	}
	if lines[0]["level"] != "INFO" || lines[0]["certificate"] != "temporary" {
		t.Errorf("the server logged %v, want INFO with a temporary certificate", lines[0])
	}
	return server, fmt.Sprint(lines[0]["addr"])
}

type smtpSourceAnswer struct {
	ID             int64    `json:"id"`
	Address        string   `json:"address"`
	Networks       []string `json:"networks"`
	Archived       int      `json:"archived"`
	LastDeliveryAt *string  `json:"last_delivery_at"`
}

func (p *serverProcess) smtpSource(token, method, path, body string, status int) smtpSourceAnswer {
	p.t.Helper()
	response, answer := p.request(method, path, body, token)
	if response.StatusCode != status {
		p.t.Fatalf("%s %s = %d %s, want %d", method, path, response.StatusCode, answer, status)
	}
	var source smtpSourceAnswer
	if err := json.Unmarshal([]byte(answer), &source); err != nil {
		p.t.Fatalf("the source isn't JSON: %q: %v", answer, err)
	}
	return source
}

// A mail server delivers over the real port, and the download has exactly the
// bytes it sent. The source and its address survive a restart, and a repeated
// delivery adds nothing.
func TestDeliverOverSMTP(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server, smtpAddr := startSMTPServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	source := server.smtpSource(token, http.MethodPost, "/api/sources/smtp",
		`{"name":"Office Postfix","networks":["127.0.0.1"]}`, http.StatusCreated)
	elsewhere := server.smtpSource(token, http.MethodPost, "/api/sources/smtp",
		`{"name":"Elsewhere","networks":["192.0.2.1"]}`, http.StatusCreated)

	content := []byte("From: sender@example.test\r\nSubject: B\xfcro\r\n\r\n" +
		".\r\n..\r\n.hidden\r\n" + // Dots at line starts, also alone on a line.
		"bare\nline\n.\nfeeds\rand returns\r\n" +
		"8-bit \xe4\xf6\xfc \x00\xff\r\n" +
		strings.Repeat("long ", 2_000) + "\r\n.\n\r\r\n")
	const sender = "bounce-private@example.test"
	recipients := []string{
		testutil.SMTPAddress(strings.ToUpper(source.Address)),
		testutil.SMTPAddress(elsewhere.Address),
		"unknown@example.test",
	}

	replies := testutil.DeliverSMTP(t, smtpAddr, sender, recipients, content)

	const refused = "451 4.7.1 Address not accepted. Try again later."
	want := testutil.SMTPReplies{
		Greeting:   "220 mailarkiv ESMTP",
		StartTLS:   "220 2.0.0 Ready to start TLS",
		Mail:       "250 2.1.0 OK",
		Recipients: []string{"250 2.1.5 OK", refused, refused},
		Data:       "354 End data with <CR><LF>.<CR><LF>",
		Message:    smtpArchived,
	}
	if !reflect.DeepEqual(replies, want) {
		t.Fatalf("the replies are %+v, want %+v", replies, want)
	}
	message := server.assertListedOnce(token, content, 1)
	assertDownload := func(server *serverProcess, token string) {
		t.Helper()
		response, original := server.request(http.MethodGet, fmt.Sprintf("/api/messages/%d/original", message.ID), "", token)
		if response.StatusCode != http.StatusOK || original != string(content) {
			t.Errorf("the download = %d %q, want exactly what was sent", response.StatusCode, original)
		}
	}
	assertDownload(server, token)
	_, history := server.request(http.MethodGet, fmt.Sprintf("/api/messages/%d", message.ID), "", token)
	for _, part := range []string{`"source_type":"smtp_delivery"`, `"name":"Office Postfix"`, `"envelope_sender":"` + sender + `"`} {
		if !strings.Contains(history, part) {
			t.Errorf("the history %s doesn't hold %s", history, part)
		}
	}
	path := "/api/sources/smtp/" + strconv.FormatInt(source.ID, 10)
	before := server.smtpSource(token, http.MethodGet, path, "", http.StatusOK)
	if before.Archived != 1 || before.LastDeliveryAt == nil {
		t.Errorf("the source shows %+v, want one message and its time", before)
	}
	stopServer(t, server)

	again, smtpAddr := startSMTPServer(t, dataDir)
	token = signInOverHTTP(t, again.baseURL, adminAddress)
	if got := testutil.DeliverSMTP(t, smtpAddr, "", recipients[:1], content).Message; got != smtpArchived {
		t.Errorf("the repeated delivery got %q, want %q", got, smtpArchived)
	}
	again.assertListedOnce(token, content, 1)
	assertDownload(again, token)
	after := again.smtpSource(token, http.MethodGet, path, "", http.StatusOK)
	if after.Address != source.Address || after.Archived != 1 || after.LastDeliveryAt == nil || *after.LastDeliveryAt <= *before.LastDeliveryAt {
		t.Errorf("after the repeat the source shows %+v, want the same address, one message, and a later time than %s", after, *before.LastDeliveryAt)
	}
	stopServer(t, again)

	for _, log := range []string{server.stderr(), again.stderr()} {
		for _, private := range []string{source.Address, strings.ToUpper(source.Address), elsewhere.Address, sender, "hidden"} {
			if strings.Contains(log, private) {
				t.Errorf("the log holds %q:\n%s", private, log)
			}
		}
	}
}
