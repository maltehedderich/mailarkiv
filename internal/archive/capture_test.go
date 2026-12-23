package archive

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

var testNow = time.Date(2026, 11, 6, 15, 50, 52, 123_000_000, time.UTC)

type fixture struct {
	archive *Archive
	db      *sqlitedb.DB
	status  *opstatus.Status
	dataDir string
	log     *testutil.LockedBuffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	logger, log := testutil.NewLogger()
	clock := func() time.Time { return testNow }
	status := opstatus.New(logger, clock)
	archive, err := Open(dataDir, db, status, logger, clock)
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{archive: archive, db: db, status: status, dataDir: dataDir, log: log}
}

const account = "admin@example.test"

func name(s string) *string { return &s }

func (f *fixture) importBytes(t *testing.T, body []byte, fileName *string) Result {
	t.Helper()
	result, err := f.archive.Import(context.Background(), bytes.NewReader(body), ImportMeta{AccountEmail: account, FileName: fileName})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	return result
}

// files lists every regular file under dir, relative to it.
func files(t *testing.T, dir string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			relative, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			found = append(found, filepath.ToSlash(relative))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(found)
	return found
}

func (f *fixture) assertTempEmpty(t *testing.T) {
	t.Helper()
	if left := files(t, filepath.Join(f.dataDir, "tmp")); len(left) != 0 {
		t.Errorf("tmp/ holds %v, want nothing", left)
	}
}

