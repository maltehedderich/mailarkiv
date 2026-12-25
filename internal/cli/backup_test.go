package cli

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

const (
	wantUnfinished       = "That data directory holds an unfinished restore. Remove it and restore again.\n"
	wantOutputExists     = "The backup output path already exists.\n"
	wantOutputInside     = "The backup file can't be inside the data directory.\n"
	wantOutputDirMissing = "The backup output's directory doesn't exist.\n"
	wantNewerCatalog     = "That catalog was made by a newer MailArkiv. Back it up with that version.\n"
)

// backupTo runs backup --output path.
func backupTo(t *testing.T, dataDir, path string) cliResult {
	t.Helper()
	return runCLI(t, cliOpts{args: []string{"backup", "--data-dir", dataDir, "--output", path}})
}

// seedArchive is a data directory with an account and n messages, imported
// on the host from a tar.
func seedArchive(t *testing.T, n int, word string) (string, [][]byte) {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	createAdmin(t, dataDir)
	builder := testutil.NewTar(t)
	var contents [][]byte
	for i := range n {
		content := archivedMail(i+1, word)
		contents = append(contents, content)
		builder.File(fmt.Sprintf("m/%d.eml", i+1), content)
	}
	if n > 0 {
		result := importFileInto(t, dataDir, writeArchiveFile(t, "mail.tar", builder.Bytes()))
		if result.code != 0 {
			t.Fatalf("import = %d: %s", result.code, result.stderr)
		}
	}
	return dataDir, contents
}

// backupReport is the report's numbers. The bytes and time vary, so they are
// checked by form.
type backupReport struct {
	messages, included, omitted, bytes int64
	// rest is what follows the five lines.
	rest string
}

var backupReportLines = regexp.MustCompile(`^Messages in catalog: (\d+)\nOriginals backed up: (\d+)\n` +
	`Originals omitted:   (\d+)\nBytes written:       (\d+) \((\d+ B|\d+\.\d [kMGT]B)\)\nTime taken:          \d[0-9a-zµ.]*s\n`)

func parseBackupReport(t *testing.T, text string) backupReport {
	t.Helper()
	match := backupReportLines.FindStringSubmatch(text)
	if match == nil {
		t.Fatalf("the backup report has the wrong form:\n%s", text)
	}
	numbers := make([]int64, 4)
	for i := range numbers {
		numbers[i], _ = strconv.ParseInt(match[i+1], 10, 64)
	}
	return backupReport{numbers[0], numbers[1], numbers[2], numbers[3], text[len(match[0]):]}
}

// withoutProgress drops the progress lines, after checking their form.
func withoutProgress(t *testing.T, stderr string) string {
	t.Helper()
	progress := regexp.MustCompile(`^So far: (\d+ of \d+ originals backed up, \d+ omitted|\d+ originals restored) \((\d+ B|\d+\.\d [kMGT]B)\)\.\n$`)
	var text strings.Builder
	for line := range strings.Lines(stderr) {
		if strings.HasPrefix(line, "So far: ") {
			if !progress.MatchString(line) {
				t.Errorf("progress line %q has the wrong form", line)
			}
			continue
		}
		text.WriteString(line)
	}
	return text.String()
}

