package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

const (
	wantTargetSymlink  = "The restore target is a symbolic link. Name a new or empty directory.\n"
	wantTargetNotDir   = "The restore target isn't a directory. Name a new or empty directory.\n"
	wantTargetNotEmpty = "The restore target isn't empty. Name a new or empty directory.\n"
	wantTargetNoParent = "The restore target's parent directory doesn't exist.\n"
	wantInputNotFile   = "The backup file isn't a regular file.\n"
	wantNotBackup      = "That isn't a MailArkiv backup.\n"
	wantNewerFormat    = "That backup was made by a newer MailArkiv. Restore it with that version.\n"
	wantRestoreAgain   = "Remove the data directory, then restore again.\n"
)

// restoreFrom runs restore --input path.
func restoreFrom(t *testing.T, dataDir, path string) cliResult {
	t.Helper()
	return runCLI(t, cliOpts{args: []string{"restore", "--data-dir", dataDir, "--input", path}})
}

// backupFile backs up dataDir to a new file and returns its path.
func backupFile(t *testing.T, dataDir string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "backup.tar")
	if result := backupTo(t, dataDir, path); result.code != 0 && result.code != 3 {
		t.Fatalf("backup = %d:\n%s", result.code, result.stderr)
	}
	return path
}

var restoreReportLines = regexp.MustCompile(`^Messages in catalog: (\d+)\nOriginals restored:  (\d+)\n` +
	`Originals omitted:   (\d+)\nBytes written:       \d+ \((\d+ B|\d+\.\d [kMGT]B)\)\nTime taken:          \d[0-9a-zµ.]*s\n`)

// parseRestoreReport returns the counts and what follows them.
func parseRestoreReport(t *testing.T, text string) (messages, restored, omitted int, rest string) {
	t.Helper()
	match := restoreReportLines.FindStringSubmatch(text)
	if match == nil {
		t.Fatalf("the restore report has the wrong form:\n%s", text)
	}
	messages, _ = strconv.Atoi(match[1])
	restored, _ = strconv.Atoi(match[2])
	omitted, _ = strconv.Atoi(match[3])
	return messages, restored, omitted, text[len(match[0]):]
}

func TestRestoreBadArguments(t *testing.T) {
	dataDir, _ := seedArchive(t, 1, "x")
	input := backupFile(t, dataDir)
	target := filepath.Join(t.TempDir(), "restored")
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"both inputs", []string{"--data-dir", target, "--input", input, "--stdin"}},
		{"no input", []string{"--data-dir", target}},
		{"an empty input", []string{"--data-dir", target, "--input", ""}},
		{"no data directory", []string{"--input", input}},
		{"an argument", []string{"--data-dir", target, "--input", input, "extra"}},
		{"an unknown option", []string{"--data-dir", target, "--stdin", "--force"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			runCLI(t, cliOpts{args: append([]string{"restore"}, tt.args...)}).assertEnded(t, 2, "", usage)
		})
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a usage error created the target: %v", err)
	}
}

