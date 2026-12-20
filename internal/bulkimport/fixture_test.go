package bulkimport

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

var testNow = time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

const testLabel = "MailArchiva"

// fixture is a real archive on a data directory two levels inside root, so
// an entry name used as a path relative to the data directory or anything in
// it would land under root. Nothing but the catalog, blobs/, and tmp/ may
// appear there.
type fixture struct {
	archive *archive.Archive
	root    string
	dataDir string
	log     *testutil.LockedBuffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	dataDir := filepath.Join(root, "outer", "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	logger, log := testutil.NewLogger()
	clock := func() time.Time { return testNow }
	originals, err := archive.Open(dataDir, db, opstatus.New(logger, clock), logger, clock)
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{archive: originals, root: root, dataDir: dataDir, log: log}
}

// importFile opens and checks path, and runs the import with a clock that
// stands still.
func (f *fixture) importFile(t *testing.T, path string) Report {
	t.Helper()
	file, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer file.Close()
	if err := file.Check(); err != nil {
		t.Fatalf("Check: %v", err)
	}
	return f.run(t, context.Background(), file)
}

func (f *fixture) run(t *testing.T, ctx context.Context, file *File) Report {
	t.Helper()
	label, err := ParseSourceLabel(testLabel)
	if err != nil {
		t.Fatal(err)
	}
	return Run(ctx, f.archive, file, label, func() time.Time { return testNow }, func(Counts) {
		t.Error("progress was called, but the clock stands still")
	})
}

// messages returns every message in the catalog, by content hash.
func (f *fixture) messages(t *testing.T) map[string]archive.Message {
	t.Helper()
	found := map[string]archive.Message{}
	for page := 1; ; page++ {
		listed, err := f.archive.List(context.Background(), page)
		if err != nil {
			t.Fatal(err)
		}
		for _, message := range listed.Items {
			found[message.ContentHash] = message
		}
		if len(listed.Items) < archive.PageSize {
			if len(found) != listed.Total {
				t.Fatalf("listed %d messages, but the total is %d", len(found), listed.Total)
			}
			return found
		}
	}
}

// archiveImports returns a message's archive import entries.
func (f *fixture) archiveImports(t *testing.T, id int64) []archive.ArchiveImportEntry {
	t.Helper()
	history, err := f.archive.History(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var entries []archive.ArchiveImportEntry
	for _, entry := range history.Entries {
		if imported, ok := entry.(archive.ArchiveImportEntry); ok {
			entries = append(entries, imported)
		}
	}
	return entries
}

// assertImportedOnce checks that content is one message, stored byte for
// byte, with one archive import entry that records entryPath.
func (f *fixture) assertImportedOnce(t *testing.T, messages map[string]archive.Message, content []byte, archiveName, entryPath string) {
	t.Helper()
	hash := testutil.SHA256Hex(content)
	message, ok := messages[hash]
	if !ok {
		t.Errorf("no message holds the bytes of %q", entryPath)
		return
	}
	f.assertBlob(t, hash, content)
	want := []archive.ArchiveImportEntry{{ObservedAt: testNow, SourceLabel: testLabel, ArchiveName: archiveName, EntryPath: entryPath}}
	if got := f.archiveImports(t, message.ID); !slices.Equal(got, want) {
		t.Errorf("archive import entries of %q = %+v, want %+v", entryPath, got, want)
	}
}

func (f *fixture) assertBlob(t *testing.T, hash string, content []byte) {
	t.Helper()
	stored, err := os.ReadFile(f.blobPath(hash))
	if err != nil {
		t.Errorf("the stored original: %v", err)
		return
	}
	if testutil.SHA256Hex(stored) != hash || !bytes.Equal(stored, content) {
		t.Errorf("the stored original differs from the entry (%d bytes, want %d)", len(stored), len(content))
	}
}

func (f *fixture) blobPath(hash string) string {
	return filepath.Join(f.dataDir, "blobs", hash[0:2], hash[2:4], hash)
}

func (f *fixture) assertNoBlob(t *testing.T, content []byte) {
	t.Helper()
	if _, err := os.Stat(f.blobPath(testutil.SHA256Hex(content))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a blob holds bytes that weren't stored: %v", err)
	}
}

func (f *fixture) blobCount(t *testing.T) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(filepath.Join(f.dataDir, "blobs"), func(_ string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			n++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (f *fixture) assertNoTempFiles(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(f.dataDir, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("tmp/ holds %d files, want none", len(entries))
	}
}

// message is a small synthetic message. Each n gives different bytes.
func message(n int) []byte {
	return fmt.Appendf(nil, "From: sender@example.test\r\nTo: admin@example.test\r\nSubject: Message %d\r\n\r\nBody %d.\r\n", n, n)
}

func assertCounts(t *testing.T, got Report, want Counts) {
	t.Helper()
	if got.Counts != want {
		t.Errorf("counts = %+v, want %+v", got.Counts, want)
	}
	if kept := min(got.Counts.Rejected, maxRejectionsKept); len(got.Rejected) != kept {
		t.Errorf("%d rejections kept of %d counted, want %d", len(got.Rejected), got.Counts.Rejected, kept)
	}
}

func assertNoStop(t *testing.T, got Report) {
	t.Helper()
	if got.Stop != nil {
		t.Errorf("stop = %s at %v: %v, want none", got.Stop.Reason, entryPathOf(got.Stop), got.Stop.Err)
	}
}

// assertStop checks the stop. An empty entryPath means no entry was in
// progress; a recorded entry path is never empty.
func assertStop(t *testing.T, got Report, reason StopReason, entryPath string) {
	t.Helper()
	if got.Stop == nil {
		t.Fatalf("the import finished, want a stop with %s", reason)
	}
	if got.Stop.Reason != reason || entryPathOf(got.Stop) != entryPath {
		t.Errorf("stop = %s at %q (%v), want %s at %q", got.Stop.Reason, entryPathOf(got.Stop), got.Stop.Err, reason, entryPath)
	}
}

func entryPathOf(stop *Stop) string {
	if stop.EntryPath == nil {
		return ""
	}
	return *stop.EntryPath
}

// writeArchive writes content to a new file named name and returns its path.
func writeArchive(t *testing.T, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// zipEntry is one entry for zipBytes. A raw entry's body is written as its
// stored data, with the header's sizes and CRC-32 as given.
type zipEntry struct {
	header zip.FileHeader
	body   []byte
	raw    bool
}

func zipped(name string, method uint16, body []byte) zipEntry {
	return zipEntry{header: zip.FileHeader{Name: name, Method: method}, body: body}
}

func zipBytes(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, entry := range entries {
		header := entry.header
		var writer io.Writer
		var err error
		if entry.raw {
			writer, err = w.CreateRaw(&header)
		} else {
			writer, err = w.CreateHeader(&header)
		}
		if err != nil {
			t.Fatalf("create %q: %v", header.Name, err)
		}
		if _, err := writer.Write(entry.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// storedRaw is a stored entry whose header holds these sizes and CRC-32,
// whatever the body is.
func storedRaw(name string, body []byte, crc uint32, uncompressed uint64) zipEntry {
	return zipEntry{
		header: zip.FileHeader{
			Name: name, Method: zip.Store, CRC32: crc,
			CompressedSize64: uint64(len(body)), UncompressedSize64: uncompressed,
		},
		body: body,
		raw:  true,
	}
}

// deflatedRaw is a deflated entry with a correct header, written raw so a
// test can change its stored bytes or its header.
func deflatedRaw(t *testing.T, name string, body []byte) zipEntry {
	t.Helper()
	var compressed bytes.Buffer
	w, err := flate.NewWriter(&compressed, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return zipEntry{
		header: zip.FileHeader{
			Name: name, Method: zip.Deflate, CRC32: crc32.ChecksumIEEE(body),
			CompressedSize64: uint64(compressed.Len()), UncompressedSize64: uint64(len(body)),
		},
		body: compressed.Bytes(),
		raw:  true,
	}
}

// triggerAt is a stream that runs act once, right after a read first
// reaches offset.
type triggerAt struct {
	r      io.Reader
	offset int64
	read   int64
	act    func()
}

func (s *triggerAt) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.read += int64(n)
	if s.act != nil && s.read >= s.offset {
		s.act()
		s.act = nil
	}
	return n, err
}

// stepClock advances step at each reading.
func stepClock(step time.Duration) func() time.Time {
	at := testNow
	return func() time.Time {
		at = at.Add(step)
		return at
	}
}