// backupEntries reads a backup's entry names and its completion record.
func backupEntries(t *testing.T, backup []byte) ([]string, map[string]any) {
	t.Helper()
	reader := tar.NewReader(bytes.NewReader(backup))
	var names []string
	var sealed map[string]any
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return names, sealed
		}
		if err != nil {
			t.Fatalf("the backup isn't a tar: %v", err)
		}
		names = append(names, header.Name)
		if header.Name == "backup-complete.json" {
			body, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(body, &sealed); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// messageIDs maps each content hash in the catalog to its message ID.
func messageIDs(t *testing.T, dataDir string) map[string]int64 {
	t.Helper()
	db, _, err := sqlitedb.OpenReadOnly(context.Background(), filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT id, content_hash FROM message")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	ids := map[string]int64{}
	for rows.Next() {
		var id int64
		var hash string
		if err := rows.Scan(&id, &hash); err != nil {
			t.Fatal(err)
		}
		ids[hash] = id
	}
	return ids
}

func TestBackupBadArguments(t *testing.T) {
	for _, line := range []string{
		"  mailarkiv backup --data-dir DIR --output PATH\n",
		"  mailarkiv backup --data-dir DIR --stdout\n",
		"  mailarkiv restore --data-dir DIR --input FILE\n",
		"  mailarkiv restore --data-dir DIR --stdin\n",
		"  --output PATH       File to write a backup to. It must not exist.\n",
		"  --input FILE        Backup file to restore.\n",
		"  --stdin             Read a backup from standard input.\n",
	} {
		if !strings.Contains(usage, line) {
			t.Errorf("the usage text lacks %q", line)
		}
	}
	dataDir, _ := seedArchive(t, 1, "x")
	output := filepath.Join(t.TempDir(), "backup.tar")
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"both outputs", []string{"--data-dir", dataDir, "--output", output, "--stdout"}},
		{"no output", []string{"--data-dir", dataDir}},
		{"an empty output", []string{"--data-dir", dataDir, "--output", ""}},
		{"no data directory", []string{"--output", output}},
		{"an empty data directory", []string{"--data-dir", "", "--output", output}},
		{"an argument", []string{"--data-dir", dataDir, "--output", output, "extra"}},
		{"an unknown option", []string{"--data-dir", dataDir, "--stdout", "--gzip"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result := runCLI(t, cliOpts{args: append([]string{"backup"}, tt.args...)})
			result.assertEnded(t, 2, "", usage)
			if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a usage error created the output: %v", err)
			}
		})
	}
	if left := tempFiles(t, dataDir); len(left) != 0 {
		t.Errorf("usage errors left %v in tmp/", left)
	}
}