// Each refusal comes before the target is created or changed.
func TestRestoreRefusals(t *testing.T) {
	dataDir, _ := seedArchive(t, 1, "x")
	input := backupFile(t, dataDir)
	backup, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	targets := t.TempDir()
	file := writeArchiveFile(t, "file", []byte("x"))
	link := filepath.Join(targets, "link")
	empty := filepath.Join(targets, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(empty, link); err != nil {
		t.Fatal(err)
	}
	full := t.TempDir()
	if err := os.WriteFile(filepath.Join(full, "notes.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	unfinished := t.TempDir()
	if err := os.WriteFile(filepath.Join(unfinished, ".restore-in-progress"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(targets, "fresh")
	fifo := filepath.Join(t.TempDir(), "backup.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	newerFormat := strings.Replace(string(backup), `"format_version": 1`, `"format_version": 2`, 1)

	for _, tt := range []struct {
		name   string
		target string
		input  string
		want   string
	}{
		{"a target that is a file", file, input, wantTargetNotDir},
		{"a target that is a symlink", link, input, wantTargetSymlink},
		{"a target that holds a file", full, input, wantTargetNotEmpty},
		{"a target that holds an unfinished restore", unfinished, input, wantUnfinished},
		{"a target owned by another user", otherUsersDir(t), input, msgNotOwner + "\n"},
		{"a target whose parent is missing", filepath.Join(targets, "missing", "restored"), input, wantTargetNoParent},
		{"a target before the input", file, filepath.Join(targets, "missing.tar"), wantTargetNotDir},
		{"a directory as input", fresh, t.TempDir(), wantInputNotFile},
		{"a FIFO as input", fresh, fifo, wantInputNotFile},
		{"gzip", fresh, writeArchiveFile(t, "backup.tar.gz", testutil.Gzip(t, backup)), wantNotBackup},
		{"a tar of mail", fresh, writeArchiveFile(t, "mail.tar", testutil.NewTar(t).File("a.eml", archivedMail(1, "x")).Bytes()), wantNotBackup},
		{"an empty file", fresh, writeArchiveFile(t, "empty.tar", nil), wantNotBackup},
		{"a newer format", fresh, writeArchiveFile(t, "newer.tar", []byte(newerFormat)), wantNewerFormat},
	} {
		t.Run(tt.name, func(t *testing.T) {
			restoreFrom(t, tt.target, tt.input).assertEnded(t, 1, "", tt.want)
		})
	}
	t.Run("a missing input", func(t *testing.T) {
		result := restoreFrom(t, fresh, filepath.Join(targets, "missing.tar"))
		if result.code != 1 || result.stdout != "" || !strings.HasPrefix(result.stderr, "The backup file couldn't be opened: ") ||
			strings.Count(result.stderr, "\n") != 1 {
			t.Errorf("exit %d, stdout %q, stderr %q; want 1 and one line saying the file couldn't be opened", result.code, result.stdout, result.stderr)
		}
	})
	t.Run("standard input that isn't a backup", func(t *testing.T) {
		runCLI(t, cliOpts{args: []string{"restore", "--data-dir", fresh, "--stdin"}, stdin: "not a backup"}).assertEnded(t, 1, "", wantNotBackup)
	})

	if _, err := os.Lstat(fresh); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refusal created the target: %v", err)
	}
	if entries, err := os.ReadDir(empty); err != nil || len(entries) != 0 {
		t.Errorf("a refusal wrote through the symlink: %v, %v", entries, err)
	}
	if info, err := os.Stat(empty); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("a refusal changed the symlink's directory: %v, %v", info, err)
	}
	if entries, err := os.ReadDir(unfinished); err != nil || len(entries) != 1 {
		t.Errorf("a refusal changed the unfinished restore: %v, %v", entries, err)
	}
}

func TestRestoreReport(t *testing.T) {
	dataDir, contents := seedArchive(t, 3, "x")
	whole := backupFile(t, dataDir)
	if err := os.Remove(blobPath(dataDir, testutil.SHA256Hex(contents[0]))); err != nil {
		t.Fatal(err)
	}
	partial := backupFile(t, dataDir)
	partialBytes, err := os.ReadFile(partial)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("from a file", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "restored")
		result := restoreFrom(t, target, whole)
		if result.code != 0 || withoutProgress(t, result.stderr) != "" {
			t.Fatalf("restore = %d:\n%s", result.code, result.stderr)
		}
		if messages, restored, omitted, rest := parseRestoreReport(t, result.stdout); messages != 3 || restored != 3 || omitted != 0 || rest != "" {
			t.Errorf("report = %d messages, %d restored, %d omitted, then %q; want 3, 3, 0, and nothing", messages, restored, omitted, rest)
		}
		assertRestored(t, target)
	})

	t.Run("from standard input, with an omitted original", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "restored")
		result := runCLI(t, cliOpts{args: []string{"restore", "--data-dir", target, "--stdin"}, stdin: string(partialBytes)})
		if result.code != 0 || withoutProgress(t, result.stderr) != "" {
			t.Fatalf("restore = %d:\n%s", result.code, result.stderr)
		}
		want := "\nThis backup omitted 1 originals. Start MailArkiv and run Check integrity on the Status screen to review them.\n"
		if messages, restored, omitted, rest := parseRestoreReport(t, result.stdout); messages != 3 || restored != 2 || omitted != 1 || rest != want {
			t.Errorf("report = %d messages, %d restored, %d omitted, then %q; want 3, 2, 1, and %q", messages, restored, omitted, rest, want)
		}
		assertRestored(t, target)
	})
}

