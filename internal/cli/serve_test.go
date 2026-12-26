package cli

import (
	"bytes"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// startupFailure finds the refused-start log entry that names the cause.
func startupFailure(t *testing.T, stderr string) map[string]any {
	t.Helper()
	for _, entry := range logEntries(t, stderr) {
		if entry["level"] == "ERROR" && entry["cause"] != nil {
			return entry
		}
	}
	t.Fatalf("no error entry names a cause:\n%s", stderr)
	return nil
}

func TestServeStartup(t *testing.T) {
	t.Run("creates the data directory and catalog closed to other users", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "new", "archive")
		startServer(t, dataDir)

		info, err := os.Stat(dataDir)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Errorf("data directory mode = %o, want 700", got)
		}

		info, err = os.Stat(filepath.Join(dataDir, "catalog.db"))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("catalog.db mode = %o, want 600", got)
		}

		// TestMain sets a 022 umask, so a file the binary didn't protect shows here.
		err = filepath.WalkDir(dataDir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if info.Mode().Perm()&0o077 != 0 {
				t.Errorf("%s has mode %o, open to other users", path, info.Mode().Perm())
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("bad arguments exit 2 and print usage", func(t *testing.T) {
		dataDir := t.TempDir()
		tests := []struct {
			name string
			args []string
		}{
			{"no command", nil},
			{"unknown command", []string{"explode"}},
			{"no data directory", []string{"serve"}},
			{"empty data directory", []string{"serve", "--data-dir", ""}},
			{"unknown option", []string{"serve", "--data-dir", dataDir, "--nope"}},
			{"extra argument", []string{"serve", "--data-dir", dataDir, "extra"}},
			{"an SMTP certificate without its key", []string{
				"serve", "--data-dir", dataDir, "--smtp-listen", "127.0.0.1:0", "--smtp-cert", "cert.pem"}},
			{"an SMTP key without its certificate", []string{
				"serve", "--data-dir", dataDir, "--smtp-listen", "127.0.0.1:0", "--smtp-key", "key.pem"}},
			{"an SMTP certificate and key without an SMTP address", []string{
				"serve", "--data-dir", dataDir, "--smtp-cert", "cert.pem", "--smtp-key", "key.pem"}},
			{"an SMTP certificate alone", []string{"serve", "--data-dir", dataDir, "--smtp-cert", "cert.pem"}},
			{"an SMTP key alone", []string{"serve", "--data-dir", dataDir, "--smtp-key", "key.pem"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				res := runCLI(t, cliOpts{args: tt.args})
				if res.code != 2 {
					t.Errorf("exit code = %d, want 2", res.code)
				}
				if !strings.Contains(res.stderr, "Usage:") {
					t.Errorf("stderr holds no usage text: %q", res.stderr)
				}
			})
		}
	})

	t.Run("a taken port exits 1 and the log names it", func(t *testing.T) {
		taken, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer taken.Close()

		res := runCLI(t, cliOpts{args: []string{"serve", "--data-dir", t.TempDir(), "--listen", taken.Addr().String()}})

		if res.code != 1 {
			t.Errorf("exit code = %d, want 1", res.code)
		}
		if got := startupFailure(t, res.stderr)["cause"]; got != "port" {
			t.Errorf("cause = %v, want port", got)
		}
	})

	t.Run("a taken SMTP port exits 1 and the log names it", func(t *testing.T) {
		taken, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer taken.Close()

		res := runCLI(t, cliOpts{args: []string{
			"serve", "--data-dir", t.TempDir(), "--listen", "127.0.0.1:0", "--smtp-listen", taken.Addr().String(),
		}})

		if res.code != 1 {
			t.Errorf("exit code = %d, want 1", res.code)
		}
		if got := startupFailure(t, res.stderr)["cause"]; got != "smtp_port" {
			t.Errorf("cause = %v, want smtp_port", got)
		}
		for _, entry := range logEntries(t, res.stderr) {
			if entry["msg"] == "listening" || entry["msg"] == "smtp listening" {
				t.Errorf("the server says it listens: %v", entry)
			}
		}
	})

	t.Run("an SMTP certificate that can't be used exits 1 and the log names it", func(t *testing.T) {
		dir := t.TempDir()
		cert, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
		notBefore, notAfter := time.Now(), time.Now().AddDate(0, 0, 90)
		testutil.WriteCertificate(t, cert, key, notBefore, notAfter)
		otherKey := filepath.Join(dir, "other-key.pem")
		testutil.WriteCertificate(t, filepath.Join(dir, "other-cert.pem"), otherKey, notBefore, notAfter)
		for _, tt := range []struct{ name, cert, key string }{
			{"a missing certificate", filepath.Join(dir, "none.pem"), key},
			{"a missing key", cert, filepath.Join(dir, "none.pem")},
			{"another certificate's key", cert, otherKey},
		} {
			t.Run(tt.name, func(t *testing.T) {
				res := runCLI(t, cliOpts{args: []string{
					"serve", "--data-dir", t.TempDir(), "--listen", "127.0.0.1:0",
					"--smtp-listen", "127.0.0.1:0", "--smtp-cert", tt.cert, "--smtp-key", tt.key,
				}})

				if got := startupFailure(t, res.stderr)["cause"]; res.code != 1 || got != "smtp_certificate" {
					t.Errorf("exit code = %d with cause %v, want 1 with smtp_certificate", res.code, got)
				}
				if strings.Contains(res.stderr, "listening") {
					t.Errorf("the server says it listens:\n%s", res.stderr)
				}
			})
		}
	})

	t.Run("a taken web port with an SMTP port exits 1 and the log names the web port", func(t *testing.T) {
		taken, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer taken.Close()

		res := runCLI(t, cliOpts{args: []string{
			"serve", "--data-dir", t.TempDir(), "--listen", taken.Addr().String(), "--smtp-listen", "127.0.0.1:0",
		}})

		if got := startupFailure(t, res.stderr)["cause"]; res.code != 1 || got != "port" {
			t.Errorf("exit code = %d with cause %v, want 1 with port", res.code, got)
		}
	})

	t.Run("without an SMTP address no SMTP port opens", func(t *testing.T) {
		server := startServer(t, t.TempDir())
		stopServer(t, server)

		for _, entry := range logEntries(t, server.stderr()) {
			if strings.Contains(fmt.Sprint(entry["msg"]), "smtp") {
				t.Errorf("the log has %v, want nothing about SMTP", entry)
			}
		}
	})

	t.Run("a database newer than the binary exits 1 and the log names it", func(t *testing.T) {
		dataDir := t.TempDir()
		db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Writer.Exec(`PRAGMA user_version = 1000000`); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}

		res := runCLI(t, cliOpts{args: []string{"serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0"}})

		if res.code != 1 {
			t.Errorf("exit code = %d, want 1", res.code)
		}
		entry := startupFailure(t, res.stderr)
		if entry["cause"] != "catalog" {
			t.Errorf("cause = %v, want catalog", entry["cause"])
		}
		if text := fmt.Sprint(entry["error"]); !strings.Contains(text, "newer") {
			t.Errorf("error = %q, want it to say the database is newer", text)
		}
	})

	t.Run("a data directory that can't be created exits 1 and the log names it", func(t *testing.T) {
		// A plain file in the way fails for every user, including root in a container.
		file := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}

		res := runCLI(t, cliOpts{args: []string{"serve", "--data-dir", filepath.Join(file, "archive"), "--listen", "127.0.0.1:0"}})

		if res.code != 1 {
			t.Errorf("exit code = %d, want 1", res.code)
		}
		if got := startupFailure(t, res.stderr)["cause"]; got != "storage" {
			t.Errorf("cause = %v, want storage", got)
		}
	})

	for _, signal := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(fmt.Sprintf("exits 0 on %s", signal), func(t *testing.T) {
			server := startServer(t, t.TempDir())

			if code := server.stop(signal); code != 0 {
				t.Fatalf("exit code = %d, want 0:\n%s", code, server.stderr())
			}
		})
	}

	t.Run("stderr holds only JSON lines with the contract's fields", func(t *testing.T) {
		server := startServer(t, t.TempDir())
		server.stop(syscall.SIGTERM)

		entries := logEntries(t, server.stderr())
		if len(entries) == 0 {
			t.Fatal("the server logged nothing")
		}
		for _, entry := range entries {
			for _, field := range []string{"time", "level", "msg"} {
				if _, present := entry[field]; !present {
					t.Errorf("entry has no %s: %v", field, entry)
				}
			}
		}
	})

	t.Run("reopens its own catalog", func(t *testing.T) {
		dataDir := t.TempDir()
		first := startServer(t, dataDir)
		stopServer(t, first)

		second := startServer(t, dataDir)
		stopServer(t, second)
	})
}

