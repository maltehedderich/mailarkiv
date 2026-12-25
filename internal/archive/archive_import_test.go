package archive

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

const (
	mailArchiva = "MailArchiva"
	exportName  = "export.tar.gz"
)

func entryMeta(label, entryPath string) ArchiveImportMeta {
	return ArchiveImportMeta{SourceLabel: label, ArchiveName: exportName, EntryPath: entryPath}
}

func (f *fixture) storeEntry(t *testing.T, body []byte, meta ArchiveImportMeta) Result {
	t.Helper()
	result, err := f.archive.StoreArchiveEntry(context.Background(), bytes.NewReader(body), meta)
	if err != nil {
		t.Fatalf("StoreArchiveEntry: %v", err)
	}
	return result
}

// observation is every column of one source_observation row.
type observation struct {
	id, messageID, observedAt           int64
	sourceType                          string
	accountEmail, fileName              sql.NullString
	sourceID, folderID, receivedAt      sql.NullInt64
	sourceLabel, archiveName, entryPath sql.NullString
	smtpSourceID                        sql.NullInt64
	envelopeSender                      sql.NullString
}

const observationColumns = `id, message_id, observed_at, source_type, account_email, file_name,
	imap_source_id, imap_folder_id, received_at, source_label, archive_name, entry_path, smtp_source_id, envelope_sender`

func (o *observation) targets() []any {
	return []any{&o.id, &o.messageID, &o.observedAt, &o.sourceType, &o.accountEmail, &o.fileName,
		&o.sourceID, &o.folderID, &o.receivedAt, &o.sourceLabel, &o.archiveName, &o.entryPath,
		&o.smtpSourceID, &o.envelopeSender}
}