// Each refusal comes before anything is written, in the contract's order.
func TestBackupRefusals(t *testing.T) {
	dataDir, _ := seedArchive(t, 1, "x")
	missing := filepath.Join(t.TempDir(), "missing")
	file := writeArchiveFile(t, "file", []byte("x"))
	noCatalog := t.TempDir()
	unfinished := t.TempDir()
	if err := os.WriteFile(filepath.Join(unfinished, ".restore-in-progress"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	newer, _ := seedArchive(t, 1, "x")
	db, err := sqlitedb.Open(filepath.Join(newer, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer.Exec(fmt.Sprintf("PRAGMA user_version = %d", sqlitedb.SchemaVersion()+1)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	outputs := t.TempDir()
	existing := writeArchiveFile(t, "existing.tar", nil)
	symlink := filepath.Join(outputs, "link.tar")
	if err := os.Symlink(existing, symlink); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(outputs, "dangling.tar")
	if err := os.Symlink(filepath.Join(outputs, "nothing"), dangling); err != nil {
		t.Fatal(err)
	}
	throughLink := filepath.Join(outputs, "data-link")
	if err := os.Symlink(dataDir, throughLink); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(outputs, "backup.tar")
	tooLong := "/" + strings.Repeat("x", 300)

	for _, tt := range []struct {
		name    string
		dataDir string
		output  string
		want    string
	}{
		{"a missing data directory", missing, fresh, wantNoArchive},
		{"a data directory that is a file", file, fresh, wantNoArchive},
		{"a data directory owned by another user", otherUsersDir(t), fresh, msgNotOwner + "\n"},
		{"an unfinished restore", unfinished, fresh, wantUnfinished},
		{"no catalog", noCatalog, fresh, wantNoArchive},
		{"no catalog before the output", noCatalog, existing, wantNoArchive},
		{"an output inside the data directory", dataDir, filepath.Join(dataDir, "backup.tar"), wantOutputInside},
		{"an output that is the data directory", dataDir, dataDir, wantOutputInside},
		{"an output inside through a symlink", dataDir, filepath.Join(throughLink, "backup.tar"), wantOutputInside},
		{"an output whose directory is missing", dataDir, filepath.Join(missing, "backup.tar"), wantOutputDirMissing},
		{"an existing file", dataDir, existing, wantOutputExists},
		{"an existing directory", dataDir, t.TempDir(), wantOutputExists},
		{"a symlink", dataDir, symlink, wantOutputExists},
		{"a dangling symlink", dataDir, dangling, wantOutputExists},
		{"a newer catalog", newer, fresh, wantNewerCatalog},
		{"a data directory that can't be read", tooLong, fresh, "The backup stopped: read the data directory: stat " + tooLong + ": file name too long.\n"},
		{"an output path that can't be read", dataDir, tooLong, "The backup stopped: resolve the path: lstat " + tooLong + ": file name too long.\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			backupTo(t, tt.dataDir, tt.output).assertEnded(t, 1, "", tt.want)
			if _, err := os.Lstat(fresh); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the refusal created the output: %v", err)
			}
		})
	}
	t.Run("an unfinished restore with --stdout", func(t *testing.T) {
		runCLI(t, cliOpts{args: []string{"backup", "--data-dir", unfinished, "--stdout"}}).assertEnded(t, 1, "", wantUnfinished)
	})

	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refusal created the data directory: %v", err)
	}
	for _, dir := range []string{noCatalog, unfinished} {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) > 1 {
			t.Errorf("a refusal wrote into a data directory: %v, %v", entries, err)
		}
	}
	if content, err := os.ReadFile(existing); err != nil || len(content) != 0 {
		t.Errorf("a refusal wrote to an existing file: %d bytes, %v", len(content), err)
	}
	for _, dir := range []string{dataDir, newer} {
		if left := tempFiles(t, dir); len(left) != 0 {
			t.Errorf("refusals left %v in tmp/", left)
		}
	}
}

func TestBackupToAFile(t *testing.T) {
	dataDir, contents := seedArchive(t, 3, "x")
	output := filepath.Join(t.TempDir(), "backup.tar")

	result := backupTo(t, dataDir, output)

	if result.code != 0 {
		t.Fatalf("backup = %d:\n%s", result.code, result.stderr)
	}
	if text := withoutProgress(t, result.stderr); text != "" {
		t.Errorf("stderr = %q, want only progress", text)
	}
	report := parseBackupReport(t, result.stdout)
	info, err := os.Stat(output)
	if err != nil {
		t.Fatal(err)
	}
	if report.messages != 3 || report.included != 3 || report.omitted != 0 || report.bytes != info.Size() || report.rest != "" {
		t.Errorf("report = %+v, want 3 messages, 3 originals, none omitted, the file's %d bytes, and nothing more", report, info.Size())
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("the backup file has mode %s, want 0600", info.Mode())
	}
	backup, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	names, sealed := backupEntries(t, backup)
	if len(names) != len(contents)+3 || names[0] != "backup-header.json" || names[len(names)-1] != "backup-complete.json" {
		t.Errorf("the backup holds %v, want the header, 3 originals, the catalog, and the completion record", names)
	}
	if sealed["originals_included"] != float64(3) {
		t.Errorf("the completion record = %v, want 3 originals", sealed)
	}
	if left := tempFiles(t, dataDir); len(left) != 0 {
		t.Errorf("the backup left %v in tmp/", left)
	}
}

func TestBackupToStandardOutput(t *testing.T) {
	dataDir, _ := seedArchive(t, 2, "x")

	result := runCLI(t, cliOpts{args: []string{"backup", "--data-dir", dataDir, "--stdout"}})

	if result.code != 0 {
		t.Fatalf("backup = %d:\n%s", result.code, result.stderr)
	}
	names, sealed := backupEntries(t, []byte(result.stdout))
	if len(names) != 5 || sealed == nil {
		t.Errorf("standard output holds %v, want a whole backup of 2 originals", names)
	}
	report := parseBackupReport(t, withoutProgress(t, result.stderr))
	if report.messages != 2 || report.included != 2 || report.bytes != int64(len(result.stdout)) || report.rest != "" {
		t.Errorf("report = %+v, want 2 messages and the %d bytes written", report, len(result.stdout))
	}
}

func TestBackupOmitsAMissingOriginal(t *testing.T) {
	dataDir, contents := seedArchive(t, 2, "x")
	lost := testutil.SHA256Hex(contents[1])
	if err := os.Remove(blobPath(dataDir, lost)); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "backup.tar")

	result := backupTo(t, dataDir, output)

	if result.code != 3 {
		t.Fatalf("backup = %d, want 3:\n%s", result.code, result.stderr)
	}
	report := parseBackupReport(t, result.stdout)
	want := fmt.Sprintf("\nOmitted originals (showing 1 of 1):\n  message %d: missing\n", messageIDs(t, dataDir)[lost])
	if report.messages != 2 || report.included != 1 || report.omitted != 1 || report.rest != want {
		t.Errorf("report = %+v, want 2 messages, 1 original, and %q", report, want)
	}
	if strings.Contains(result.stdout, lost) {
		t.Error("the report names the content hash")
	}
}

