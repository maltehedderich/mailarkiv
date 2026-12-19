package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/bulkimport"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

const importLabel = "MailArchiva"

// The command's own words, as the contract gives them.
const (
	wantLabelRefusal  = "Source labels must have 1 to 100 characters and no control characters.\n"
	wantNoArchive     = "That data directory holds no archive.\n"
	wantNotArchive    = "That file isn't a tar, tar.gz, or ZIP file.\n"
	wantZIPEndMissing = "That ZIP file can't be read. Its end is missing or damaged.\n"
	wantOpenFailed    = "The archive file couldn't be opened: "
	wantRunAgain      = "Run the same command again to continue. Entries already imported count as duplicates.\n"
	wantDamaged       = "The archive ends early or is damaged. Nothing was imported.\n"
	// A tar.gz file is read once to check it before anything is stored.
	wantChecking = "Checking the archive file…\n"
)

// importResult is how one run of the import command ended.
type importResult struct {
	code   int
	stdout string
	stderr string
	state  *os.ProcessState
}

// runImport runs binary's import command with args. faults, if set, is the
// MAILARKIV_FAULTS setting for the faults binary.
func runImport(t *testing.T, binary, faults string, args ...string) importResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), processTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, binary, append([]string{"import"}, args...)...)
	if faults != "" {
		cmd.Env = append(os.Environ(), "MAILARKIV_FAULTS="+faults)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("mailarkiv import %q didn't exit within %s:\n%s", args, processTimeout, stderr.String())
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("mailarkiv import %q: %v", args, err)
	}
	return importResult{code: cmd.ProcessState.ExitCode(), stdout: stdout.String(), stderr: stderr.String(), state: cmd.ProcessState}
}

// importFileInto runs the normal binary's import of path into dataDir.
func importFileInto(t *testing.T, dataDir, path string) importResult {
	t.Helper()
	return runImport(t, serverBinary, "", "--data-dir", dataDir, "--source", importLabel, path)
}

// assertEnded checks the exit code, stdout, and the text stderr holds for
// people. Its JSON log lines are left out of that text, and must parse.
func (r importResult) assertEnded(t *testing.T, code int, stdout, stderrText string) {
	t.Helper()
	if r.code != code {
		t.Errorf("exit = %d, want %d:\n%s", r.code, code, r.stderr)
	}
	if r.stdout != stdout {
		t.Errorf("stdout = %q, want %q", r.stdout, stdout)
	}
	if text := r.stderrText(t); text != stderrText {
		t.Errorf("stderr = %q, want %q", text, stderrText)
	}
}

// progressLine is the form of a progress line. Whether one appears depends
// on how fast the host stores entries, so stderrText checks its form and
// leaves it out.
var progressLine = regexp.MustCompile(`^So far: imported \d+, duplicates \d+, rejected \d+, ignored \d+\.\n$`)

func (r importResult) stderrText(t *testing.T) string {
	t.Helper()
	var text strings.Builder
	for line := range strings.Lines(r.stderr) {
		if strings.HasPrefix(line, "{") {
			logEntries(t, line)
			continue
		}
		if strings.HasPrefix(line, "So far: ") {
			if !progressLine.MatchString(line) {
				t.Errorf("progress line %q has the wrong form", line)
			}
			continue
		}
		text.WriteString(line)
	}
	return text.String()
}

// logText is stderr's JSON log lines.
func (r importResult) logText() string {
	var text strings.Builder
	for line := range strings.Lines(r.stderr) {
		if strings.HasPrefix(line, "{") {
			text.WriteString(line)
		}
	}
	return text.String()
}

// logged returns the categories of stderr's JSON log lines.
func (r importResult) logged(t *testing.T) []string {
	t.Helper()
	var categories []string
	for _, entry := range logEntries(t, r.logText()) {
		if category, ok := entry["category"].(string); ok {
			categories = append(categories, category)
		}
	}
	return categories
}

// counts is the report the command prints when no entry was rejected.
func counts(imported, duplicates, ignored int) string {
	return fmt.Sprintf("Imported:   %d\nDuplicates: %d\nRejected:   0\nIgnored:    %d\n", imported, duplicates, ignored)
}

// tarEntry is one entry of a test archive.
type tarEntry struct {
	name     string
	body     []byte
	typeflag byte
	linkname string
}