// assertRestored checks a finished restore's directory: 0700, no marker, and
// a catalog.
func assertRestored(t *testing.T, target string) {
	t.Helper()
	info, err := os.Stat(target)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the target is %v, %v; want a 0700 directory", info, err)
	}
	if _, err := os.Lstat(filepath.Join(target, ".restore-in-progress")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the marker is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "catalog.db")); err != nil {
		t.Errorf("no catalog: %v", err)
	}
}

// A signal stops a restore even while it waits for more input, as from a
// pipe whose writer hangs.
func TestRestoreInterrupted(t *testing.T) {
	dataDir, contents := seedArchive(t, 1, "x")
	backup, err := os.ReadFile(backupFile(t, dataDir))
	if err != nil {
		t.Fatal(err)
	}
	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(signal.String(), func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "restored")
			ctx, cancel := context.WithTimeout(context.Background(), processTimeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, serverBinary, "restore", "--data-dir", target, "--stdin")
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}

			// The backup's header takes the first 1,024 bytes and the original's
			// tar header 512, so this ends in the original. Once its file is
			// there, restore can only wait for the rest.
			if _, err := stdin.Write(backup[:1024+512+10]); err != nil {
				t.Fatal(err)
			}
			for {
				if _, err := os.Stat(blobPath(target, testutil.SHA256Hex(contents[0]))); err == nil {
					break
				}
				if ctx.Err() != nil {
					t.Fatalf("the restore didn't reach the original within %s", processTimeout)
				}
				time.Sleep(time.Millisecond)
			}
			if err := cmd.Process.Signal(signal); err != nil {
				t.Fatal(err)
			}
			if _, ok := errors.AsType[*exec.ExitError](cmd.Wait()); !ok || ctx.Err() != nil {
				t.Fatalf("the interrupted restore didn't exit by itself within %s", processTimeout)
			}

			result := cliResult{code: cmd.ProcessState.ExitCode(), stdout: stdout.String(), stderr: stderr.String()}
			result.assertEnded(t, 1, "", "The restore stopped: it was interrupted.\n"+wantRestoreAgain)
		})
	}
}

// messageView is what a restore must keep about a message: its history and
// its original.
type messageView struct {
	history, original string
}

func (p *serverProcess) messageViews(token string) map[int64]messageView {
	p.t.Helper()
	items, total := p.messages(token)
	if total != len(items) {
		p.t.Fatalf("the list holds %d of %d messages", len(items), total)
	}
	views := map[int64]messageView{}
	for _, item := range items {
		path := "/api/messages/" + strconv.FormatInt(item.ID, 10)
		response, history := p.request(http.MethodGet, path, "", token)
		if response.StatusCode != http.StatusOK {
			p.t.Fatalf("GET %s = %d %s", path, response.StatusCode, history)
		}
		response, original := p.request(http.MethodGet, path+"/original", "", token)
		if response.StatusCode != http.StatusOK {
			p.t.Fatalf("GET %s/original = %d", path, response.StatusCode)
		}
		views[item.ID] = messageView{history, original}
	}
	return views
}

// assertSearchHealthy checks that search is available with no Needs rebuild
// mark and no failed rebuild.
func (p *serverProcess) assertSearchHealthy(token string) {
	p.t.Helper()
	status := p.status(token)
	if status.Search.State != "available" || status.Search.NeedsRebuild != nil {
		p.t.Errorf("search = %+v, want available", status.Search)
	}
	for _, failure := range status.Failures {
		if failure.Category == "rebuild_failed" || failure.Category == "index_needs_rebuild" {
			p.t.Errorf("the status lists a %s failure", failure.Category)
		}
	}
}

