package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/testkit/exporttest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// Built without a release version, the manifest names the build that wrote it
// as Go recorded it in the binary: a tag, a pseudo-version with the commit, or
// (devel).
func TestManifestVersion(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	id := server.importMail(token, faultMail("versioned"))
	_, address := startExport(t, server, token, []int64{id})
	result := exporttest.Check(t, fetchExport(t, server, token, address))

	if got, want := result.Manifest.MailarkivVersion, moduleVersion(t, serverBinary); got != want {
		t.Errorf("mailarkiv_version = %q, want %q, which go version -m prints", got, want)
	}
	if code := server.stop(syscall.SIGTERM); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
}

// exportBody is a POST /api/exports body for ids.
func exportBody(t *testing.T, ids []int64) string {
	t.Helper()
	body, err := json.Marshal(map[string][]int64{"message_ids": ids})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// startExport starts an export of ids and returns its ID and file address.
func startExport(t *testing.T, server *serverProcess, token string, ids []int64) (id, address string) {
	t.Helper()
	response, body := server.request(http.MethodPost, "/api/exports", exportBody(t, ids), token)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/exports = %d %s, want 201", response.StatusCode, body)
	}
	var started struct {
		Export struct {
			ID          string `json:"id"`
			FileAddress string `json:"file_address"`
		} `json:"export"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil {
		t.Fatalf("the answer isn't JSON: %q: %v", body, err)
	}
	return started.Export.ID, started.Export.FileAddress
}

// fetchExport downloads a whole export file.
func fetchExport(t *testing.T, server *serverProcess, token, address string) []byte {
	t.Helper()
	response, file := server.request(http.MethodGet, address, "", token)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d %s, want 200", address, response.StatusCode, file)
	}
	return []byte(file)
}

// moduleVersion reads the main module's version from the binary, as
// `go version -m` prints it.
func moduleVersion(t *testing.T, binary string) string {
	t.Helper()
	output, err := exec.Command("go", "version", "-m", binary).Output()
	if err != nil {
		t.Fatalf("go version -m: %v", err)
	}
	for line := range strings.SplitSeq(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[0] == "mod" && fields[1] == "github.com/maltehedderich/mailarkiv" {
			return fields[2]
		}
	}
	t.Fatalf("go version -m printed no line for the main module:\n%s", output)
	return ""
}

// exportMail is a synthetic message of just over size bytes, numbered so
// each differs.
func exportMail(n, size int) []byte {
	head := fmt.Sprintf("From: sender@example.test\r\nTo: admin@example.test\r\nSubject: export %d\r\n\r\n", n)
	line := []byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcd\r\n")
	return append([]byte(head), bytes.Repeat(line, size/len(line))...)
}

// entrySize is far larger than a socket's buffers at their start, so most of
// an entry reaches the client before the server is held inside it.
const entrySize = 1 << 20

// sendBufferLimit is the most a TCP send buffer can grow to: the third
// field of Linux's tcp_wmem, or macOS's default kern.ipc.maxsockbuf.
func sendBufferLimit(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile("/proc/sys/net/ipv4/tcp_wmem")
	if errors.Is(err, fs.ErrNotExist) {
		return 8 << 20
	}
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(data))
	if len(fields) != 3 {
		t.Fatalf("tcp_wmem = %q, want three numbers", data)
	}
	limit, err := strconv.Atoi(fields[2])
	if err != nil {
		t.Fatal(err)
	}
	return limit
}

// startCutExport imports the messages and starts an export of them. It
// returns the export's ID and file address.
func startCutExport(t *testing.T, server *serverProcess, token string, mails [][]byte) (string, string) {
	t.Helper()
	ids := make([]int64, len(mails))
	for i, content := range mails {
		ids[i] = server.importMail(token, content)
	}
	return startExport(t, server, token, ids)
}

// download reads an export's file on its own goroutine.
type download struct {
	body io.ReadCloser
	mu   sync.Mutex
	got  []byte
	err  error
	done chan struct{}
	// pause, when not nil, holds the reader until it is closed.
	pause chan struct{}
}

// startDownload requests the file and reads it as it comes. A client with
// receiveBuffer set gets a receive buffer of that size, so a pause holds the
// server after little data.
func startDownload(t *testing.T, server *serverProcess, token, address string, receiveBuffer int) *download {
	t.Helper()
	dialer := &net.Dialer{}
	if receiveBuffer > 0 {
		dialer = testutil.SmallBufferDialer(receiveBuffer)
	}
	client := &http.Client{Timeout: processTimeout, Transport: &http.Transport{DialContext: dialer.DialContext}}
	request, err := http.NewRequest(http.MethodGet, server.baseURL+address, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Cookie", "__Host-mailarkiv_session="+token)
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("the headers didn't arrive: %v", err)
	}
	t.Cleanup(func() { response.Body.Close() })
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("GET %s = %d %s, want 200", address, response.StatusCode, body)
	}
	return &download{body: response.Body, done: make(chan struct{})}
}

// run reads until the body ends. With pauseAfter above 0, it stops reading
// once it has that many bytes, until resume.
func (d *download) run(pauseAfter int) {
	if pauseAfter > 0 {
		d.pause = make(chan struct{})
	}
	go func() {
		defer close(d.done)
		chunk := make([]byte, 16<<10)
		for {
			n, err := d.body.Read(chunk)
			d.mu.Lock()
			d.got = append(d.got, chunk[:n]...)
			reached := d.pause != nil && len(d.got) >= pauseAfter
			d.mu.Unlock()
			if err != nil {
				d.mu.Lock()
				d.err = err
				d.mu.Unlock()
				return
			}
			if reached {
				<-d.pause
				d.mu.Lock()
				d.pause = nil
				d.mu.Unlock()
			}
		}
	}()
}

func (d *download) resume() { close(d.pause) }

func (d *download) bytesRead() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.got)
}

// waitForStall waits until the client has bytes and gets no more for half a
// second, because the server is held at a fault point.
func (d *download) waitForStall(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(processTimeout)
	last := -1
	for time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		got := d.bytesRead()
		if got > 0 && got == last {
			return
		}
		last = got
	}
	t.Fatalf("the download didn't stall within %s", processTimeout)
}

// cut waits for the body to end and returns what came. The body must end
// without its last chunk.
func (d *download) cut(t *testing.T) []byte {
	t.Helper()
	select {
	case <-d.done:
	case <-time.After(processTimeout):
		t.Fatalf("the body didn't end within %s", processTimeout)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if errors.Is(d.err, io.EOF) {
		t.Errorf("the body ended cleanly after %d bytes, so a browser would save a short file", len(d.got))
	}
	return d.got
}

// waitForSending waits until the export is sending and its bytes sent stay
// the same for half a second: a reader that stopped holds it.
func waitForSending(t *testing.T, server *serverProcess, token, id string) {
	t.Helper()
	deadline := time.Now().Add(processTimeout)
	last := int64(-1)
	for time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		response, body := server.request(http.MethodGet, "/api/exports/"+id, "", token)
		var record struct {
			Export struct {
				State     string `json:"state"`
				BytesSent int64  `json:"bytes_sent"`
			} `json:"export"`
		}
		if response.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &record) != nil {
			t.Fatalf("GET /api/exports/%s = %d %s", id, response.StatusCode, body)
		}
		if record.Export.State != "sending" {
			t.Fatalf("export %s is %s, want sending", id, record.Export.State)
		}
		if record.Export.BytesSent > 0 && record.Export.BytesSent == last {
			return
		}
		last = record.Export.BytesSent
	}
	t.Fatalf("export %s kept sending for %s", id, processTimeout)
}

// exportLines returns the log lines with this message for the export.
func exportLines(t *testing.T, stderr, msg, id string) []map[string]any {
	t.Helper()
	var found []map[string]any
	for _, entry := range logEntries(t, stderr) {
		if entry["msg"] == msg && entry["export_id"] == id {
			found = append(found, entry)
		}
	}
	return found
}

// assertStoppedLine checks that the export logged one end line, stopped with
// this reason.
func assertStoppedLine(t *testing.T, stderr, id, reason string) {
	t.Helper()
	ended := exportLines(t, stderr, "export ended", id)
	if len(ended) != 1 {
		t.Fatalf("%d export ended lines for %s, want 1:\n%s", len(ended), id, stderr)
	}
	if ended[0]["outcome"] != "stopped" || ended[0]["reason"] != reason {
		t.Errorf("export ended line = %v, want stopped with %s", ended[0], reason)
	}
}

// A shutdown while an export is held at any point ends it as stopped by the
// server: the client's file is cut, the end line is logged, and the process
// exits cleanly.
func TestExportHeldAtShutdown(t *testing.T) {
	for _, point := range []string{"export-mid-entry", "export-before-entry", "export-mid-manifest"} {
		t.Run(point, func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			createAdmin(t, dataDir)
			server := startServerWith(t, serverOpts{dataDir: dataDir, faults: point + "=hang"})
			token := signInOverHTTP(t, server.baseURL, adminAddress)
			id, address := startCutExport(t, server, token, [][]byte{exportMail(1, entrySize), exportMail(2, entrySize)})
			download := startDownload(t, server, token, address, 0)
			download.run(0)
			download.waitForStall(t)

			code := server.stop(syscall.SIGTERM)

			partial := download.cut(t)
			if code != 0 {
				t.Errorf("exit code = %d, want 0:\n%s", code, server.stderr())
			}
			assertStoppedLine(t, server.stderr(), id, "server_stopped")
			exporttest.CheckCut(t, partial)
		})
	}
}

// A process killed partway through an entry cuts the file and never logs
// the export's end.
func TestExportKilledMidEntry(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServerWith(t, serverOpts{dataDir: dataDir, faults: "export-mid-entry=kill"})
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	id, address := startCutExport(t, server, token, [][]byte{exportMail(1, entrySize)})
	download := startDownload(t, server, token, address, 0)
	download.run(0)

	server.waitForKill()

	exporttest.CheckCut(t, download.cut(t))
	stderr := server.stderr()
	if started := exportLines(t, stderr, "export started", id); len(started) != 1 {
		t.Errorf("%d export started lines, want 1:\n%s", len(started), stderr)
	}
	if ended := exportLines(t, stderr, "export ended", id); len(ended) != 0 {
		t.Errorf("export ended lines = %v, want none", ended)
	}
}

// A read that fails after an original passed its check stops the export,
// records the original as damaged, and cuts the file.
func TestReadFailsMidEntry(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServerWith(t, serverOpts{dataDir: dataDir, faults: "export-read=EIO"})
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	content := exportMail(1, entrySize)
	id, address := startCutExport(t, server, token, [][]byte{content})
	download := startDownload(t, server, token, address, 0)
	download.run(0)

	download.cut(t)

	response, body := server.request(http.MethodGet, "/api/exports/"+id, "", token)
	if response.StatusCode != http.StatusOK || !strings.Contains(body, `"state":"stopped"`) || !strings.Contains(body, `"reason":"read_failed"`) {
		t.Errorf("GET /api/exports/%s = %d %s, want stopped with read_failed", id, response.StatusCode, body)
	}
	failures := server.status(token).Failures
	if len(failures) != 1 || failures[0].Category != "stored_original_damaged" ||
		failures[0].ContentHash == nil || *failures[0].ContentHash != testutil.SHA256Hex(content) {
		t.Errorf("failures = %+v, want stored_original_damaged for the exported message", failures)
	}
	if code := server.stop(syscall.SIGTERM); code != 0 {
		t.Errorf("exit code = %d, want 0:\n%s", code, server.stderr())
	}
	assertStoppedLine(t, server.stderr(), id, "read_failed")
}

// A shutdown ends an export whose reader stopped reading within the grace
// period, though the request's context doesn't end: the handler's write
// fails at once instead of waiting out its 60 seconds.
func TestShutdownStopsExport(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	// Larger than what the server's send buffer can grow to, so the server
	// waits on the stopped reader.
	const size = 4 << 20
	mails := make([][]byte, sendBufferLimit(t)/size+2)
	for i := range mails {
		mails[i] = exportMail(i, size)
	}
	id, address := startCutExport(t, server, token, mails)
	download := startDownload(t, server, token, address, 8<<10)
	download.run(64 << 10)
	waitForSending(t, server, token, id)

	started := time.Now()
	code := server.stop(syscall.SIGTERM)
	elapsed := time.Since(started)
	download.resume()

	download.cut(t)
	if code != 0 {
		t.Errorf("exit code = %d, want 0:\n%s", code, server.stderr())
	}
	if elapsed > shutdownLimit {
		t.Errorf("the server took %s to exit, want at most %s", elapsed, shutdownLimit)
	}
	stderr := server.stderr()
	if strings.Contains(stderr, "requests still running after the grace period were cut off") {
		t.Errorf("the export held its request past the grace period:\n%s", stderr)
	}
	assertStoppedLine(t, stderr, id, "server_stopped")
}