func regular(name string, body []byte) tarEntry {
	return tarEntry{name: name, body: body, typeflag: tar.TypeReg}
}

// tarOf writes entries as a tar and returns it with the offset each entry's
// header starts at.
func tarOf(t *testing.T, entries ...tarEntry) (content []byte, offsets []int) {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for _, entry := range entries {
		header := &tar.Header{Name: entry.name, Typeflag: entry.typeflag, Linkname: entry.linkname, Mode: 0o600}
		if entry.typeflag == tar.TypeReg {
			header.Size = int64(len(entry.body))
		}
		offsets = append(offsets, out.Len())
		if err := w.WriteHeader(header); err != nil {
			t.Fatalf("write the header of %q: %v", entry.name, err)
		}
		if _, err := w.Write(entry.body); err != nil {
			t.Fatal(err)
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes(), offsets
}

func gzipOf(t *testing.T, content []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	if _, err := w.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func tarGz(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	content, _ := tarOf(t, entries...)
	return gzipOf(t, content)
}

// writeArchiveFile writes content as name in a new directory and returns its
// path.
func writeArchiveFile(t *testing.T, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// archivedMail is a small synthetic message that processing reads, with word
// in its body. Each n gives different bytes.
func archivedMail(n int, word string) []byte {
	return fmt.Appendf(nil, "From: Bernd Weber <bernd@example.test>\r\nTo: admin@example.test\r\n"+
		"Subject: Archived %d\r\nDate: Mon, 2 Mar 2015 09:%02d:00 +0100\r\n\r\nArchived body %d with %s.\r\n", n, n, n, word)
}

// archiveImportRow is one archive import history entry, with its message's
// hash.
type archiveImportRow struct {
	hash, label, archiveName, entryPath string
}

// catalogCounts reads how many messages and history entries the catalog
// holds, and every archive import entry in the order they were added.
func catalogCounts(t *testing.T, dataDir string) (messages, observations int, imports []archiveImportRow) {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.Reader.QueryRowContext(ctx, "SELECT COUNT(*) FROM message").Scan(&messages); err != nil {
		t.Fatal(err)
	}
	if err := db.Reader.QueryRowContext(ctx, "SELECT COUNT(*) FROM source_observation").Scan(&observations); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Reader.QueryContext(ctx, `SELECT m.content_hash, o.source_label, o.archive_name, o.entry_path
		FROM source_observation o JOIN message m ON m.id = o.message_id
		WHERE o.source_type = 'archive_import' ORDER BY o.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var row archiveImportRow
		if err := rows.Scan(&row.hash, &row.label, &row.archiveName, &row.entryPath); err != nil {
			t.Fatal(err)
		}
		imports = append(imports, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return messages, observations, imports
}

// assertStored checks that each content is stored byte for byte, and that
// blobs/ holds nothing else.
func assertStored(t *testing.T, dataDir string, contents ...[]byte) {
	t.Helper()
	if blobs := blobFiles(t, dataDir); len(blobs) != len(contents) {
		t.Errorf("blobs/ holds %d files, want %d", len(blobs), len(contents))
	}
	for _, content := range contents {
		stored, err := os.ReadFile(blobPath(dataDir, contentHash(content)))
		if err != nil {
			t.Errorf("the stored original: %v", err)
			continue
		}
		if !bytes.Equal(stored, content) {
			t.Errorf("a stored original differs from its entry (%d bytes, want %d)", len(stored), len(content))
		}
	}
}

func TestImportBadArguments(t *testing.T) {
	for _, line := range []string{
		"  mailarkiv import --data-dir DIR --source LABEL FILE\n",
		"  --source LABEL   Label for an import's history entries, such as the archiver's name.\n",
	} {
		if !strings.Contains(usage, line) {
			t.Errorf("the usage text lacks %q", line)
		}
	}
	dataDir := filepath.Join(t.TempDir(), "data")
	file := writeArchiveFile(t, "mail.tar.gz", tarGz(t, regular("a.eml", archivedMail(1, "x"))))
	tests := []struct {
		name string
		args []string
	}{
		{"no data directory", []string{"--source", importLabel, file}},
		{"empty data directory", []string{"--data-dir", "", "--source", importLabel, file}},
		{"no source", []string{"--data-dir", dataDir, file}},
		{"empty source", []string{"--data-dir", dataDir, "--source", "", file}},
		{"no file", []string{"--data-dir", dataDir, "--source", importLabel}},
		{"two files", []string{"--data-dir", dataDir, "--source", importLabel, file, file}},
		{"unknown option", []string{"--data-dir", dataDir, "--source", importLabel, "--force", file}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runImport(t, serverBinary, "", tt.args...).assertEnded(t, 2, "", usage)
		})
	}
	if _, err := os.Stat(dataDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a usage error created the data directory: %v", err)
	}
}

// Each refusal comes before any entry is read, in the contract's order, and
// changes nothing.
func TestImportRefusals(t *testing.T) {
	archiveDir := t.TempDir()
	createAdmin(t, archiveDir)
	noCatalog := t.TempDir()
	missingDir := filepath.Join(t.TempDir(), "missing")
	good := writeArchiveFile(t, "mail.tar.gz", tarGz(t, regular("a.eml", archivedMail(1, "x"))))
	missingFile := filepath.Join(t.TempDir(), "missing.tar.gz")
	whole := zipFile(t, "a.eml", archivedMail(2, "x"))
	withoutEnd := writeArchiveFile(t, "mail.zip", whole[:bytes.Index(whole, []byte("PK\x01\x02"))])
	otherOwner := otherUsersDir(t)

	tests := []struct {
		name    string
		dataDir string
		label   string
		file    string
		want    string
	}{
		{"label with a control character", archiveDir, "Mail\x1bArchiva", good, wantLabelRefusal},
		{"label of 101 characters", archiveDir, strings.Repeat("a", 101), good, wantLabelRefusal},
		{"label of spaces", archiveDir, "   ", good, wantLabelRefusal},
		{"label before the data directory", missingDir, "Mail\x1bArchiva", missingFile, wantLabelRefusal},
		{"missing data directory", missingDir, importLabel, good, wantNoArchive},
		{"data directory before the file", missingDir, importLabel, missingFile, wantNoArchive},
		{"data directory without a catalog", noCatalog, importLabel, good, wantNoArchive},
		{"data directory owned by another user", otherOwner, importLabel, good, msgNotOwner + "\n"},
		{"one message", archiveDir, importLabel, writeArchiveFile(t, "mail.tar.gz", archivedMail(3, "x")), wantNotArchive},
		{"gzip of one message", archiveDir, importLabel, writeArchiveFile(t, "mail.eml.gz", gzipOf(t, archivedMail(3, "x"))), wantNotArchive},
		{"directory", archiveDir, importLabel, t.TempDir(), wantNotArchive},
		{"ZIP without its end", archiveDir, importLabel, withoutEnd, wantZIPEndMissing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runImport(t, serverBinary, "", "--data-dir", tt.dataDir, "--source", tt.label, tt.file).assertEnded(t, 1, "", tt.want)
		})
	}

	t.Run("missing file", func(t *testing.T) {
		result := importFileInto(t, archiveDir, missingFile)
		if result.code != 1 || result.stdout != "" || !strings.HasPrefix(result.stderr, wantOpenFailed) ||
			!strings.Contains(result.stderr, "no such file or directory") || strings.Count(result.stderr, "\n") != 1 {
			t.Errorf("exit %d, stdout %q, stderr %q; want 1, nothing, and one line saying the file is missing", result.code, result.stdout, result.stderr)
		}
	})
	t.Run("unreadable file", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads any file")
		}
		unreadable := writeArchiveFile(t, "mail.tar.gz", tarGz(t, regular("a.eml", archivedMail(4, "x"))))
		if err := os.Chmod(unreadable, 0); err != nil {
			t.Fatal(err)
		}
		result := importFileInto(t, archiveDir, unreadable)
		if result.code != 1 || result.stdout != "" || !strings.HasPrefix(result.stderr, wantOpenFailed) ||
			!strings.Contains(result.stderr, "permission denied") || strings.Count(result.stderr, "\n") != 1 {
			t.Errorf("exit %d, stdout %q, stderr %q; want 1, nothing, and one line saying permission is denied", result.code, result.stdout, result.stderr)
		}
	})

	if _, err := os.Stat(missingDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refusal created the data directory: %v", err)
	}
	if entries, err := os.ReadDir(noCatalog); err != nil || len(entries) != 0 {
		t.Errorf("a refusal wrote to a data directory with no catalog: %v, %v", entries, err)
	}
	if messages, observations, _ := catalogCounts(t, archiveDir); messages != 0 || observations != 0 {
		t.Errorf("after refusals the catalog holds %d messages and %d history entries, want none", messages, observations)
	}
	// Every refusal comes before the archive is opened, which creates these.
	for _, dir := range []string{"blobs", "tmp"} {
		if _, err := os.Stat(filepath.Join(archiveDir, dir)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("after refusals %s/ exists: %v", dir, err)
		}
	}
}

// otherUsersDir is a directory that another user owns: /, which root owns,
// or for root a new directory given to nobody.
func otherUsersDir(t *testing.T) string {
	t.Helper()
	if os.Geteuid() != 0 {
		return "/"
	}
	dir := t.TempDir()
	const nobody = 65534
	if err := os.Chown(dir, nobody, nobody); err != nil {
		t.Fatal(err)
	}
	return dir
}

func zipFile(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	entry, err := w.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// A finished import with rejections lists them, escaped for the terminal, and
// exits 3. A rerun archives nothing new and adds no history entries.
func TestImportReport(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	one, two, three := archivedMail(1, "x"), archivedMail(2, "x"), archivedMail(3, "x")
	path := writeArchiveFile(t, "mail.tar.gz", tarGz(t,
		tarEntry{name: "a/", typeflag: tar.TypeDir},
		regular("a/one.eml", one),
		regular("a/two.eml", two),
		regular("a/empty.eml", nil),
		regular("b/copy.eml", one),
		regular("notes.txt", two),
		tarEntry{name: "link.eml", typeflag: tar.TypeSymlink, linkname: "a/one.eml"},
		// ESC, CR, U+202E, and a backslash.
		regular("x/\x1b[31m\r\xe2\x80\xaeevil\\name.eml", []byte("This line is no header.\r\n")),
		regular("a/three.eml", three),
	))
	const rejected = "Rejected:   2\nIgnored:    2\n\nRejected entries:\n" +
		"  a/empty.eml: empty\n" +
		`  x/\u001B[31m\u000D\u202Eevil\\name.eml: no header line` + "\n"

	importFileInto(t, dataDir, path).assertEnded(t, 3, "Imported:   3\nDuplicates: 1\n"+rejected, wantChecking)

	assertStored(t, dataDir, one, two, three)
	assertNoTempFiles(t, dataDir)
	messages, observations, imports := catalogCounts(t, dataDir)
	want := []archiveImportRow{
		{contentHash(one), importLabel, "mail.tar.gz", "a/one.eml"},
		{contentHash(two), importLabel, "mail.tar.gz", "a/two.eml"},
		{contentHash(three), importLabel, "mail.tar.gz", "a/three.eml"},
	}
	if messages != 3 || observations != 3 || !slices.Equal(imports, want) {
		t.Errorf("the catalog holds %d messages, %d history entries, and imports %v; want 3, 3, and %v", messages, observations, imports, want)
	}

	importFileInto(t, dataDir, path).assertEnded(t, 3, "Imported:   0\nDuplicates: 4\n"+rejected, wantChecking)

	again, observationsAgain, importsAgain := catalogCounts(t, dataDir)
	if again != messages || observationsAgain != observations || !slices.Equal(importsAgain, want) {
		t.Errorf("a rerun changed the catalog to %d messages, %d history entries, and imports %v", again, observationsAgain, importsAgain)
	}
	assertStored(t, dataDir, one, two, three)
}

// The report lists the rejections the import kept, then how many it didn't.
func TestImportReportListsKeptRejections(t *testing.T) {
	kept := make([]bulkimport.Rejection, 1000)
	var listed strings.Builder
	for i := range kept {
		kept[i] = bulkimport.Rejection{EntryPath: fmt.Sprintf("a/%d.eml", i), Reason: bulkimport.Empty}
		fmt.Fprintf(&listed, "  a/%d.eml: empty\n", i)
	}
	tests := []struct {
		name     string
		rejected int
		last     string
	}{
		{"all kept", 1000, ""},
		{"some not kept", 2234, "  …and 1234 more.\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := bulkimport.Report{Counts: bulkimport.Counts{Imported: 2, Rejected: tt.rejected, Ignored: 1}, Rejected: kept}
			var out strings.Builder
			writeReport(&out, report)

			want := fmt.Sprintf("Imported:   2\nDuplicates: 0\nRejected:   %d\nIgnored:    1\n\nRejected entries:\n", tt.rejected) +
				listed.String() + tt.last
			if got := out.String(); got != want {
				t.Errorf("report = %d bytes ending %q, want %d bytes ending %q", len(got), lastLines(got), len(want), lastLines(want))
			}
		})
	}
}

// lastLines is the end of a long report.
func lastLines(report string) string {
	return report[max(0, len(report)-60):]
}

// With nothing rejected, an import exits 0, and so does its rerun, which
// archives nothing new. Labels compare exactly once trimmed, so another
// label adds its own history entries to the same messages.
func TestImportRerun(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	mail := [][]byte{archivedMail(1, "x"), archivedMail(2, "x"), archivedMail(3, "x")}
	var entries []tarEntry
	var want []archiveImportRow
	for i, content := range mail {
		name := fmt.Sprintf("%d.eml", i+1)
		entries = append(entries, regular(name, content))
		want = append(want, archiveImportRow{contentHash(content), importLabel, "mail.tar", name})
	}
	content, _ := tarOf(t, entries...)
	path := writeArchiveFile(t, "mail.tar", content)

	importFileInto(t, dataDir, path).assertEnded(t, 0, counts(3, 0, 0), "")
	importFileInto(t, dataDir, path).assertEnded(t, 0, counts(0, 3, 0), "")

	messages, observations, imports := catalogCounts(t, dataDir)
	if messages != 3 || observations != 3 || !slices.Equal(imports, want) {
		t.Errorf("after a rerun the catalog holds %d messages, %d history entries, and imports %v; want 3, 3, and %v", messages, observations, imports, want)
	}

	runImport(t, serverBinary, "", "--data-dir", dataDir, "--source", " mailarchiva\t", path).assertEnded(t, 0, counts(0, 3, 0), "")

	messages, observations, imports = catalogCounts(t, dataDir)
	for _, row := range want {
		row.label = "mailarchiva"
		want = append(want, row)
	}
	if messages != 3 || observations != 6 || !slices.Equal(imports, want) {
		t.Errorf("after another label the catalog holds %d messages, %d history entries, and imports %v; want 3, 6, and %v", messages, observations, imports, want)
	}
	assertStored(t, dataDir, mail...)
}

// A tar.gz is checked whole first, so a damaged one is refused with nothing
// stored. A plain tar has no checksum, so a cut one stops the import at the
// damage, with what came before kept, and the whole file finishes it.
func TestImportDamagedArchive(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	mail := [][]byte{archivedMail(1, "x"), append(archivedMail(2, "x"), bytes.Repeat([]byte("Line.\r\n"), 600)...), archivedMail(3, "x")}
	plain, offsets := tarOf(t, regular("m/1.eml", mail[0]), regular("m/\x1b2.eml", mail[1]), regular("m/3.eml", mail[2]))
	insideSecond := offsets[1] + 512 + 1000
	whole := gzipOf(t, plain)
	wrongChecksum := slices.Clone(whole)
	// The gzip trailer is the CRC-32 and then the length, 4 bytes each.
	wrongChecksum[len(wrongChecksum)-8] ^= 0xff

	for name, content := range map[string][]byte{
		"tar.gz with a wrong checksum": wrongChecksum,
		"tar.gz cut inside an entry":   gzipCutAt(t, plain, insideSecond),
	} {
		t.Run(name, func(t *testing.T) {
			importFileInto(t, dataDir, writeArchiveFile(t, "mail.tar.gz", content)).assertEnded(t, 1, "", wantChecking+wantDamaged)

			if messages, observations, _ := catalogCounts(t, dataDir); messages != 0 || observations != 0 {
				t.Errorf("the catalog holds %d messages and %d history entries, want none", messages, observations)
			}
			// The check comes before the archive is opened, which creates these.
			for _, dir := range []string{"blobs", "tmp"} {
				if _, err := os.Stat(filepath.Join(dataDir, dir)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s/ exists: %v", dir, err)
				}
			}
		})
	}

	t.Run("tar cut inside an entry", func(t *testing.T) {
		importFileInto(t, dataDir, writeArchiveFile(t, "mail.tar", plain[:insideSecond])).assertEnded(t, 1, counts(1, 0, 0),
			"The import stopped: the archive ends early or is damaged.\n"+`It stopped at m/\u001B2.eml.`+"\n"+wantRunAgain)

		assertStored(t, dataDir, mail[0])
		assertNoTempFiles(t, dataDir)

		importFileInto(t, dataDir, writeArchiveFile(t, "mail.tar", plain)).assertEnded(t, 0, counts(2, 1, 0), "")
		assertStored(t, dataDir, mail...)
	})
}

// gzipCutAt compresses content and cuts the result, so it decompresses to
// exactly content[:at] and then ends early.
func gzipCutAt(t *testing.T, content []byte, at int) []byte {
	t.Helper()
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	if _, err := w.Write(content[:at]); err != nil {
		t.Fatal(err)
	}
	// A flush makes everything written so far decodable on its own.
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// A storage failure stops the import at the entry it hit, says so in the
// contract's words, and is logged with its category. A normal rerun then
// archives everything.
func TestImportStorageFaults(t *testing.T) {
	tests := []struct {
		fault    string
		words    string
		category string
		// stored is whether the failure comes after the original is in place.
		stored bool
	}{
		{"temp-write=ENOSPC", "the data directory's disk is full", "storage_full", false},
		{"commit=EIO", "the catalog couldn't be written", "catalog_write_failed", true},
	}
	for _, tt := range tests {
		t.Run(tt.fault, func(t *testing.T) {
			dataDir := t.TempDir()
			createAdmin(t, dataDir)
			mail := [][]byte{archivedMail(1, "x"), archivedMail(2, "x")}
			path := writeArchiveFile(t, "mail.tar.gz", tarGz(t, regular("m/1.eml", mail[0]), regular("m/2.eml", mail[1])))

			result := runImport(t, faultsBinary, tt.fault, "--data-dir", dataDir, "--source", importLabel, path)

			result.assertEnded(t, 1, counts(0, 0, 0), wantChecking+"The import stopped: "+tt.words+".\nIt stopped at m/1.eml.\n"+wantRunAgain)
			if logged := result.logged(t); !slices.Equal(logged, []string{tt.category}) {
				t.Errorf("logged categories = %v, want %s:\n%s", logged, tt.category, result.stderr)
			}
			assertNoTempFiles(t, dataDir)
			if tt.stored {
				assertStored(t, dataDir, mail[0])
			} else {
				assertStored(t, dataDir)
			}
			if messages, observations, _ := catalogCounts(t, dataDir); messages != 0 || observations != 0 {
				t.Errorf("the catalog holds %d messages and %d history entries, want none", messages, observations)
			}

			importFileInto(t, dataDir, path).assertEnded(t, 0, counts(2, 0, 0), wantChecking)
			assertStored(t, dataDir, mail...)
		})
	}
}

// A running server lists, processes, and finds imported mail without a
// restart. Its export, imported into a new archive, gives the same messages.
func TestImportWhileServing(t *testing.T) {
	const word = "lagerbestandk8q2"
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	mail := [][]byte{archivedMail(1, word), archivedMail(2, word), archivedMail(3, word)}
	var entries []tarEntry
	for i, content := range mail {
		entries = append(entries, regular(fmt.Sprintf("%d.eml", i+1), content))
	}

	importFileInto(t, dataDir, writeArchiveFile(t, "mail.tar.gz", tarGz(t, entries...))).assertEnded(t, 0, counts(3, 0, 0), wantChecking)
	imported := time.Now()

	items, total := server.messages(token)
	var hashes []string
	var ids []int64
	for _, item := range items {
		hashes = append(hashes, item.ContentHash)
		ids = append(ids, item.ID)
	}
	slices.Sort(hashes)
	wantHashes := []string{contentHash(mail[0]), contentHash(mail[1]), contentHash(mail[2])}
	slices.Sort(wantHashes)
	if total != 3 || !slices.Equal(hashes, wantHashes) {
		t.Fatalf("the list holds %+v with total %d, want the 3 imported messages", items, total)
	}
	// Processing looks for new messages every 5 s while idle.
	for {
		items, _ = server.messages(token)
		processed := 0
		for _, item := range items {
			if item.Processing == "processed" {
				processed++
			}
		}
		if processed == len(mail) {
			break
		}
		if time.Since(imported) > 15*time.Second {
			t.Fatalf("15 s after the import the list holds %+v, want every message processed", items)
		}
		time.Sleep(200 * time.Millisecond)
	}
	server.waitForAllIndexed(token, word, len(mail))

	_, address := startExport(t, server, token, ids)
	exported := fetchExport(t, server, token, address)
	if code := server.stop(syscall.SIGTERM); code != 0 {
		t.Fatalf("exit = %d, want 0:\n%s", code, server.stderr())
	}

	fresh := t.TempDir()
	createAdmin(t, fresh)
	importFileInto(t, fresh, writeArchiveFile(t, "mailarkiv-export.zip", exported)).assertEnded(t, 0, counts(3, 0, 2), "")

	assertStored(t, fresh, mail...)
	messages, _, rows := catalogCounts(t, fresh)
	var paths []string
	for _, row := range rows {
		if row.label != importLabel || row.archiveName != "mailarkiv-export.zip" || row.entryPath != "messages/"+row.hash+".eml" {
			t.Errorf("history entry %+v, want label %s, the export's name, and messages/<hash>.eml", row, importLabel)
		}
		paths = append(paths, row.hash)
	}
	slices.Sort(paths)
	if messages != 3 || !slices.Equal(paths, wantHashes) {
		t.Errorf("the new archive holds %d messages with entries for %v, want the 3 exported", messages, paths)
	}
}

// SIGINT stops the import after the entry in progress, so each entry is
// either archived with its history entry or not read, and a rerun finishes.
func TestImportInterrupted(t *testing.T) {
	// Enough entries that the import still runs when the signal arrives.
	const total = 200
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	entries := make([]tarEntry, total)
	for i := range entries {
		entries[i] = regular(fmt.Sprintf("m/%d.eml", i+1), archivedMail(i+1, "x"))
	}
	path := writeArchiveFile(t, "mail.tar.gz", tarGz(t, entries...))
	ctx, cancel := context.WithTimeout(context.Background(), processTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, serverBinary, "import", "--data-dir", dataDir, "--source", importLabel, path)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	first := blobPath(dataDir, contentHash(entries[0].body))
	for {
		if _, err := os.Stat(first); err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("the first entry wasn't stored within %s", processTimeout)
		}
		time.Sleep(time.Millisecond)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || ctx.Err() != nil {
		t.Fatalf("the interrupted import ended with %v, want exit 1:\n%s", err, stderr.String())
	}
	result := importResult{code: cmd.ProcessState.ExitCode(), stdout: stdout.String(), stderr: stderr.String()}

	var imported int
	if _, err := fmt.Sscanf(result.stdout, "Imported:   %d\n", &imported); err != nil || imported < 1 || imported >= total {
		t.Fatalf("stdout = %q, want 1 to %d imported", result.stdout, total-1)
	}
	result.assertEnded(t, 1, counts(imported, 0, 0), wantChecking+"The import stopped: it was interrupted.\n"+wantRunAgain)
	assertNoTempFiles(t, dataDir)
	if messages, observations, _ := catalogCounts(t, dataDir); messages != imported || observations != imported {
		t.Errorf("the catalog holds %d messages and %d history entries, want %d each", messages, observations, imported)
	}
	if blobs := blobFiles(t, dataDir); len(blobs) != imported {
		t.Errorf("blobs/ holds %d files, want %d", len(blobs), imported)
	}

	importFileInto(t, dataDir, path).assertEnded(t, 0, counts(total-imported, imported, 0), wantChecking)
	if messages, observations, _ := catalogCounts(t, dataDir); messages != total || observations != total {
		t.Errorf("after a rerun the catalog holds %d messages and %d history entries, want %d each", messages, observations, total)
	}
}

func TestTerminalSafe(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "ab/cd/1234.eml", "ab/cd/1234.eml"},
		{"escape", "\x1b[2J", `\u001B[2J`},
		{"carriage return", "a\rb", `a\u000Db`},
		{"newline and tab", "a\n\tb", `a\u000A\u0009b`},
		{"NUL", "a\x00b", `a\u0000b`},
		{"DEL", "a\x7fb", `a\u007Fb`},
		{"C1 control", "a\xc2\x85b\xc2\x9bc", `a\u0085b\u009Bc`},
		{"right-to-left override", "a\xe2\x80\xaeb", `a\u202Eb`},
		{"arabic letter mark", "\xd8\x9c", `\u061C`},
		{"marks", "\xe2\x80\x8e\xe2\x80\x8f", `\u200E\u200F`},
		{"embeddings and overrides", "\xe2\x80\xaa\xe2\x80\xab\xe2\x80\xac\xe2\x80\xad", `\u202A\u202B\u202C\u202D`},
		{"isolates", "\xe2\x81\xa6\xe2\x81\xa7\xe2\x81\xa8\xe2\x81\xa9", `\u2066\u2067\u2068\u2069`},
		{"line and paragraph separators", "\xe2\x80\xa8\xe2\x80\xa9", `\u2028\u2029`},
		{"backslash", `a\b`, `a\\b`},
		{"an escape's text", `\u001B`, `\\u001B`},
		{"replacement character", "a\xef\xbf\xbdb", "a\xef\xbf\xbdb"},
		{"letters", "M\xc3\xa4rz/\xe4\xb8\xad.eml", "M\xc3\xa4rz/\xe4\xb8\xad.eml"},
		{"zero-width space", "a\xe2\x80\x8bb", "a\xe2\x80\x8bb"},
		{"invalid UTF-8", "a\xffb", "a\xef\xbf\xbdb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := terminalSafe(tt.in); got != tt.want {
				t.Errorf("terminalSafe(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// A host import of the same bytes, while a deletion from the message sheet
// waits for its original's cleanup, gives a new message. The restarted
// server's cleanup leaves the new message's original, which downloads byte
// for byte, the old ID stays unavailable, and recovery finds nothing
// unreferenced.
func TestHostImportDuringDeletionCleanup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	createAdmin(t, dir)
	content := indexMail("wiederholt")
	old := captureUnprocessed(t, dir, content)[0]
	faults := startFaultsWith(t, dir, "delete-after-index-ack=kill", "", nil)
	token := signInOverHTTP(t, faults.baseURL, adminAddress)
	faults.waitForAllIndexed(token, "wiederholt", 1)
	const key = "sheet-deletion-key-0001"
	if status, body := postDeletion(t, faults.baseURL, token, fmt.Sprintf("/api/messages/%d/delete", old), fmt.Sprintf(`{"request_id":%q}`, key)); status != 0 && status != 202 {
		t.Fatalf("the deletion = %d %s", status, body)
	}
	faults.waitForKill()
	if items, _ := deletionRecords(t, dir); len(items) != 1 || items[0].stage != "unlink" {
		t.Fatalf("after the crash the deletion is %+v, want waiting for cleanup", items)
	}

	archiveFile, _ := tarOf(t, regular("wiederholt.eml", content))
	if result := importFileInto(t, dir, writeArchiveFile(t, "wiederholt.tar", archiveFile)); result.code != 0 {
		t.Fatalf("the host import = %d:\n%s", result.code, result.stderr)
	}
	db, err := sqlitedb.Open(filepath.Join(dir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	var again int64
	err = db.Reader.QueryRow("SELECT id FROM message WHERE content_hash = ?", contentHash(content)).Scan(&again)
	db.Close()
	if err != nil || again == old {
		t.Fatalf("the imported message is %d, %v; want a new ID, not %d", again, err, old)
	}

	server := startServer(t, dir)
	token = signInOverHTTP(t, server.baseURL, adminAddress)
	deadline := time.Now().Add(processTimeout)
	for {
		status, body := operationSnapshot(t, server.baseURL, token, key)
		if status == 200 && strings.Contains(body, `"done":1`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the deletion = %d %s, want done", status, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if response, body := server.request("GET", fmt.Sprintf("/api/messages/%d/original", again), "", token); response.StatusCode != 200 || body != string(content) {
		t.Errorf("the new message's original = %d, %d bytes; want the imported bytes", response.StatusCode, len(body))
	}
	if response, body := server.request("GET", fmt.Sprintf("/api/messages/%d/original", old), "", token); response.StatusCode != 404 {
		t.Errorf("the old ID's original = %d %s, want 404", response.StatusCode, body)
	}
	server.waitForAllIndexed(token, "wiederholt", 1)
	status := server.status(token)
	if status.Recovery.UnreferencedFound != 0 || len(status.Unreferenced) != 0 || len(status.Failures) != 0 {
		t.Errorf("Status after the restart = %+v, want nothing unreferenced and no failures", status)
	}
}