// A restored archive serves every message as the original did: the same IDs,
// histories, and bytes. Search builds a new index by itself, and the backup's
// password signs in while old sessions don't.
func TestRestoreRoundTrip(t *testing.T) {
	const word = "rundreise"
	double, caFile := newProcessDouble(t)
	received := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	shared := archivedMail(1, word)
	for i, content := range [][]byte{shared, archivedMail(2, word)} {
		if _, err := double.AddMessage("INBOX", content, received.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	dataDir := filepath.Join(t.TempDir(), "data")
	keyPath := createKey(t, dataDir)
	createAdmin(t, dataDir)
	hostImport := testutil.NewTar(t).File("m/1.eml", shared).File("m/3.eml", archivedMail(3, word)).Bytes()
	if result := importFileInto(t, dataDir, writeArchiveFile(t, "mail.tar", hostImport)); result.code != 0 {
		t.Fatalf("import = %d: %s", result.code, result.stderr)
	}
	server := startServerWith(t, serverOpts{dataDir: dataDir, keyFile: keyPath, caFile: caFile})
	oldToken := signInOverHTTP(t, server.baseURL, adminAddress)
	server.importMail(oldToken, archivedMail(4, word))
	if attempt := server.tryImport(oldToken, shared); attempt.status != http.StatusOK {
		t.Fatalf("the repeated upload = %d %s, want 200", attempt.status, attempt.body)
	}
	source := server.addSource(oldToken, sourceRequest(t, double, "INBOX"))
	server.waitForSuccessAfter(oldToken, source, "")
	server.waitForAllIndexed(oldToken, word, 4)
	want := server.messageViews(oldToken)
	if len(want) != 4 {
		t.Fatalf("the archive holds %d messages, want 4", len(want))
	}

	input := backupFile(t, dataDir)
	backup, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	stopServer(t, server)

	for _, via := range []string{"--input", "--stdin"} {
		t.Run(via, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "restored")
			opts := cliOpts{args: []string{"restore", "--data-dir", target, "--input", input}}
			if via == "--stdin" {
				opts = cliOpts{args: []string{"restore", "--data-dir", target, "--stdin"}, stdin: string(backup)}
			}
			if result := runCLI(t, opts); result.code != 0 {
				t.Fatalf("restore = %d:\n%s", result.code, result.stderr)
			}

			restored := startServer(t, target)
			if status, _ := attemptSignIn(restored, adminAddress, "wrong password"); status == http.StatusOK {
				t.Error("a wrong password signed in")
			}
			if response, _ := restored.request(http.MethodGet, "/api/session", "", oldToken); response.StatusCode != http.StatusUnauthorized {
				t.Errorf("an old session answers %d, want 401", response.StatusCode)
			}
			token := signInOverHTTP(t, restored.baseURL, adminAddress)
			if got := restored.messageViews(token); !maps.Equal(got, want) {
				t.Errorf("the restored archive serves\n%v\nwant\n%v", got, want)
			}
			restored.waitForAllIndexed(token, word, 4)
			restored.assertSearchHealthy(token)
			restored.startRebuild(token)
			restored.waitForLogLine("rebuild finished")
			restored.waitForAllIndexed(token, word, 4)
			restored.assertSearchHealthy(token)
		})
	}
}

// A backup holds no index state, so one taken during a rebuild or while
// Needs rebuild is set restores to an archive whose index builds by itself.
func TestRestoreOfABackupWithIndexState(t *testing.T) {
	const word = "indexstand"
	dataDir, _ := seedArchive(t, 3, word)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	server.waitForAllIndexed(token, word, 3)
	stopServer(t, server)
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"INSERT INTO search_rebuild (started_by, started_at) SELECT id, 1 FROM account LIMIT 1",
		"INSERT INTO search_generation (role, schema_version, cursor, rebuild_id, created_at) SELECT 'building', 1, 0, MAX(id), 2 FROM search_rebuild",
		"INSERT INTO search_needs_rebuild (id, category, since) VALUES (1, 'index_damaged', 3)",
	} {
		if _, err := db.Writer.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(t.TempDir(), "restored")
	if result := restoreFrom(t, target, backupFile(t, dataDir)); result.code != 0 {
		t.Fatalf("restore = %d:\n%s", result.code, result.stderr)
	}

	restored := startServer(t, target)
	token = signInOverHTTP(t, restored.baseURL, adminAddress)
	restored.waitForAllIndexed(token, word, 3)
	restored.assertSearchHealthy(token)
	if rebuild := restored.status(token).Search.Rebuild; rebuild != nil {
		t.Errorf("the restored archive has rebuild %d running", rebuild.ID)
	}
}