func TestBackupListsAThousandOmittedOriginals(t *testing.T) {
	dataDir, _ := seedArchive(t, 1001, "x")
	blobs := filepath.Join(dataDir, "blobs")
	if err := errors.Join(os.RemoveAll(blobs), os.Mkdir(blobs, 0o700)); err != nil {
		t.Fatal(err)
	}

	result := backupTo(t, dataDir, filepath.Join(t.TempDir(), "backup.tar"))

	if result.code != 3 {
		t.Fatalf("backup = %d, want 3:\n%s", result.code, result.stderr)
	}
	report := parseBackupReport(t, result.stdout)
	lines := strings.Split(strings.TrimSuffix(report.rest, "\n"), "\n")
	if report.omitted != 1001 || len(lines) != 1003 || lines[1] != "Omitted originals (showing 1000 of 1001):" ||
		lines[len(lines)-1] != "... and 1 more omitted originals." {
		t.Fatalf("report = %d omitted, %d lines after the counts, starting %q and ending %q",
			report.omitted, len(lines), lines[:min(2, len(lines))], lines[len(lines)-1])
	}
	missingLine := regexp.MustCompile(`^  message \d+: missing$`)
	for _, line := range lines[2 : len(lines)-1] {
		if !missingLine.MatchString(line) {
			t.Fatalf("omitted line %q has the wrong form", line)
		}
	}
}

// largeMail is a message of about 200 KiB, so a few fill a pipe's buffer and
// the backup's own.
func largeMail(n int, word string) []byte {
	var body strings.Builder
	fmt.Fprintf(&body, "From: Bernd Weber <bernd@example.test>\r\nTo: admin@example.test\r\nSubject: Large %d\r\n\r\n%s\r\n", n, word)
	line := fmt.Sprintf("Line of message %d, long enough to fill a pipe quickly.\r\n", n)
	for body.Len() < 200<<10 {
		body.WriteString(line)
	}
	return []byte(body.String())
}

// heldBackup is backup --stdout whose reader read the first block and then
// stopped, so the backup waits partway through its originals, after its
// snapshot.
type heldBackup struct {
	t      *testing.T
	cmd    *exec.Cmd
	stdout io.ReadCloser
	first  []byte
	stderr bytes.Buffer
	cancel context.CancelFunc
}

func startHeldBackup(t *testing.T, binary, dataDir string, env ...string) *heldBackup {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*processTimeout)
	h := &heldBackup{t: t, cancel: cancel}
	t.Cleanup(cancel)
	h.cmd = exec.CommandContext(ctx, binary, "backup", "--data-dir", dataDir, "--stdout")
	if len(env) > 0 {
		h.cmd.Env = append(os.Environ(), env...)
	}
	stdout, err := h.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	h.stdout = stdout
	h.cmd.Stderr = &h.stderr
	if err := h.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	h.first = make([]byte, 512)
	if _, err := io.ReadFull(stdout, h.first); err != nil {
		t.Fatalf("the backup wrote nothing: %v\n%s", err, h.stderr.String())
	}
	return h
}

// drain reads the rest and waits for the backup to end.
func (h *heldBackup) drain() ([]byte, cliResult) {
	h.t.Helper()
	rest, err := io.ReadAll(h.stdout)
	if err != nil {
		h.t.Fatal(err)
	}
	waitErr := h.cmd.Wait()
	if _, ok := errors.AsType[*exec.ExitError](waitErr); waitErr != nil && !ok {
		h.t.Fatalf("backup: %v", waitErr)
	}
	return append(h.first, rest...), cliResult{code: h.cmd.ProcessState.ExitCode(), stderr: h.stderr.String(), state: h.cmd.ProcessState}
}

