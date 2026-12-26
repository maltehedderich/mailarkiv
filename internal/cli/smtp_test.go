package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

const smtpArchived = "250 2.0.0 Archived"

// startSMTPServer starts a server with an SMTP port and returns the port's
// address.
func startSMTPServer(t *testing.T, dataDir string) (*serverProcess, string) {
	t.Helper()
	return startSMTPServerWith(t, serverOpts{dataDir: dataDir}, "temporary")
}

// startSMTPServerWith is startServerWith plus an SMTP port. certificate is
// what the log must say about it.
func startSMTPServerWith(t *testing.T, opts serverOpts, certificate string) (*serverProcess, string) {
	t.Helper()
	opts.args = append([]string{"--smtp-listen", "127.0.0.1:0"}, opts.args...)
	server := startServerWith(t, opts)
	return server, smtpAddress(t, server, certificate)
}

func smtpAddress(t *testing.T, server *serverProcess, certificate string) string {
	t.Helper()
	lines := server.logLines("smtp listening")
	if len(lines) != 1 {
		t.Fatalf("the log has %d \"smtp listening\" lines once the server listens, want 1:\n%s", len(lines), server.stderr())
	}
	if lines[0]["level"] != "INFO" || lines[0]["certificate"] != certificate {
		t.Errorf("the server logged %v, want INFO with the certificate %q", lines[0], certificate)
	}
	return fmt.Sprint(lines[0]["addr"])
}

// addSMTPSource adds a source that this host may deliver to.
func (p *serverProcess) addSMTPSource(token, name string) smtpSourceAnswer {
	p.t.Helper()
	return p.smtpSource(token, http.MethodPost, "/api/sources/smtp",
		fmt.Sprintf(`{"name":%q,"networks":["127.0.0.1"]}`, name), http.StatusCreated)
}

// assertDelivered checks that the list holds exactly these messages, each with
// one entry for each source, and that every source counts all of them.
func (p *serverProcess) assertDelivered(token string, sources []smtpSourceAnswer, messages ...[]byte) {
	p.t.Helper()
	items, total := p.messages(token)
	var got, want []string
	for _, item := range items {
		got = append(got, item.ContentHash)
		if item.ObservationCount != len(sources) {
			p.t.Errorf("message %d has %d entries, want one for each of %d sources", item.ID, item.ObservationCount, len(sources))
		}
	}
	for _, message := range messages {
		want = append(want, testutil.SHA256Hex(message))
	}
	slices.Sort(got)
	slices.Sort(want)
	if total != len(messages) || !slices.Equal(got, want) {
		p.t.Errorf("the list holds %v with total %d, want %v", got, total, want)
	}
	for _, source := range sources {
		read := p.smtpSource(token, http.MethodGet, fmt.Sprintf("/api/sources/smtp/%d", source.ID), "", http.StatusOK)
		if read.Archived != len(messages) {
			p.t.Errorf("source %d counts %d messages, want %d", source.ID, read.Archived, len(messages))
		}
	}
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

// A storage failure gets the sender a temporary refusal that says nothing
// about the server, and the log says what failed. Nothing is stored that the
// list would show.
func TestDeliverStorageFailures(t *testing.T) {
	const (
		full      = "452 4.3.1 Not enough storage. Try again later."
		notStored = "451 4.3.0 The message wasn't stored. Try again later."
	)
	for _, tt := range []struct{ fault, reply, category string }{
		{"temp-create=ENOSPC", full, "storage_full"},
		{"temp-write=ENOSPC", full, "storage_full"},
		{"temp-fsync=ENOSPC", full, "storage_full"},
		{"temp-create=EACCES", notStored, "storage_write_failed"},
		{"temp-write=EACCES", notStored, "storage_write_failed"},
		{"temp-fsync=EACCES", notStored, "storage_write_failed"},
		{"rename=EACCES", notStored, "storage_write_failed"},
		{"dir-fsync=EIO", notStored, "storage_write_failed"},
		{"commit=EIO", notStored, "catalog_write_failed"},
		{"row-read=EIO", notStored, "catalog_write_failed"},
	} {
		t.Run(tt.fault, func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			createAdmin(t, dataDir)
			server, addr := startSMTPServerWith(t, serverOpts{dataDir: dataDir, faults: tt.fault}, "temporary")
			token := signInOverHTTP(t, server.baseURL, adminAddress)
			source := server.addSMTPSource(token, "Postfix")

			replies := testutil.DeliverSMTP(t, addr, "", []string{testutil.SMTPAddress(source.Address)}, faultMail(tt.fault))

			if replies.Message != tt.reply {
				t.Errorf("the reply is %q, want %q", replies.Message, tt.reply)
			}
			server.assertDelivered(token, []smtpSourceAnswer{source})
			assertNoTempFiles(t, dataDir)
			status := server.status(token)
			want := []refusedEntry{{Reason: tt.category, SourceID: &source.ID, Count: 1}}
			if !reflect.DeepEqual(status.SMTP.Refused, want) {
				t.Errorf("the status lists %+v, want one %s for source %d", status.SMTP.Refused, tt.category, source.ID)
			}
			server.assertProblemCount(token, status)
			stopServer(t, server)
			failed := server.logLines("delivery not stored")
			if len(failed) != 1 || failed[0]["level"] != "ERROR" || failed[0]["category"] != tt.category || failed[0]["error"] == nil {
				t.Errorf("the log has %v, want the failure once at ERROR as %s with its cause", failed, tt.category)
			}
			if refused := server.logLines("delivery refused"); len(refused) != 0 {
				t.Errorf("the log also has %v", refused)
			}
		})
	}
}