func (f *fixture) count(t *testing.T, query string) int {
	t.Helper()
	var n int
	if err := f.db.Reader.QueryRow(query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (f *fixture) assertNothingStored(t *testing.T) {
	t.Helper()
	f.assertTempEmpty(t)
	if blobs := files(t, filepath.Join(f.dataDir, "blobs")); len(blobs) != 0 {
		t.Errorf("blobs/ holds %v, want nothing", blobs)
	}
	if n := f.count(t, "SELECT COUNT(*) FROM message"); n != 0 {
		t.Errorf("message rows = %d, want 0", n)
	}
	if n := f.count(t, "SELECT COUNT(*) FROM source_observation"); n != 0 {
		t.Errorf("source_observation rows = %d, want 0", n)
	}
}

func blobPath(hash string) string {
	return "blobs/" + hash[0:2] + "/" + hash[2:4] + "/" + hash
}

func TestImportNewBytes(t *testing.T) {
	f := newFixture(t)
	body := []byte("From: sender@example.test\r\nSubject: Invoice\r\n\r\nBody\r\n")
	hash := testutil.SHA256Hex(body)

	result := f.importBytes(t, body, name("invoice.eml"))

	stored, ok := result.(Stored)
	if !ok || stored.Outcome != Archived {
		t.Fatalf("result = %#v, want Stored with Archived", result)
	}
	want := Message{
		ID:               stored.Message.ID,
		ContentHash:      hash,
		Size:             int64(len(body)),
		Latest:           ImportEntry{ObservedAt: testNow, AccountEmail: account, FileName: name("invoice.eml")},
		ObservationCount: 1,
	}
	if stored.Message.ID <= 0 || !equalMessages(stored.Message, want) {
		t.Errorf("message = %+v, want %+v", stored.Message, want)
	}

	got, err := os.ReadFile(filepath.Join(f.dataDir, blobPath(hash)))
	if err != nil {
		t.Fatalf("the blob isn't at blobs/ab/cd/<hash>: %v", err)
	}
	if !bytes.Equal(got, body) {
		t.Errorf("the blob holds %q, want the exact bytes", got)
	}
	if blobs := files(t, filepath.Join(f.dataDir, "blobs")); len(blobs) != 1 {
		t.Errorf("blobs/ holds %v, want one file", blobs)
	}
	f.assertTempEmpty(t)

	if n := f.count(t, "SELECT COUNT(*) FROM message"); n != 1 {
		t.Errorf("message rows = %d, want 1", n)
	}
	if n := f.count(t, "SELECT COUNT(*) FROM message WHERE latest_observation_id IS NULL"); n != 0 {
		t.Errorf("%d committed message rows have a NULL latest_observation_id", n)
	}
	var sourceType, accountEmail string
	var fileName sql.NullString
	var observedAt int64
	err = f.db.Reader.QueryRow(
		"SELECT source_type, observed_at, account_email, file_name FROM source_observation").
		Scan(&sourceType, &observedAt, &accountEmail, &fileName)
	if err != nil {
		t.Fatal(err)
	}
	if sourceType != "manual_import" || observedAt != testNow.UnixMilli() || accountEmail != account ||
		fileName.String != "invoice.eml" {
		t.Errorf("observation = %s, %d, %s, %v", sourceType, observedAt, accountEmail, fileName)
	}

	if failures := f.status.Snapshot().Failures; len(failures) != 0 {
		t.Errorf("failure events = %v, want none", failures)
	}
}

func equalMessages(a, b Message) bool {
	return a.ID == b.ID && a.ContentHash == b.ContentHash && a.Size == b.Size &&
		sameEntry(a.Latest, b.Latest) && a.ObservationCount == b.ObservationCount
}

// latestImport is a message's latest entry, which the test expects to be an
// import.
func latestImport(t *testing.T, m Message) ImportEntry {
	t.Helper()
	entry, ok := m.Latest.(ImportEntry)
	if !ok {
		t.Fatalf("latest entry = %#v, want an import", m.Latest)
	}
	return entry
}

func TestImportWithNoFileName(t *testing.T) {
	f := newFixture(t)
	result := f.importBytes(t, []byte("Subject: x\n"), nil)

	stored, ok := result.(Stored)
	if !ok || latestImport(t, stored.Message).FileName != nil {
		t.Fatalf("result = %#v, want Stored with no file name", result)
	}
	if n := f.count(t, "SELECT COUNT(*) FROM source_observation WHERE file_name IS NULL"); n != 1 {
		t.Errorf("observations with a NULL file_name = %d, want 1", n)
	}
}

func TestImportSameBytesAgain(t *testing.T) {
	f := newFixture(t)
	body := []byte("Subject: twice\n\nbody\n")
	first := f.importBytes(t, body, name("first.eml")).(Stored)

	result := f.importBytes(t, body, name("second.eml"))

	stored, ok := result.(Stored)
	if !ok || stored.Outcome != AlreadyArchived {
		t.Fatalf("result = %#v, want Stored with AlreadyArchived", result)
	}
	if stored.Message.ID != first.Message.ID || stored.Message.ObservationCount != 2 ||
		!equalNames(latestImport(t, stored.Message).FileName, name("second.eml")) {
		t.Errorf("message = %+v, want the first ID, a count of 2, and the latest name", stored.Message)
	}
	if blobs := files(t, filepath.Join(f.dataDir, "blobs")); len(blobs) != 1 {
		t.Errorf("blobs/ holds %v, want one file", blobs)
	}
	f.assertTempEmpty(t)
}

// A supplied name is text in the catalog and never reaches a path.
func TestHostileFileNames(t *testing.T) {
	f := newFixture(t)
	names := []string{
		"../../etc/passwd",
		"<img src=x onerror=alert(1)>.eml",
		"invoice\u202egpj.eml",
		"/absolute/path.eml",
	}
	var wantFiles []string
	for i, hostile := range names {
		body := []byte("Subject: hostile " + string(rune('a'+i)) + "\n")
		f.importBytes(t, body, name(hostile))
		wantFiles = append(wantFiles, blobPath(testutil.SHA256Hex(body)))
	}

	var stored []string
	rows, err := f.db.Reader.Query("SELECT file_name FROM source_observation ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var fileName string
		if err := rows.Scan(&fileName); err != nil {
			t.Fatal(err)
		}
		stored = append(stored, fileName)
	}
	if !slices.Equal(stored, names) {
		t.Errorf("stored names = %q, want %q", stored, names)
	}

	slices.Sort(wantFiles)
	if got := files(t, filepath.Join(f.dataDir, "blobs")); !slices.Equal(got, stripBlobs(wantFiles)) {
		t.Errorf("blobs/ holds %v, want only the hash-named files %v", got, wantFiles)
	}
	parent := filepath.Dir(f.dataDir)
	for _, entry := range files(t, parent) {
		if !strings.HasPrefix(entry, "data/") {
			t.Errorf("a file appeared outside the data directory: %s", entry)
		}
	}
}

func stripBlobs(paths []string) []string {
	stripped := make([]string, len(paths))
	for i, path := range paths {
		stripped[i] = strings.TrimPrefix(path, "blobs/")
	}
	return stripped
}

// endTracker reports whether the reader reached the end of its bytes.
type endTracker struct {
	reader  io.Reader
	reached bool
}

func (e *endTracker) Read(p []byte) (int, error) {
	n, err := e.reader.Read(p)
	if errors.Is(err, io.EOF) {
		e.reached = true
	}
	return n, err
}

// Refused files store nothing. The server reads the rest of the body first, so
// the browser gets the answer instead of a reset (research.md).
func TestRefusedFileStoresNothing(t *testing.T) {
	tests := []struct {
		name string
		body []byte
		want Reason
	}{
		{"empty", nil, EmptyFile},
		{"PDF", append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte{0xab}, 200_000)...), NoMailHeader},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			body := &endTracker{reader: bytes.NewReader(tt.body)}

			result, err := f.archive.Import(context.Background(), body, ImportMeta{AccountEmail: account, FileName: name("x.eml")})
			if err != nil {
				t.Fatal(err)
			}
			if refused, ok := result.(Refused); !ok || refused.Reason != tt.want {
				t.Fatalf("result = %#v, want Refused with %v", result, tt.want)
			}
			if !body.reached {
				t.Error("the rest of the body wasn't read")
			}
			f.assertNothingStored(t)
			if failures := f.status.Snapshot().Failures; len(failures) != 0 {
				t.Errorf("failure events = %v, want none", failures)
			}
		})
	}
}