// This phase's checkpoint, against the real binary.
func TestServeAnswers(t *testing.T) {
	server := startServer(t, t.TempDir())

	wantHeaders := map[string]string{
		"MailArkiv-Response":      "1",
		"Content-Security-Policy": "frame-ancestors 'none'; base-uri 'none'; form-action 'self'",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "same-origin",
	}

	t.Run("an API path without a session", func(t *testing.T) {
		response, body := server.get("/api/messages")

		if response.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", response.StatusCode)
		}
		if body != `{"error":"no_session"}` {
			t.Fatalf("body = %q", body)
		}
		for name, value := range wantHeaders {
			if got := response.Header.Get(name); got != value {
				t.Errorf("%s = %q, want %q", name, got, value)
			}
		}
		if got := response.Header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}
	})

	t.Run("the embedded interface", func(t *testing.T) {
		response, body := server.get("/")

		if response.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", response.StatusCode)
		}
		if !strings.Contains(body, "<html") {
			t.Fatalf("body isn't the application page: %q", body)
		}
		for name, value := range wantHeaders {
			if got := response.Header.Get(name); got != value {
				t.Errorf("%s = %q, want %q", name, got, value)
			}
		}
	})
}

// Sign-in attempts and successful requests aren't logged, so nothing a client
// sends can reach the log this way.
func TestServeLogsNoRequests(t *testing.T) {
	server := startServer(t, t.TempDir())

	const marker = "MARKERVALUE"
	server.get("/" + marker + "?q=" + marker)
	server.get("/api/" + marker)
	server.stop(syscall.SIGTERM)

	if stderr := server.stderr(); strings.Contains(stderr, marker) {
		t.Fatalf("the log holds a request value:\n%s", stderr)
	}
}