// While the disk is full, the sender keeps every message. Once there is space,
// all of them arrive.
func TestDeliverAfterAFullDisk(t *testing.T) {
	const messages = 20
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server, addr := startSMTPServerWith(t, serverOpts{dataDir: dataDir, faults: "temp-write=ENOSPC"}, "temporary")
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	source := server.addSMTPSource(token, "Postfix")
	recipients := []string{testutil.SMTPAddress(source.Address)}
	var queue [][]byte
	for i := range messages {
		queue = append(queue, faultMail(fmt.Sprintf("Message %d of a full disk", i+1)))
	}
	deliverAll := func(addr, want string) {
		t.Helper()
		for i, message := range queue {
			if got := testutil.DeliverSMTP(t, addr, "", recipients, message).Message; got != want {
				t.Errorf("message %d got %q, want %q", i+1, got, want)
			}
		}
	}

	deliverAll(addr, "452 4.3.1 Not enough storage. Try again later.")
	server.assertDelivered(token, []smtpSourceAnswer{source})
	stopServer(t, server)

	next, addr := startSMTPServer(t, dataDir)
	deliverAll(addr, smtpArchived)
	next.assertDelivered(token, []smtpSourceAnswer{source}, queue...)
}

// Stopping gives a delivery 5 seconds. One that stalls is cut and left with
// its sender, and one that finishes is confirmed and stored. A connection
// without a delivery is told at once.
func TestShutdownDuringDelivery(t *testing.T) {
	const shuttingDown = "421 4.3.2 Shutting down. Try again later."
	for _, stalls := range []bool{true, false} {
		t.Run(fmt.Sprintf("stalled %t", stalls), func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			createAdmin(t, dataDir)
			server, addr := startSMTPServer(t, dataDir)
			token := signInOverHTTP(t, server.baseURL, adminAddress)
			source := server.addSMTPSource(token, "Postfix")
			content := append(crashFile("shutdown"), "\r\n"...)
			const sentFirst = 8 << 10 // Past the 4 KiB capture reads first.
			idle := testutil.OpenSMTP(t, addr)
			delivery := testutil.OpenSMTPDelivery(t, addr, "", testutil.SMTPAddress(source.Address))
			if err := delivery.Send(content[:sentFirst]); err != nil {
				t.Fatal(err)
			}
			waitForTempFile(t, dataDir)

			started := time.Now()
			if err := server.signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			if reply, err := idle.Reply(); reply != shuttingDown {
				t.Errorf("the idle connection got %q, %v; want %q", reply, err, shuttingDown)
			}
			var want [][]byte
			if stalls {
				if reply, err := delivery.Reply(); err == nil {
					t.Errorf("the stalled delivery got %q, want no reply", reply)
				}
			} else {
				if err := delivery.SendMessage(content[sentFirst:]); err != nil {
					t.Fatal(err)
				}
				if reply, err := delivery.Reply(); reply != smtpArchived {
					t.Errorf("the finished delivery got %q, %v; want %q", reply, err, smtpArchived)
				}
				if reply, err := delivery.Reply(); reply != shuttingDown {
					t.Errorf("after its message the connection got %q, %v; want %q", reply, err, shuttingDown)
				}
				want = append(want, content)
			}
			select {
			case <-server.scanned:
			case <-time.After(processTimeout):
				t.Fatalf("the server didn't exit within %s:\n%s", processTimeout, server.stderr())
			}
			if code := server.wait(); code != 0 {
				t.Errorf("exit code = %d, want 0:\n%s", code, server.stderr())
			}
			if elapsed := time.Since(started); elapsed > shutdownLimit {
				t.Errorf("the server took %s to exit, want at most %s", elapsed, shutdownLimit)
			}
			// Nobody is at fault.
			if refused := server.logLines("delivery refused"); len(refused) != 0 {
				t.Errorf("the log has %v, want no refusal", refused)
			}
			assertNoTempFiles(t, dataDir)
			if blobs := blobFiles(t, dataDir); len(blobs) != len(want) {
				t.Errorf("blobs/ holds %v, want %d files", blobs, len(want))
			}
			startServer(t, dataDir).assertDelivered(token, []smtpSourceAnswer{source}, want...)
		})
	}
}

// The operator's certificate reaches the sender, and a renewed one needs no
// restart.
func TestDeliverWithTheOperatorsCertificate(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	certPath, keyPath := filepath.Join(dataDir, "smtp-cert.pem"), filepath.Join(dataDir, "smtp-key.pem")
	notBefore, notAfter := time.Now(), time.Now().AddDate(0, 0, 90)
	first := testutil.WriteCertificate(t, certPath, keyPath, notBefore, notAfter)
	server, addr := startSMTPServerWith(t, serverOpts{
		dataDir: dataDir, args: []string{"--smtp-cert", certPath, "--smtp-key", keyPath},
	}, "files")
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	server.addSMTPSource(token, "Postfix")

	if got := testutil.OpenSMTP(t, addr).Certificate(); !got.Equal(first) {
		t.Error("the server shows another certificate than the operator's")
	}
	second := testutil.WriteCertificate(t, certPath, keyPath, notBefore, notAfter)
	// Two writes in a test can fall within one tick of the file system's clock.
	for _, path := range []string{certPath, keyPath} {
		renewed := time.Now().Add(time.Minute)
		if err := os.Chtimes(path, renewed, renewed); err != nil {
			t.Fatal(err)
		}
	}
	if got := testutil.OpenSMTP(t, addr).Certificate(); !got.Equal(second) {
		t.Error("the server doesn't show the renewed certificate")
	}
}