// generated is a mail-shaped body of exactly size bytes that is never held in
// memory whole.
type generated struct {
	remaining int64
	head      []byte
}

// generatedFill is copied in blocks. A loop over single bytes takes seconds
// for 150 MB under the race detector.
var generatedFill = bytes.Repeat([]byte{'x'}, 64<<10)

func newGenerated(size int64) *generated {
	return &generated{remaining: size, head: []byte("Subject: large\r\n\r\n")}
}

func (g *generated) Read(p []byte) (int, error) {
	if g.remaining == 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > g.remaining {
		p = p[:g.remaining]
	}
	n := copy(p, g.head)
	g.head = g.head[n:]
	for n < len(p) {
		n += copy(p[n:], generatedFill)
	}
	g.remaining -= int64(len(p))
	return len(p), nil
}

func TestOverLimitBodyIsRefused(t *testing.T) {
	f := newFixture(t)
	result, err := f.archive.Import(context.Background(), newGenerated(MaxSize+1), ImportMeta{AccountEmail: account})
	if err != nil {
		t.Fatal(err)
	}
	if refused, ok := result.(Refused); !ok || refused.Reason != TooLarge {
		t.Fatalf("result = %#v, want Refused with TooLarge", result)
	}
	f.assertNothingStored(t)
}

// failingReader gives some bytes, then an error, as a dropped connection does.
type failingReader struct {
	body io.Reader
}

var errConnectionDropped = errors.New("connection dropped")

func (r *failingReader) Read(p []byte) (int, error) {
	n, err := r.body.Read(p)
	if errors.Is(err, io.EOF) {
		return n, errConnectionDropped
	}
	return n, err
}

// A body that ends early is no failure event: the administrator who sent it
// sees Unconfirmed.
func TestDroppedBodyLeavesNothing(t *testing.T) {
	for _, size := range []int{100, 300_000} {
		f := newFixture(t)
		body := append([]byte("Subject: dropped\r\n\r\n"), bytes.Repeat([]byte("y"), size)...)

		result, err := f.archive.Import(context.Background(), &failingReader{bytes.NewReader(body)}, ImportMeta{AccountEmail: account})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := result.(Dropped); !ok {
			t.Fatalf("result = %#v, want Dropped", result)
		}
		f.assertNothingStored(t)
		if failures := f.status.Snapshot().Failures; len(failures) != 0 {
			t.Errorf("failure events = %v, want none", failures)
		}
	}
}