// readObservations returns every source_observation row, oldest first.
func readObservations(t *testing.T, db *sql.DB) []observation {
	t.Helper()
	rows, err := db.Query("SELECT " + observationColumns + " FROM source_observation ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var all []observation
	for rows.Next() {
		var o observation
		if err := rows.Scan(o.targets()...); err != nil {
			t.Fatal(err)
		}
		all = append(all, o)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return all
}

// observationsOf returns the message's source_observation rows, oldest first.
func observationsOf(t *testing.T, db *sql.DB, messageID int64) []observation {
	t.Helper()
	var found []observation
	for _, o := range readObservations(t, db) {
		if o.messageID == messageID {
			found = append(found, o)
		}
	}
	return found
}

func valid(s string) sql.NullString { return sql.NullString{String: s, Valid: true} }

// archiveObservation is the row an archive import at testNow leaves for the
// message, apart from its ID.
func archiveObservation(messageID int64, meta ArchiveImportMeta) observation {
	return observation{
		messageID:   messageID,
		observedAt:  testNow.UnixMilli(),
		sourceType:  "archive_import",
		sourceLabel: valid(meta.SourceLabel),
		archiveName: valid(meta.ArchiveName),
		entryPath:   valid(meta.EntryPath),
	}
}

func TestStoreArchiveEntryNewBytes(t *testing.T) {
	f := newFixture(t)
	body := []byte("From: sender@example.test\r\nSubject: Exported\r\n\r\nBody\r\n")
	hash := testutil.SHA256Hex(body)
	meta := entryMeta(mailArchiva, "ab/cd/1234.eml")

	result := f.storeEntry(t, body, meta)

	stored, ok := result.(Stored)
	if !ok || stored.Outcome != Archived {
		t.Fatalf("result = %#v, want Stored with Archived", result)
	}
	wantEntry := ArchiveImportEntry{ObservedAt: testNow, SourceLabel: mailArchiva, ArchiveName: exportName, EntryPath: "ab/cd/1234.eml"}
	want := Message{ID: stored.Message.ID, ContentHash: hash, Size: int64(len(body)), Latest: wantEntry, ObservationCount: 1}
	if stored.Message.ID <= 0 || !equalMessages(stored.Message, want) {
		t.Errorf("message = %+v, want %+v", stored.Message, want)
	}

	f.assertBytes(t, filepath.Join(f.dataDir, blobPath(hash)), body)
	if blobs := files(t, filepath.Join(f.dataDir, "blobs")); len(blobs) != 1 {
		t.Errorf("blobs/ holds %v, want one file", blobs)
	}
	f.assertTempEmpty(t)
	f.assertArchiveTimes(t, stored.Message.ID, testNow)

	rows := readObservations(t, f.db.Reader)
	if len(rows) != 1 {
		t.Fatalf("observations = %+v, want one", rows)
	}
	wantRow := archiveObservation(stored.Message.ID, meta)
	wantRow.id = rows[0].id
	if rows[0] != wantRow {
		t.Errorf("observation = %+v, want %+v", rows[0], wantRow)
	}
	if latest := f.latestObservationID(t, stored.Message.ID); latest != rows[0].id {
		t.Errorf("latest_observation_id = %d, want the entry %d", latest, rows[0].id)
	}

	history, err := f.archive.History(context.Background(), stored.Message.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(history.Entries) != 1 || !sameEntry(history.Entries[0], wantEntry) {
		t.Errorf("history = %+v, want %+v", history.Entries, wantEntry)
	}
	page, err := f.archive.List(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Items) != 1 || !equalMessages(page.Items[0], want) {
		t.Errorf("list = %+v, want %+v", page, want)
	}
	f.assertNoFailures(t)
}

// A label gets one entry per message, the first, so a rerun adds nothing.
// Another label, even one that differs only in case, adds its own.
func TestStoreArchiveEntryAgain(t *testing.T) {
	f := newFixture(t)
	body := []byte("Subject: twice\r\n\r\nbody\r\n")
	firstMeta := entryMeta(mailArchiva, "ab/cd/1234.eml")
	first := f.storeEntry(t, body, firstMeta).(Stored)
	firstEntry := ArchiveImportEntry{ObservedAt: testNow, SourceLabel: mailArchiva, ArchiveName: exportName, EntryPath: "ab/cd/1234.eml"}
	firstID := f.latestObservationID(t, first.Message.ID)
	// Another entry in between, as in a rerun of a whole archive, so the last
	// row added on the connection belongs to another message.
	other := f.storeEntry(t, []byte("Subject: other\r\n\r\n"), entryMeta(mailArchiva, "ab/cd/5678.eml")).(Stored)
	f.archive.now = func() time.Time { return testNow.Add(time.Hour) }

	t.Run("the same label adds nothing", func(t *testing.T) {
		result := f.storeEntry(t, body, entryMeta(mailArchiva, "ef/01/copy.eml"))

		stored, ok := result.(Stored)
		if !ok || stored.Outcome != AlreadyArchived || stored.Message.ID != first.Message.ID {
			t.Fatalf("result = %#v, want Stored with AlreadyArchived for message %d", result, first.Message.ID)
		}
		if stored.Message.ObservationCount != 1 || !sameEntry(stored.Message.Latest, firstEntry) {
			t.Errorf("message = %+v, want the first entry only", stored.Message)
		}
		rows := observationsOf(t, f.db.Reader, first.Message.ID)
		wantRow := archiveObservation(first.Message.ID, firstMeta)
		wantRow.id = firstID
		if len(rows) != 1 || rows[0] != wantRow {
			t.Errorf("observations = %+v, want only %+v", rows, wantRow)
		}
		if latest := f.latestObservationID(t, first.Message.ID); latest != firstID {
			t.Errorf("latest_observation_id = %d, want %d", latest, firstID)
		}
		if n := f.count(t, "SELECT COUNT(*) FROM source_observation"); n != 2 {
			t.Errorf("observations = %d, want 2", n)
		}
	})

	later := testNow.Add(time.Hour)
	t.Run("another label adds an entry", func(t *testing.T) {
		result := f.storeEntry(t, body, entryMeta("Old server", "1234.eml"))

		stored, ok := result.(Stored)
		want := ArchiveImportEntry{ObservedAt: later, SourceLabel: "Old server", ArchiveName: exportName, EntryPath: "1234.eml"}
		if !ok || stored.Outcome != AlreadyArchived || stored.Message.ObservationCount != 2 || !sameEntry(stored.Message.Latest, want) {
			t.Fatalf("result = %#v, want Stored with AlreadyArchived, two entries, and the latest %+v", result, want)
		}
		rows := observationsOf(t, f.db.Reader, first.Message.ID)
		if len(rows) != 2 {
			t.Fatalf("observations = %+v, want two", rows)
		}
		if latest := f.latestObservationID(t, first.Message.ID); latest != rows[1].id {
			t.Errorf("latest_observation_id = %d, want the new entry %d", latest, rows[1].id)
		}
	})

	t.Run("a label that differs only in case adds an entry", func(t *testing.T) {
		result := f.storeEntry(t, body, entryMeta("mailarchiva", "ab/cd/1234.eml"))

		stored, ok := result.(Stored)
		if !ok || stored.Outcome != AlreadyArchived || stored.Message.ObservationCount != 3 {
			t.Fatalf("result = %#v, want Stored with AlreadyArchived and three entries", result)
		}
		history, err := f.archive.History(context.Background(), first.Message.ID)
		if err != nil {
			t.Fatal(err)
		}
		want := []Entry{
			ArchiveImportEntry{ObservedAt: later, SourceLabel: "mailarchiva", ArchiveName: exportName, EntryPath: "ab/cd/1234.eml"},
			ArchiveImportEntry{ObservedAt: later, SourceLabel: "Old server", ArchiveName: exportName, EntryPath: "1234.eml"},
			firstEntry,
		}
		if got, want := describeEntries(history.Entries), describeEntries(want); !slices.Equal(got, want) {
			t.Errorf("history =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	})

	if blobs := files(t, filepath.Join(f.dataDir, "blobs")); len(blobs) != 2 {
		t.Errorf("blobs/ holds %v, want two files", blobs)
	}
	if n := f.count(t, "SELECT COUNT(*) FROM message"); n != 2 {
		t.Errorf("message rows = %d, want 2", n)
	}
	if rows := observationsOf(t, f.db.Reader, other.Message.ID); len(rows) != 1 {
		t.Errorf("the other message's observations = %+v, want one", rows)
	}
	f.assertTempEmpty(t)
	f.assertArchiveTimes(t, first.Message.ID, testNow)
	f.assertNoFailures(t)
}

// Bytes already archived by any source are a duplicate that still gets the
// label's entry.
func TestStoreArchiveEntryAfterOtherCaptures(t *testing.T) {
	body := []byte("Subject: seen before\r\n\r\nbody\r\n")
	meta := entryMeta(mailArchiva, "ab/cd/1234.eml")
	archived := ArchiveImportEntry{ObservedAt: testNow, SourceLabel: mailArchiva, ArchiveName: exportName, EntryPath: "ab/cd/1234.eml"}

	for _, tt := range []struct {
		name    string
		capture func(t *testing.T, f *fixture) Result
		earlier Entry
	}{
		{
			"an import",
			func(t *testing.T, f *fixture) Result { return f.importBytes(t, body, name("upload.eml")) },
			ImportEntry{ObservedAt: testNow, AccountEmail: account, FileName: name("upload.eml")},
		},
		{
			"a collection",
			func(t *testing.T, f *fixture) Result {
				return f.collectBytes(t, body, CollectedMeta{SourceID: sourceAnna, FolderID: annaInbox})
			},
			CollectionEntry{ObservedAt: testNow, SourceID: sourceAnna, FolderID: annaInbox},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.addSources(t)
			earlier := tt.capture(t, f).(Stored)

			result := f.storeEntry(t, body, meta)

			stored, ok := result.(Stored)
			if !ok || stored.Outcome != AlreadyArchived || stored.Message.ID != earlier.Message.ID ||
				stored.Message.ObservationCount != 2 || !sameEntry(stored.Message.Latest, archived) {
				t.Fatalf("result = %#v, want Stored with AlreadyArchived for message %d, two entries, the latest the archive's",
					result, earlier.Message.ID)
			}
			rows := readObservations(t, f.db.Reader)
			if len(rows) != 2 {
				t.Fatalf("observations = %+v, want two", rows)
			}
			wantRow := archiveObservation(earlier.Message.ID, meta)
			wantRow.id = rows[1].id
			if rows[1] != wantRow {
				t.Errorf("new observation = %+v, want %+v", rows[1], wantRow)
			}
			if latest := f.latestObservationID(t, earlier.Message.ID); latest != rows[1].id {
				t.Errorf("latest_observation_id = %d, want the archive entry %d", latest, rows[1].id)
			}
			history, err := f.archive.History(context.Background(), earlier.Message.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := describeEntries(history.Entries), describeEntries([]Entry{archived, tt.earlier}); !slices.Equal(got, want) {
				t.Errorf("history = %q, want %q", got, want)
			}
			if blobs := files(t, filepath.Join(f.dataDir, "blobs")); len(blobs) != 1 {
				t.Errorf("blobs/ holds %v, want one file", blobs)
			}
			f.assertTempEmpty(t)
		})
	}
}

// countingReader counts the bytes read from it.
type countingReader struct {
	body io.Reader
	read int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.body.Read(p)
	c.read += n
	return n, err
}

// A refused entry stores nothing. Unlike a browser upload, no one waits for
// the answer, so the rest of a file without a header line stays unread.
func TestStoreArchiveEntryRefusesAFile(t *testing.T) {
	for _, tt := range []struct {
		name string
		body []byte
		want Reason
	}{
		{"empty", nil, EmptyFile},
		{"no header line", append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte{0xab}, 200_000)...), NoMailHeader},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			body := &countingReader{body: bytes.NewReader(tt.body)}

			result, err := f.archive.StoreArchiveEntry(context.Background(), body, entryMeta(mailArchiva, "ab/cd/x.eml"))

			if err != nil {
				t.Fatal(err)
			}
			if refused, ok := result.(Refused); !ok || refused.Reason != tt.want {
				t.Fatalf("result = %#v, want Refused with %v", result, tt.want)
			}
			if body.read > headSize {
				t.Errorf("%d bytes were read, want at most the %d-byte head", body.read, headSize)
			}
			f.assertNothingStored(t)
			f.assertNoFailures(t)
		})
	}
}

// The caller limits the body to MaxSize+1 bytes, which is one too many.
func TestStoreArchiveEntrySizeLimit(t *testing.T) {
	t.Run("one byte over", func(t *testing.T) {
		f := newFixture(t)
		body := io.LimitReader(newGenerated(MaxSize+1_000), MaxSize+1)

		result, err := f.archive.StoreArchiveEntry(context.Background(), body, entryMeta(mailArchiva, "large.eml"))

		if err != nil {
			t.Fatal(err)
		}
		if refused, ok := result.(Refused); !ok || refused.Reason != TooLarge {
			t.Fatalf("result = %#v, want Refused with TooLarge", result)
		}
		f.assertNothingStored(t)
		f.assertNoFailures(t)
	})

	t.Run("exactly the limit", func(t *testing.T) {
		f := newFixture(t)
		body := io.LimitReader(newGenerated(MaxSize), MaxSize+1)

		result, err := f.archive.StoreArchiveEntry(context.Background(), body, entryMeta(mailArchiva, "large.eml"))

		if err != nil {
			t.Fatal(err)
		}
		stored, ok := result.(Stored)
		if !ok || stored.Outcome != Archived || stored.Message.Size != MaxSize {
			t.Fatalf("result = %#v, want Stored with Archived and %d bytes", result, MaxSize)
		}
		info, err := os.Stat(filepath.Join(f.dataDir, blobPath(stored.Message.ContentHash)))
		if err != nil || info.Size() != MaxSize {
			t.Errorf("blob = %v, %v, want %d bytes", info, err, MaxSize)
		}
		f.assertTempEmpty(t)
	})
}

// A read error, in the head or later, stores nothing and records no failure
// event: the caller owns the reader and decides what it means.
func TestStoreArchiveEntryReadError(t *testing.T) {
	for _, size := range []int{100, 300_000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			f := newFixture(t)
			body := append([]byte("Subject: cut short\r\n\r\n"), bytes.Repeat([]byte("y"), size)...)

			result, err := f.archive.StoreArchiveEntry(context.Background(), &failingReader{bytes.NewReader(body)}, entryMeta(mailArchiva, "cut.eml"))

			if err != nil {
				t.Fatal(err)
			}
			if _, ok := result.(Dropped); !ok {
				t.Fatalf("result = %#v, want Dropped", result)
			}
			f.assertNothingStored(t)
			f.assertNoFailures(t)
		})
	}
}

func TestStoreArchiveEntryRestoresAMissingOriginal(t *testing.T) {
	f := newFixture(t)
	body := []byte("Subject: restored\r\n\r\nbody\r\n")
	hash := testutil.SHA256Hex(body)
	meta := entryMeta(mailArchiva, "ab/cd/1234.eml")
	first := f.storeEntry(t, body, meta).(Stored)
	if err := os.Remove(filepath.Join(f.dataDir, blobPath(hash))); err != nil {
		t.Fatal(err)
	}

	result := f.storeEntry(t, body, meta)

	stored, ok := result.(Stored)
	if !ok || stored.Outcome != Restored || stored.Message.ID != first.Message.ID || stored.Message.ObservationCount != 1 {
		t.Fatalf("result = %#v, want Stored with Restored, message %d, and one entry", result, first.Message.ID)
	}
	f.assertBytes(t, filepath.Join(f.dataDir, blobPath(hash)), body)
	event := f.assertOneFailure(t, opstatus.StoredOriginalMissing)
	if !event.Restored {
		t.Errorf("event = %+v, want it marked restored", event)
	}
}

// removingTemp removes every file in tmp/ on its first read, as a server's
// startup recovery does while an import writes its temp file.
type removingTemp struct {
	t       *testing.T
	body    io.Reader
	tmpDir  string
	removed bool
}

func (r *removingTemp) Read(p []byte) (int, error) {
	if !r.removed {
		r.removed = true
		entries, err := os.ReadDir(r.tmpDir)
		if err != nil {
			r.t.Error(err)
		}
		if len(entries) != 1 {
			r.t.Errorf("tmp/ holds %d files, want the import's temp file", len(entries))
		}
		for _, entry := range entries {
			if err := os.Remove(filepath.Join(r.tmpDir, entry.Name())); err != nil {
				r.t.Error(err)
			}
		}
	}
	return r.body.Read(p)
}

// A temp file removed mid-entry fails the rename, so the entry fails visibly
// instead of vanishing, and storing it again succeeds.
func TestStoreArchiveEntryTempFileRemoved(t *testing.T) {
	f := newFixture(t)
	body := append([]byte("Subject: interrupted\r\n\r\n"), bytes.Repeat([]byte("z"), 10_000)...)
	meta := entryMeta(mailArchiva, "ab/cd/1234.eml")
	// The head is read before the temp file exists, so removal waits for the rest.
	reader := io.MultiReader(bytes.NewReader(body[:headSize]),
		&removingTemp{t: t, body: bytes.NewReader(body[headSize:]), tmpDir: filepath.Join(f.dataDir, "tmp")})

	result, err := f.archive.StoreArchiveEntry(context.Background(), reader, meta)

	if err != nil {
		t.Fatal(err)
	}
	if failed, ok := result.(Failed); !ok || failed.Category != opstatus.StorageWriteFailed {
		t.Fatalf("result = %#v, want Failed with storage_write_failed", result)
	}
	f.assertOneFailure(t, opstatus.StorageWriteFailed)
	f.assertNothingStored(t)

	if stored, ok := f.storeEntry(t, body, meta).(Stored); !ok || stored.Outcome != Archived {
		t.Fatalf("storing again = %#v, want Stored with Archived", stored)
	}
	f.assertBytes(t, filepath.Join(f.dataDir, blobPath(testutil.SHA256Hex(body))), body)
}

// The original was stored, so it stays, and the next start lists it as
// unreferenced after the catalog write fails.
func TestStoreArchiveEntryCatalogWriteFailure(t *testing.T) {
	f := newFixture(t)
	if err := f.db.Writer.Close(); err != nil {
		t.Fatal(err)
	}
	body := []byte("Subject: catalog\r\n\r\n")
	hash := testutil.SHA256Hex(body)

	result := f.storeEntry(t, body, entryMeta(mailArchiva, "x.eml"))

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

// Names are text in the catalog and never reach a path.
func TestStoreArchiveEntryHostilePaths(t *testing.T) {
	f := newFixture(t)
	paths := []string{"../../outside.eml", "/absolute/path.eml", "ab/../../../x.eml"}
	var wantBlobs []string
	for i, path := range paths {
		body := fmt.Appendf(nil, "Subject: hostile %d\r\n\r\n", i)
		meta := ArchiveImportMeta{SourceLabel: "../label", ArchiveName: "../../export.tar.gz", EntryPath: path}
		if stored, ok := f.storeEntry(t, body, meta).(Stored); !ok || stored.Outcome != Archived {
			t.Fatalf("storing %q = %#v, want Stored with Archived", path, stored)
		}
		wantBlobs = append(wantBlobs, strings.TrimPrefix(blobPath(testutil.SHA256Hex(body)), "blobs/"))
	}

	var stored []string
	for _, row := range readObservations(t, f.db.Reader) {
		stored = append(stored, row.entryPath.String)
	}
	if !slices.Equal(stored, paths) {
		t.Errorf("stored paths = %q, want %q", stored, paths)
	}
	slices.Sort(wantBlobs)
	if got := files(t, filepath.Join(f.dataDir, "blobs")); !slices.Equal(got, wantBlobs) {
		t.Errorf("blobs/ holds %v, want only the hash-named files %v", got, wantBlobs)
	}
	for _, entry := range files(t, filepath.Dir(f.dataDir)) {
		if !strings.HasPrefix(entry, "data/") {
			t.Errorf("a file appeared outside the data directory: %s", entry)
		}
	}
}

// Two stores of the same new bytes at once store one original. The same label
// gets one entry and different labels one each, whichever commits first.
// Timing decides which interleaving a round gets, so it runs many.
func TestConcurrentArchiveEntries(t *testing.T) {
	for _, tt := range []struct {
		name             string
		labels           [2]string
		wantObservations int
	}{
		{"the same label", [2]string{mailArchiva, mailArchiva}, 1},
		{"different labels", [2]string{mailArchiva, "Old server"}, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			for round := range 50 {
				content := fmt.Appendf(nil, "From: sender@example.test\r\nSubject: Round %d\r\n\r\nBody.\r\n", round)
				blobsBefore := len(files(t, filepath.Join(f.dataDir, "blobs")))
				observationsBefore := f.count(t, "SELECT COUNT(*) FROM source_observation")

				release := make(chan struct{})
				results := make([]Result, 2)
				errs := make([]error, 2)
				var finished sync.WaitGroup
				for i := range results {
					finished.Go(func() {
						<-release
						results[i], errs[i] = f.archive.StoreArchiveEntry(context.Background(), bytes.NewReader(content),
							entryMeta(tt.labels[i], fmt.Sprintf("%d/%d.eml", round, i)))
					})
				}
				close(release)
				finished.Wait()

				outcomes := map[Outcome]int{}
				var ids [2]int64
				for i, result := range results {
					if errs[i] != nil {
						t.Fatalf("round %d: store %d: %v", round, i, errs[i])
					}
					stored, ok := result.(Stored)
					if !ok {
						t.Fatalf("round %d: store %d = %#v, want Stored", round, i, result)
					}
					outcomes[stored.Outcome]++
					ids[i] = stored.Message.ID
				}
				if outcomes[Archived] != 1 || outcomes[AlreadyArchived] != 1 {
					t.Fatalf("round %d: outcomes = %v, want one Archived and one Already archived", round, outcomes)
				}
				if ids[0] != ids[1] {
					t.Fatalf("round %d: message IDs = %v, want one message", round, ids)
				}
				if got := len(files(t, filepath.Join(f.dataDir, "blobs"))) - blobsBefore; got != 1 {
					t.Fatalf("round %d: %d new blobs, want 1", round, got)
				}
				if got := f.count(t, "SELECT COUNT(*) FROM source_observation") - observationsBefore; got != tt.wantObservations {
					t.Fatalf("round %d: %d new observations, want %d", round, got, tt.wantObservations)
				}
				var latestType string
				if err := f.db.Reader.QueryRow(`SELECT o.source_type FROM message m
					JOIN source_observation o ON o.id = m.latest_observation_id AND o.message_id = m.id
					WHERE m.id = ?`, ids[0]).Scan(&latestType); err != nil || latestType != "archive_import" {
					t.Fatalf("round %d: latest entry = %q, %v, want the message's archive_import entry", round, latestType, err)
				}
				f.assertTempEmpty(t)
			}
			if got := f.count(t, "SELECT COUNT(*) FROM message"); got != 50 {
				t.Errorf("message rows = %d, want 50", got)
			}
			f.assertNoFailures(t)
		})
	}
}