// waitForGone waits until path no longer exists.
func waitForGone(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(2 * processTimeout)
	for {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("a file was still there after %s", 2*processTimeout)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// highestHash returns the content with the highest content hash, which a
// backup writes last.
func highestHash(contents [][]byte) []byte {
	return slices.MaxFunc(contents, func(a, b []byte) int {
		return strings.Compare(testutil.SHA256Hex(a), testutil.SHA256Hex(b))
	})
}

// A message deleted while the backup waits is left out as deleted during
// backup, and the backup still restores.
func TestBackupOfAMessageDeletedDuringIt(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	createAdmin(t, dataDir)
	var contents [][]byte
	builder := testutil.NewTar(t)
	for i := range 5 {
		content := largeMail(i+1, "durchlauf")
		contents = append(contents, content)
		builder.File(fmt.Sprintf("%d.eml", i+1), content)
	}
	if result := importFileInto(t, dataDir, writeArchiveFile(t, "mail.tar", builder.Bytes())); result.code != 0 {
		t.Fatalf("import = %d: %s", result.code, result.stderr)
	}
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	last := highestHash(contents)
	id := messageIDs(t, dataDir)[testutil.SHA256Hex(last)]

	held := startHeldBackup(t, serverBinary, dataDir)
	if status, body := postDeletion(t, server.baseURL, token, fmt.Sprintf("/api/messages/%d/delete", id),
		`{"request_id":"backup-deletion-key-0001"}`); status != http.StatusAccepted {
		t.Fatalf("the deletion = %d %s", status, body)
	}
	waitForGone(t, blobPath(dataDir, testutil.SHA256Hex(last)))
	backup, result := held.drain()

	if result.code != 3 {
		t.Fatalf("backup = %d, want 3:\n%s", result.code, result.stderr)
	}
	report := parseBackupReport(t, withoutProgress(t, result.stderr))
	want := fmt.Sprintf("\nOmitted originals (showing 1 of 1):\n  message %d: deleted during backup\n", id)
	if report.messages != 5 || report.included != 4 || report.rest != want {
		t.Errorf("report = %+v, want 5 messages, 4 originals, and %q", report, want)
	}
	if _, sealed := backupEntries(t, backup); sealed["omitted_by_reason"].(map[string]any)["deleted_during_backup"] != float64(1) {
		t.Errorf("the completion record = %v, want one original deleted during the backup", sealed)
	}
}

// The server keeps answering, capturing, and collecting while a backup runs
// beside it, and the backup finishes.
func TestBackupWhileServing(t *testing.T) {
	double, caFile := newProcessDouble(t)
	received := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if _, err := double.AddMessage("INBOX", archivedMail(1, "sammlung"), received); err != nil {
		t.Fatal(err)
	}
	uid, err := double.AddMessage("INBOX", archivedMail(2, "sammlung"), received.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	collecting := double.HoldBody("INBOX", uid)
	dataDir, _ := seedArchive(t, 20, "bestand")
	keyPath := createKey(t, dataDir)
	server := startServerWith(t, serverOpts{dataDir: dataDir, keyFile: keyPath, caFile: caFile})
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	source := server.addSource(token, sourceRequest(t, double, "INBOX"))
	select {
	case <-collecting.Reached():
	case <-time.After(processTimeout):
		t.Fatal("the collection didn't reach the held message")
	}
	upload := startStalledUpload(t, server.baseURL, token, archivedMail(3, "hochladen")[:20])

	output := filepath.Join(t.TempDir(), "backup.tar")
	done := make(chan cliResult, 1)
	go func() { done <- backupTo(t, dataDir, output) }()
	answered := 0
	var result cliResult
	for waiting := true; waiting; {
		select {
		case result = <-done:
			waiting = false
		default:
			if response, body := server.request(http.MethodGet, "/api/status", "", token); response.StatusCode != http.StatusOK {
				t.Fatalf("GET /api/status during the backup = %d %s", response.StatusCode, body)
			}
			answered++
		}
	}

	if result.code != 0 {
		t.Fatalf("backup = %d:\n%s", result.code, result.stderr)
	}
	if report := parseBackupReport(t, result.stdout); report.messages < 20 || report.omitted != 0 {
		t.Errorf("report = %+v, want at least the 20 imported messages and none omitted", report)
	}
	upload.send(archivedMail(3, "hochladen")[20:])
	if attempt := upload.finish(); attempt.status != http.StatusCreated && attempt.status != http.StatusOK {
		t.Errorf("the upload after the backup = %d %s", attempt.status, attempt.body)
	}
	collecting.Release()
	server.waitForSuccessAfter(token, source, "")
	t.Logf("the server answered %d requests during the backup", answered)
}