// What is captured after the backup's snapshot isn't in the backup.
func TestRestoreLeavesOutMailCapturedAfterTheSnapshot(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	createAdmin(t, dataDir)
	builder := testutil.NewTar(t)
	for i := range 5 {
		builder.File(fmt.Sprintf("%d.eml", i+1), largeMail(i+1, "vorher"))
	}
	if result := importFileInto(t, dataDir, writeArchiveFile(t, "mail.tar", builder.Bytes())); result.code != 0 {
		t.Fatalf("import = %d: %s", result.code, result.stderr)
	}
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)

	held := startHeldBackup(t, serverBinary, dataDir)
	later := archivedMail(6, "nachher")
	server.importMail(token, later)
	backup, result := held.drain()

	if result.code != 0 {
		t.Fatalf("backup = %d:\n%s", result.code, result.stderr)
	}
	input := writeArchiveFile(t, "backup.tar", backup)
	target := filepath.Join(t.TempDir(), "restored")
	if result := restoreFrom(t, target, input); result.code != 0 {
		t.Fatalf("restore = %d:\n%s", result.code, result.stderr)
	}
	hash := testutil.SHA256Hex(later)
	if _, found := messageIDs(t, target)[hash]; found {
		t.Error("the restored catalog holds the message captured after the snapshot")
	}
	if _, err := os.Stat(blobPath(target, hash)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the restored blobs/ holds the original captured after the snapshot: %v", err)
	}
	if ids := messageIDs(t, target); len(ids) != 5 {
		t.Errorf("the restored catalog holds %d messages, want 5", len(ids))
	}
}

// A message deleted while the backup ran is in the restored catalog without
// its original. The check names it, and nothing about a message captured after
// the snapshot, and deleting it settles it.
func TestCheckAfterRestoringABackupWithADeletion(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	createAdmin(t, dataDir)
	var contents [][]byte
	builder := testutil.NewTar(t)
	for i := range 5 {
		contents = append(contents, largeMail(i+1, "durchlauf"))
		builder.File(fmt.Sprintf("%d.eml", i+1), contents[i])
	}
	if result := importFileInto(t, dataDir, writeArchiveFile(t, "mail.tar", builder.Bytes())); result.code != 0 {
		t.Fatalf("import = %d: %s", result.code, result.stderr)
	}
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	deleted := testutil.SHA256Hex(highestHash(contents))
	id := messageIDs(t, dataDir)[deleted]
	path := fmt.Sprintf("/api/messages/%d", id)

	held := startHeldBackup(t, serverBinary, dataDir)
	if status, body := postDeletion(t, server.baseURL, token, path+"/delete", `{"request_id":"backup-deletion-key-0001"}`); status != http.StatusAccepted {
		t.Fatalf("the deletion = %d %s", status, body)
	}
	server.importMail(token, archivedMail(6, "nachher"))
	waitForGone(t, blobPath(dataDir, deleted))
	backup, result := held.drain()
	if result.code != 3 {
		t.Fatalf("backup = %d, want 3:\n%s", result.code, result.stderr)
	}
	stopServer(t, server)
	target := filepath.Join(t.TempDir(), "restored")
	if result := restoreFrom(t, target, writeArchiveFile(t, "backup.tar", backup)); result.code != 0 {
		t.Fatalf("restore = %d:\n%s", result.code, result.stderr)
	}

	restored := startServer(t, target)
	token = signInOverHTTP(t, restored.baseURL, adminAddress)
	status := restored.checkIntegrity(token)

	if want := (integrityCounts{MissingOriginal: 1}); status.Integrity.Counts != want {
		t.Errorf("the check counts %+v, want %+v", status.Integrity.Counts, want)
	}
	if len(status.Failures) != 1 || status.Failures[0].Category != "stored_original_missing" ||
		status.Failures[0].MessageID == nil || *status.Failures[0].MessageID != id {
		t.Errorf("failures = %+v, want message %d missing alone", status.Failures, id)
	}
	if response, body := restored.request(http.MethodGet, path, "", token); response.StatusCode != http.StatusOK {
		t.Errorf("GET %s = %d %s, want the message's history", path, response.StatusCode, body)
	}
	if status, body := postDeletion(t, restored.baseURL, token, path+"/delete", `{"request_id":"restored-deletion-key-0001"}`); status != http.StatusAccepted {
		t.Fatalf("the deletion = %d %s", status, body)
	}
	for name, status := range map[string]statusAnswer{"the deletion": restored.status(token), "the next check": restored.checkIntegrity(token)} {
		if len(status.Failures) != 0 || status.MissingOriginalTotal != 0 || status.Integrity.Counts != (integrityCounts{}) {
			t.Errorf("after %s the status shows %+v with %+v, want no finding", name, status.Failures, status.Integrity.Counts)
		}
	}
}