// A second server on one data directory would delete the first's temp files
// in its recovery, and lose an upload in progress.
func TestSecondServerRefused(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	first := startServer(t, dataDir)
	token := signInOverHTTP(t, first.baseURL, adminAddress)

	content := crashFile("second server")
	const sentFirst = 8 << 10 // Past the 4 KiB file check.
	upload := startStalledUpload(t, first.baseURL, token, content[:sentFirst])
	inProgress := waitForTempFile(t, dataDir)

	res := runCLI(t, cliOpts{args: []string{"serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0"}})

	if res.code != 1 {
		t.Errorf("exit code = %d, want 1", res.code)
	}
	if got := startupFailure(t, res.stderr)["cause"]; got != "lock" {
		t.Errorf("cause = %v, want lock", got)
	}
	if left := tempFiles(t, dataDir); !slices.Equal(left, []string{inProgress}) {
		t.Fatalf("tmp/ holds %v, want the first server's %s left alone", left, inProgress)
	}

	// The first server never noticed.
	upload.send(content[sentFirst:])
	attempt := upload.finish()
	if attempt.err != nil {
		t.Fatalf("the upload got no answer: %v", attempt.err)
	}
	if attempt.status != http.StatusCreated {
		t.Fatalf("the upload = %d %s, want 201", attempt.status, attempt.body)
	}
	first.assertListedOnce(token, content, 1)
	assertOneBlob(t, dataDir, content)
}

// The server refuses to start on storage or a catalog it can't use, and the
// log says which. Plain files in the way keep this true when the test runs as
// root.
func TestUnusableStartup(t *testing.T) {
	garbage := bytes.Repeat([]byte("this is not a database\n"), 200)
	tests := []struct {
		name    string
		path    string
		content []byte
		cause   string
	}{
		{"a plain file where tmp belongs", "tmp", nil, "storage"},
		{"a plain file where blobs belongs", "blobs", nil, "storage"},
		{"a catalog that isn't a database", "catalog.db", garbage, "catalog"},
		// Both directories exist, so only writing the probe can find this.
		{"a probe that can't be written in tmp", "tmp/.probe/in-the-way", nil, "storage"},
		{"a probe that can't be written in blobs", "blobs/.probe/in-the-way", nil, "storage"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dataDir := t.TempDir()
			path := filepath.Join(dataDir, filepath.FromSlash(tt.path))
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, tt.content, 0o600); err != nil {
				t.Fatal(err)
			}

			res := runCLI(t, cliOpts{args: []string{"serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0"}})

			if res.code != 1 {
				t.Errorf("exit code = %d, want 1", res.code)
			}
			if got := startupFailure(t, res.stderr)["cause"]; got != tt.cause {
				t.Errorf("cause = %v, want %s", got, tt.cause)
			}
		})
	}
}