func (f *fixture) assertOneFailure(t *testing.T, want opstatus.Category) opstatus.FailureEvent {
	t.Helper()
	failures := f.status.Snapshot().Failures
	if len(failures) != 1 || failures[0].Category != want {
		t.Fatalf("failure events = %+v, want one %v", failures, want)
	}
	var logged bool
	for line := range strings.Lines(f.log.String()) {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line isn't JSON: %q", line)
		}
		if entry["category"] == want.String() {
			logged = true
		}
	}
	if !logged {
		t.Errorf("no log line has category %v:\n%s", want, f.log.String())
	}
	return failures[0]
}

func (f *fixture) assertNothingListed(t *testing.T) {
	t.Helper()
	page, err := f.archive.List(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 0 || len(page.Items) != 0 {
		t.Errorf("list = %+v, want nothing", page)
	}
}

func TestStorageWriteFailure(t *testing.T) {
	f := newFixture(t)
	tmp := filepath.Join(f.dataDir, "tmp")
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	// A plain file where the directory belongs fails even for root.
	if err := os.WriteFile(tmp, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	result := f.importBytes(t, []byte("Subject: x\n"), name("x.eml"))

	if failed, ok := result.(Failed); !ok || failed.Category != opstatus.StorageWriteFailed {
		t.Fatalf("result = %#v, want Failed with storage_write_failed", result)
	}
	f.assertOneFailure(t, opstatus.StorageWriteFailed)
	f.assertNothingListed(t)
	if blobs := files(t, filepath.Join(f.dataDir, "blobs")); len(blobs) != 0 {
		t.Errorf("blobs/ holds %v, want nothing", blobs)
	}
}

// The original was stored, so it stays, and the next start lists it as
// unreferenced after the catalog write fails.
func TestCatalogWriteFailure(t *testing.T) {
	f := newFixture(t)
	if err := f.db.Writer.Close(); err != nil {
		t.Fatal(err)
	}
	body := []byte("Subject: catalog\n")
	hash := testutil.SHA256Hex(body)

	result := f.importBytes(t, body, name("x.eml"))

	if failed, ok := result.(Failed); !ok || failed.Category != opstatus.CatalogWriteFailed {
		t.Fatalf("result = %#v, want Failed with catalog_write_failed", result)
	}
	event := f.assertOneFailure(t, opstatus.CatalogWriteFailed)
	if event.ContentHash == nil || *event.ContentHash != hash {
		t.Errorf("event content hash = %v, want %s", event.ContentHash, hash)
	}
	if _, err := os.Stat(filepath.Join(f.dataDir, blobPath(hash))); err != nil {
		t.Errorf("the blob wasn't kept: %v", err)
	}
	f.assertTempEmpty(t)
	f.assertNothingListed(t)
}

// Cover all reachable combinations of catalog and blob state. A row appearing
// between the first read and commit requires concurrent imports; exercising
// those states directly avoids relying on timing here.
func TestDecideOutcome(t *testing.T) {
	tests := []struct {
		rowBefore   bool
		rowAtCommit bool
		blob        blobState
		outcome     Outcome
		event       opstatus.Category
	}{
		{false, false, blobAbsent, Archived, noEvent},
		{false, false, blobMatching, Archived, noEvent},
		{false, false, blobNotMatching, Archived, opstatus.StoredOriginalDamaged},
		// Two imports of new bytes both found no blob, and the other committed
		// first. Nothing went missing.
		{false, true, blobAbsent, AlreadyArchived, noEvent},
		{false, true, blobMatching, AlreadyArchived, noEvent},
		{true, true, blobMatching, AlreadyArchived, noEvent},
		{true, true, blobAbsent, Restored, opstatus.StoredOriginalMissing},
		{false, true, blobNotMatching, Restored, opstatus.StoredOriginalDamaged},
		{true, true, blobNotMatching, Restored, opstatus.StoredOriginalDamaged},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("before=%t commit=%t blob=%s", tt.rowBefore, tt.rowAtCommit, tt.blob.name), func(t *testing.T) {
			outcome, event := decideOutcome(tt.rowBefore, tt.rowAtCommit, tt.blob)
			if outcome != tt.outcome {
				t.Errorf("outcome = %q, want %q", outcome, tt.outcome)
			}
			if event != tt.event {
				t.Errorf("event = %q, want %q", event, tt.event)
			}
		})
	}
}

// assertArchiveTimes checks the columns capture sets on a message: both
// times at, and waiting to be processed.
func (f *fixture) assertArchiveTimes(t *testing.T, messageID int64, at time.Time) {
	t.Helper()
	var firstArchived, listDate int64
	var state string
	var seq sql.NullInt64
	err := f.db.Reader.QueryRow(
		"SELECT first_archived_at, list_date, processing_state, processed_seq FROM message WHERE id = ?",
		messageID).Scan(&firstArchived, &listDate, &state, &seq)
	if err != nil {
		t.Fatal(err)
	}
	want := at.UnixMilli()
	if firstArchived != want || listDate != want || state != "not_processed" || seq.Valid {
		t.Errorf("message %d: first_archived_at %d, list_date %d, %s, processed_seq %v; want %d, %d, not_processed, NULL",
			messageID, firstArchived, listDate, state, seq, want, want)
	}
}

// Until processing reads a message, it is dated by its first entry. Importing
// the same bytes later adds an entry and changes neither time.
func TestImportSetsTheFirstArchiveTime(t *testing.T) {
	f := newFixture(t)
	body := []byte("Subject: Dated\r\n\r\nBody\r\n")

	stored, ok := f.importBytes(t, body, name("first.eml")).(Stored)
	if !ok || stored.Outcome != Archived {
		t.Fatalf("first import = %#v, want Stored with Archived", stored)
	}
	f.assertArchiveTimes(t, stored.Message.ID, testNow)

	f.archive.now = func() time.Time { return testNow.Add(time.Hour) }
	again, ok := f.importBytes(t, body, name("again.eml")).(Stored)
	if !ok || again.Outcome != AlreadyArchived || again.Message.ID != stored.Message.ID {
		t.Fatalf("second import = %#v, want Stored with AlreadyArchived for message %d", again, stored.Message.ID)
	}
	f.assertArchiveTimes(t, stored.Message.ID, testNow)
}

// Importing the bytes of a missing, damaged, or unreferenced original again
// takes it off the status. An import that finds damage nobody had noticed
// lists it as restored.
func TestImportClearsFindings(t *testing.T) {
	f := newFixture(t)
	mail := func(subject string) []byte { return []byte("Subject: " + subject + "\r\n\r\nbody") }
	var messages []Message
	for _, subject := range []string{"missing", "damaged", "copied back", "unnoticed"} {
		messages = append(messages, f.importBytes(t, mail(subject), nil).(Stored).Message)
	}
	f.removeOriginal(t, messages[0])
	f.damage(t, messages[1])
	f.removeOriginal(t, messages[2])
	f.seed(t, blobPath(testutil.SHA256Hex(mail("unreferenced"))), mail("unreferenced"))
	assertFinished(t, f.check(t), opstatus.IntegrityCounts{MissingOriginal: 2, DamagedOriginal: 1, UnreferencedOriginal: 1})
	// The operator put this one back by hand before the import.
	f.seed(t, blobPath(messages[2].ContentHash), mail("copied back"))

	left := 4
	for _, tt := range []struct {
		subject string
		outcome Outcome
	}{
		{"missing", Restored}, {"damaged", Restored}, {"copied back", AlreadyArchived}, {"unreferenced", Archived},
	} {
		if stored, ok := f.importBytes(t, mail(tt.subject), nil).(Stored); !ok || stored.Outcome != tt.outcome {
			t.Errorf("importing the %s original = %+v, want %s", tt.subject, stored, tt.outcome)
		}
		left--
		if got := f.status.ProblemCount(); got != left {
			t.Errorf("problem count after importing the %s original = %d, want %d", tt.subject, got, left)
		}
	}
	f.assertNoFailures(t)
	f.assertUnreferenced(t)
	if counts := f.status.Snapshot().Integrity.Counts; counts != (opstatus.IntegrityCounts{}) {
		t.Errorf("the check's counts = %+v, want none left", counts)
	}

	f.removeOriginal(t, messages[3])
	f.importBytes(t, mail("unnoticed"), nil)
	if event := f.assertOneFailure(t, opstatus.StoredOriginalMissing); !event.Restored || *event.MessageID != messages[3].ID {
		t.Errorf("the unnoticed one is listed as %+v, want restored", event)
	}
}