// No command uses a directory that an unfinished restore left, so none
// creates a catalog there that a later restore would refuse to replace.
func TestUnfinishedRestoreRefusesEveryCommand(t *testing.T) {
	tarFile := writeArchiveFile(t, "mail.tar", testutil.NewTar(t).File("a.eml", archivedMail(1, "x")).Bytes())
	for _, tt := range []struct {
		name  string
		args  func(dir string) []string
		stdin string
	}{
		{"account create", func(dir string) []string { return []string{"account", "create", "--data-dir", dir, adminAddress} }, accountPassword + "\n"},
		{"account set-password", func(dir string) []string { return []string{"account", "set-password", "--data-dir", dir, adminAddress} }, accountPassword + "\n"},
		{"account disable", func(dir string) []string { return []string{"account", "disable", "--data-dir", dir, adminAddress} }, ""},
		{"account enable", func(dir string) []string { return []string{"account", "enable", "--data-dir", dir, adminAddress} }, ""},
		{"import", func(dir string) []string {
			return []string{"import", "--data-dir", dir, "--source", importLabel, tarFile}
		}, ""},
		{"backup", func(dir string) []string { return []string{"backup", "--data-dir", dir, "--stdout"} }, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := unfinishedRestore(t)
			runCLI(t, cliOpts{args: tt.args(dir), stdin: tt.stdin}).assertEnded(t, 1, "", wantUnfinished)
			assertOnlyMarker(t, dir)
		})
	}

	t.Run("serve", func(t *testing.T) {
		dir := unfinishedRestore(t)
		result := runCLI(t, cliOpts{args: []string{"serve", "--data-dir", dir, "--listen", "127.0.0.1:0"}})
		assertRefusedUnfinished(t, result)
		assertOnlyMarker(t, dir)
	})
}

// unfinishedRestore is a directory that a stopped restore left: the marker
// and part of an archive.
func unfinishedRestore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".restore-in-progress"), []byte("unfinished"), 0o600); err != nil {
		t.Fatal(err)
	}
	seedBlob(t, dir, archivedMail(1, "x"))
	return dir
}

// assertOnlyMarker checks that a refusal added nothing to an unfinished
// restore.
func assertOnlyMarker(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, []string{".restore-in-progress", "blobs"}) {
		t.Errorf("the directory holds %v, want only the marker and blobs/", names)
	}
}

// assertRefusedUnfinished checks that serve refused an unfinished restore at
// start, as a storage failure.
func assertRefusedUnfinished(t *testing.T, result cliResult) {
	t.Helper()
	if result.code != 1 {
		t.Fatalf("serve = %d, want 1:\n%s", result.code, result.stderr)
	}
	for _, entry := range logEntries(t, result.stderr) {
		if entry["msg"] == "startup failed" && entry["cause"] == "storage" &&
			strings.Contains(fmt.Sprint(entry["error"]), "unfinished restore") {
			return
		}
	}
	t.Errorf("serve didn't log a storage failure naming the unfinished restore:\n%s", result.stderr)
}