// A database can open and still fail when recovery reads it, and the log has
// to name the catalog then too.
func TestCatalogUnusableInRecovery(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer.Exec("DROP TABLE source_observation; DROP TABLE message"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	res := runCLI(t, cliOpts{args: []string{"serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0"}})

	if res.code != 1 {
		t.Errorf("exit code = %d, want 1", res.code)
	}
	if got := startupFailure(t, res.stderr)["cause"]; got != "catalog" {
		t.Errorf("cause = %v, want catalog", got)
	}
}

// A temp file recovery can't remove is harmless, so the server still starts
// and reports it.
func TestTempFileNotRemoved(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	seedTempFile(t, dataDir)

	server := startServerWith(t, serverOpts{dataDir: dataDir, faults: "temp-remove=EACCES"})
	token := signInOverHTTP(t, server.baseURL, adminAddress)

	if left := tempFiles(t, dataDir); len(left) != 1 {
		t.Errorf("tmp/ holds %v, want the file that couldn't be removed", left)
	}
	status := server.status(token)
	if status.Recovery.TempFilesRemoved != 0 || status.Recovery.TempFilesNotRemoved != 1 {
		t.Errorf("recovery = %+v, want none removed and 1 not removed", status.Recovery)
	}
	if len(status.Failures) != 1 {
		t.Fatalf("failures = %+v, want one", status.Failures)
	}
	failure := status.Failures[0]
	if failure.Category != "temp_file_not_removed" || failure.At == "" {
		t.Errorf("failure = %+v, want temp_file_not_removed with a time", failure)
	}
	if failure.MessageID != nil || failure.ContentHash != nil {
		t.Errorf("failure = %+v, want no message ID or content hash", failure)
	}
	server.assertLogged("temp_file_not_removed")
}

// A stalled upload can't hold the process past the grace period, and the client
// that sent it never sees success.
func TestShutdownDuringImport(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)

	const sentFirst = 8 << 10 // Past the 4 KiB file check.
	upload := startStalledUpload(t, server.baseURL, token, crashFile("shutdown")[:sentFirst])
	waitForTempFile(t, dataDir)

	started := time.Now()
	code := server.stop(syscall.SIGTERM)
	elapsed := time.Since(started)

	if code != 0 {
		t.Errorf("exit code = %d, want 0:\n%s", code, server.stderr())
	}
	if elapsed > shutdownLimit {
		t.Errorf("the server took %s to exit, want at most %s", elapsed, shutdownLimit)
	}
	attempt := upload.abandon()
	if attempt.err == nil && attempt.status < http.StatusMultipleChoices {
		t.Errorf("the client saw success: %d %s", attempt.status, attempt.body)
	}

	next := startServer(t, dataDir)
	assertNoTempFiles(t, dataDir)
	next.assertNothingListed(token)
	if blobs := blobFiles(t, dataDir); len(blobs) != 0 {
		t.Errorf("blobs/ holds %v, want nothing", blobs)
	}
}

// A sync held partway through a message can't hold the process past the
// grace period. The message isn't archived, and the next start archives it
// once.
func TestShutdownDuringSync(t *testing.T) {
	// The 5 second grace period plus one second.
	const limit = 6 * time.Second
	double, caFile := newProcessDouble(t)
	// Half of it is past capture's 4 KiB file check, so a temp file exists.
	content := append(faultMail("held partway through"), bytes.Repeat([]byte("Body.\r\n"), 8<<10)...)
	uid, err := double.AddMessage("INBOX", content, time.Date(2026, 11, 4, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if err := double.SetFault("INBOX", uid, imaptest.Fault{Body: imaptest.BodyStalled}); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(t.TempDir(), "data")
	keyPath := createKey(t, dataDir)
	createAdmin(t, dataDir)
	server := startServerWith(t, serverOpts{dataDir: dataDir, keyFile: keyPath, caFile: caFile})
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	response, body := server.request(http.MethodPost, "/api/sources", sourceRequest(t, double, "INBOX"), token)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sources = %d %s, want 201", response.StatusCode, body)
	}
	waitForTempFile(t, dataDir)

	started := time.Now()
	code := server.stop(syscall.SIGTERM)
	elapsed := time.Since(started)

	if code != 0 {
		t.Errorf("exit code = %d, want 0:\n%s", code, server.stderr())
	}
	if elapsed > limit {
		t.Errorf("the server took %s to exit, want at most %s", elapsed, limit)
	}
	assertNoTempFiles(t, dataDir)

	if err := double.SetFault("INBOX", uid, imaptest.Fault{}); err != nil {
		t.Fatal(err)
	}
	next := startServerWith(t, serverOpts{dataDir: dataDir, keyFile: keyPath, caFile: caFile})
	next.waitForSuccessAfter(token, next.onlySource(token).ID, "")
	if got := next.listedHashes(token); !slices.Equal(got, []string{testutil.SHA256Hex(content)}) {
		t.Errorf("after a restart the list holds %v, want the message once", got)
	}
}
