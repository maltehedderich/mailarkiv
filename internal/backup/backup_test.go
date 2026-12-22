package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// fixture is a data directory with a real catalog and archive, as a server
// leaves it.
type fixture struct {
	dataDir   string
	db        *sqlitedb.DB
	archive   *archive.Archive
	accountID int64
	closed    bool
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
	f := &fixture{dataDir: dataDir, db: db}
	t.Cleanup(func() {
		if !f.closed {
			db.Close()
		}
	})
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	f.archive, err = archive.Open(dataDir, db, opstatus.New(logger, time.Now), logger, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	result, err := db.Writer.Exec("INSERT INTO account (email, password_hash, created_at) VALUES ('admin@example.test', 'x', 1)")
	if err != nil {
		t.Fatal(err)
	}
	if f.accountID, err = result.LastInsertId(); err != nil {
		t.Fatal(err)
	}
	return f
}

// mail is a small message. Each n gives other bytes.
func mail(n int) []byte {
	return fmt.Appendf(nil, "From: sender@example.test\r\nTo: admin@example.test\r\nSubject: Message %d\r\n\r\nBody %d.\r\n", n, n)
}

// store imports content and returns its message ID.
func (f *fixture) store(t *testing.T, content []byte) int64 {
	t.Helper()
	result, err := f.archive.Import(context.Background(), bytes.NewReader(content), archive.ImportMeta{AccountEmail: "admin@example.test"})
	stored, ok := result.(archive.Stored)
	if err != nil || !ok {
		t.Fatalf("Import = %+v, %v; want stored", result, err)
	}
	return stored.Message.ID
}

// exec runs statements on the live catalog, as the owning modules would.
func (f *fixture) exec(t *testing.T, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		if _, err := f.db.Writer.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

// close stops using the catalog, as a stopped server does.
func (f *fixture) close(t *testing.T) {
	t.Helper()
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	f.closed = true
}

// remove deletes a message and its original through the archive, as a
// deletion from the message view and its cleanup do.
func (f *fixture) remove(t *testing.T, id int64) {
	t.Helper()
	ctx := context.Background()
	if err := f.archive.DeleteMessage(ctx, fmt.Sprintf("delete-%d", id), f.accountID, id); err != nil {
		t.Fatal(err)
	}
	if err := f.archive.FinishRemovals(ctx, []int64{id}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.archive.Cleanup(ctx, 10); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) blobPath(content []byte) string {
	hash := testutil.SHA256Hex(content)
	return filepath.Join(f.dataDir, "blobs", hash[0:2], hash[2:4], hash)
}

func (f *fixture) seed(t *testing.T, relative string, content []byte) {
	t.Helper()
	path := filepath.Join(f.dataDir, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

// backupOf runs a backup of dataDir into memory.
func backupOf(t *testing.T, dataDir string) ([]byte, Result) {
	t.Helper()
	var out bytes.Buffer
	result, err := Run(context.Background(), Options{DataDir: dataDir, Open: writeTo(&out), Now: time.Now, Progress: func(Progress) {}})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return out.Bytes(), result
}

func writeTo(w io.Writer) func() (io.Writer, error) {
	return func() (io.Writer, error) { return w, nil }
}

// entry is one tar entry of a backup.
type entry struct {
	header *tar.Header
	body   []byte
}

func readEntries(t *testing.T, backup []byte) []entry {
	t.Helper()
	reader := tar.NewReader(bytes.NewReader(backup))
	var entries []entry
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return entries
		}
		if err != nil {
			t.Fatalf("read the backup: %v", err)
		}
		body, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("read %s: %v", header.Name, err)
		}
		entries = append(entries, entry{header, body})
	}
}

func entryNames(entries []entry) []string {
	var names []string
	for _, e := range entries {
		names = append(names, e.header.Name)
	}
	return names
}

func blobName(content []byte) string { return blobEntryName(testutil.SHA256Hex(content)) }

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// archivedCatalog writes the backup's catalog.db to a file and opens it.
func archivedCatalog(t *testing.T, entries []entry) *sql.DB {
	t.Helper()
	for _, e := range entries {
		if e.header.Name != "catalog.db" {
			continue
		}
		path := filepath.Join(t.TempDir(), "catalog.db")
		if err := os.WriteFile(path, e.body, 0o600); err != nil {
			t.Fatal(err)
		}
		db, _, err := sqlitedb.OpenReadOnly(context.Background(), path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	t.Fatal("the backup holds no catalog.db")
	return nil
}

// rows reads every row of table, in rowid order, as text.
func rows(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	query, err := db.Query("SELECT * FROM " + table + " ORDER BY rowid")
	if err != nil {
		t.Fatalf("read %s: %v", table, err)
	}
	defer query.Close()
	columns, err := query.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for query.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := query.Scan(pointers...); err != nil {
			t.Fatal(err)
		}
		found = append(found, fmt.Sprintf("%v", values))
	}
	if err := query.Err(); err != nil {
		t.Fatal(err)
	}
	return found
}

func completionOf(t *testing.T, entries []entry) completion {
	t.Helper()
	last := entries[len(entries)-1]
	if last.header.Name != "backup-complete.json" {
		t.Fatalf("the last entry is %s, want backup-complete.json", last.header.Name)
	}
	sealed, err := decodeCompletion(last.body)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

// Entries come in the format's order, as plain POSIX tar files that say
// nothing about the host's users.
func TestBackupEntries(t *testing.T) {
	f := newFixture(t)
	contents := [][]byte{mail(1), mail(2), mail(3)}
	for _, content := range contents {
		f.store(t, content)
	}
	started := time.Now().Add(-time.Second)

	backup, result := backupOf(t, f.dataDir)

	ended := time.Now().Add(time.Second)
	slices.SortFunc(contents, func(a, b []byte) int { return strings.Compare(testutil.SHA256Hex(a), testutil.SHA256Hex(b)) })
	entries := readEntries(t, backup)
	want := []string{"backup-header.json", blobName(contents[0]), blobName(contents[1]), blobName(contents[2]), "catalog.db", "backup-complete.json"}
	if got := entryNames(entries); !slices.Equal(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	for i, content := range contents {
		if !bytes.Equal(entries[i+1].body, content) {
			t.Errorf("%s holds other bytes than the original", entries[i+1].header.Name)
		}
	}
	for _, e := range entries {
		h := e.header
		if h.Typeflag != tar.TypeReg || h.Mode != 0o600 || h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
			t.Errorf("%s: type %q, mode %o, owner %d:%d %q:%q; want a regular file, 0600, and no owner",
				h.Name, h.Typeflag, h.Mode, h.Uid, h.Gid, h.Uname, h.Gname)
		}
		if h.ModTime.Before(started) || h.ModTime.After(ended) {
			t.Errorf("%s was modified at %s, want during the backup", h.Name, h.ModTime)
		}
	}
	// Each header block carries POSIX's "ustar\x0000" magic, which PAX shares,
	// and not GNU's "ustar  \x00".
	for offset := 0; offset+512 <= len(backup); offset += 512 {
		block := backup[offset : offset+512]
		if bytes.Equal(block, make([]byte, 512)) || string(block[257:263]) != "ustar\x00" {
			continue
		}
		if string(block[263:265]) != "00" {
			t.Errorf("the header at %d has version %q, want POSIX 00", offset, block[263:265])
		}
	}

	headerRecord, err := decodeHeader(entries[0].body)
	if err != nil || headerRecord.CatalogSchemaVersion != sqlitedb.SchemaVersion() || headerRecord.MailArkivVersion == "" {
		t.Errorf("the header = %+v, %v; want this catalog's version and a binary version", headerRecord, err)
	}
	digest := sha256.Sum256(fmt.Appendf(nil, "%s %d\n%s %d\n%s %d\n",
		testutil.SHA256Hex(contents[0]), len(contents[0]), testutil.SHA256Hex(contents[1]), len(contents[1]),
		testutil.SHA256Hex(contents[2]), len(contents[2])))
	sealed := completionOf(t, entries)
	catalog := entries[4].body
	if sealed.MessagesInCatalog != 3 || sealed.OriginalsIncluded != 3 || sealed.OriginalsOmitted != 0 ||
		sealed.OmittedByReason != (OmittedCounts{}) || sealed.OriginalsDigest != hex.EncodeToString(digest[:]) ||
		sealed.HeaderSHA256 != sha256Hex(entries[0].body) || sealed.CatalogSHA256 != sha256Hex(catalog) ||
		sealed.CatalogSize != int64(len(catalog)) || sealed.Format != FormatName || sealed.FormatVersion != 1 {
		t.Errorf("the completion record = %+v, want it to describe the entries", sealed)
	}
	if result.MessagesInCatalog != 3 || result.OriginalsIncluded != 3 || result.Omitted != (OmittedCounts{}) ||
		len(result.OmittedOriginals) != 0 || result.BytesWritten != int64(len(backup)) {
		t.Errorf("result = %+v, want 3 messages, 3 originals, and %d bytes", result, len(backup))
	}
}

// The copy holds what a restore needs, and nothing that lets anyone in on an
// old session, keeps someone out, or describes an index the backup lacks.
func TestBackupCatalogCopy(t *testing.T) {
	f := newFixture(t)
	f.store(t, mail(1))
	deleted := f.store(t, mail(2))
	f.store(t, mail(3))
	f.remove(t, deleted)
	tokenHash := bytes.Repeat([]byte{0x5e, 0x55, 0x10, 0x4e}, 8)
	addressKey := bytes.Repeat([]byte{0xad, 0xd4, 0xe5, 0x5e}, 8)
	f.exec(t,
		fmt.Sprintf("INSERT INTO session (token_hash, account_id, created_at, expires_at) VALUES (x'%x', %d, 1, 2)", tokenHash, f.accountID),
		fmt.Sprintf("INSERT INTO sign_in_failure (address_key, failed_at) VALUES (x'%x', 1)", addressKey),
		fmt.Sprintf("INSERT INTO sign_in_block (address_key, blocked_until) VALUES (x'%x', 2)", addressKey),
		fmt.Sprintf("INSERT INTO search_rebuild (id, started_by, started_at) VALUES (1, %d, 1)", f.accountID),
		"INSERT INTO search_generation (role, schema_version, cursor, created_at) VALUES ('active', 1, 3, 1)",
		"INSERT INTO search_generation (role, schema_version, cursor, rebuild_id, created_at) VALUES ('building', 1, 1, 1, 2)",
		"INSERT INTO search_needs_rebuild (id, category, since) VALUES (1, 'index_damaged', 3)",
		"INSERT INTO imap_source (name, host, port, security, user_name, user_key, sealed_password, created_at) VALUES ('Mailbox', 'imap.example.test', 993, 'tls', 'Anna', 'anna', x'00', 1)",
		"INSERT INTO imap_folder (source_id, name, chosen) VALUES (1, 'INBOX', 1)",
	)

	backup, _ := backupOf(t, f.dataDir)

	copied := archivedCatalog(t, readEntries(t, backup))
	for _, table := range []string{"session", "sign_in_failure", "sign_in_block", "search_generation", "search_rebuild", "search_needs_rebuild"} {
		if got := rows(t, copied, table); len(got) != 0 {
			t.Errorf("the copy's %s holds %v, want nothing", table, got)
		}
	}
	for _, table := range []string{"account", "message", "source_observation", "imap_source", "imap_folder", "problem_operation", "problem_item", "sqlite_sequence"} {
		if got, want := rows(t, copied, table), rows(t, f.db.Reader, table); !slices.Equal(got, want) || len(want) == 0 {
			t.Errorf("the copy's %s holds %v, want %v", table, got, want)
		}
	}
	for _, secret := range [][]byte{tokenHash, addressKey} {
		if bytes.Contains(backup, secret) {
			t.Errorf("the backup holds the bytes %x", secret)
		}
	}
}

// Only the catalog and the originals it references go in: no index, no temp
// file, no lock, no WAL, nothing unreferenced, and no original that only a
// pending deletion holds.
func TestBackupLeavesOutWhatIsntReferenced(t *testing.T) {
	f := newFixture(t)
	kept := mail(1)
	f.store(t, kept)
	ctx := context.Background()
	removing := f.store(t, mail(2))
	if err := f.archive.DeleteMessage(ctx, "removing", f.accountID, removing); err != nil {
		t.Fatal(err)
	}
	unlinking := f.store(t, mail(4))
	if err := f.archive.DeleteMessage(ctx, "unlinking", f.accountID, unlinking); err != nil {
		t.Fatal(err)
	}
	if err := f.archive.FinishRemovals(ctx, []int64{unlinking}); err != nil {
		t.Fatal(err)
	}
	unreferenced := mail(3)
	hash := testutil.SHA256Hex(unreferenced)
	f.seed(t, "blobs/"+hash[0:2]+"/"+hash[2:4]+"/"+hash, unreferenced)
	f.seed(t, "index/1/meta.json", []byte("{}"))
	f.seed(t, "tmp/up-1", []byte("Subject: part"))
	f.seed(t, "lock", nil)

	backup, result := backupOf(t, f.dataDir)

	want := []string{"backup-header.json", blobName(kept), "catalog.db", "backup-complete.json"}
	if got := entryNames(readEntries(t, backup)); !slices.Equal(got, want) {
		t.Errorf("entries = %v, want %v", got, want)
	}
	if result.MessagesInCatalog != 1 || result.Omitted != (OmittedCounts{}) {
		t.Errorf("result = %+v, want 1 message and nothing omitted", result)
	}
}

// An original that can't be backed up as it was captured is left out and
// named. Everything else is backed up.
func TestBackupOmitsOriginalsItCantInclude(t *testing.T) {
	f := newFixture(t)
	good, missing, damaged, deleted := mail(1), mail(2), mail(3), mail(4)
	f.store(t, good)
	missingID := f.store(t, missing)
	damagedID := f.store(t, damaged)
	deletedID := f.store(t, deleted)
	if err := os.Remove(f.blobPath(missing)); err != nil {
		t.Fatal(err)
	}
	changed := bytes.Clone(damaged)
	changed[len(changed)-3] ^= 1
	if err := os.WriteFile(f.blobPath(damaged), changed, 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	result, err := Run(context.Background(), Options{
		DataDir: f.dataDir, Open: writeTo(&out), Now: time.Now, Progress: func(Progress) {},
		afterSnapshot: func() { f.remove(t, deletedID) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	wantCounts := OmittedCounts{Missing: 1, Damaged: 1, DeletedDuringBackup: 1}
	if result.MessagesInCatalog != 4 || result.OriginalsIncluded != 1 || result.Omitted != wantCounts {
		t.Errorf("result = %+v, want 4 messages, 1 original, and one omitted for each reason", result)
	}
	wantOmitted := []OmittedOriginal{
		{MessageID: missingID, ContentHash: testutil.SHA256Hex(missing), Reason: OmittedMissing},
		{MessageID: damagedID, ContentHash: testutil.SHA256Hex(damaged), Reason: OmittedDamaged},
		{MessageID: deletedID, ContentHash: testutil.SHA256Hex(deleted), Reason: OmittedDeletedDuringBackup},
	}
	byID := func(a, b OmittedOriginal) int { return int(a.MessageID - b.MessageID) }
	got := slices.Clone(result.OmittedOriginals)
	slices.SortFunc(got, byID)
	if !slices.Equal(got, wantOmitted) {
		t.Errorf("omitted = %+v, want %+v", got, wantOmitted)
	}
	entries := readEntries(t, out.Bytes())
	if names := entryNames(entries); !slices.Equal(names, []string{"backup-header.json", blobName(good), "catalog.db", "backup-complete.json"}) {
		t.Errorf("entries = %v, want the one good original", names)
	}
	sealed := completionOf(t, entries)
	if sealed.MessagesInCatalog != 4 || sealed.OriginalsIncluded != 1 || sealed.OriginalsOmitted != 3 || sealed.OmittedByReason != wantCounts {
		t.Errorf("the completion record = %+v, want 4 messages, 1 included, and 3 omitted by reason", sealed)
	}
	// The copy is from before the deletion, so it still lists the message.
	if got := rows(t, archivedCatalog(t, entries), "message"); len(got) != 4 {
		t.Errorf("the copy lists %d messages, want 4", len(got))
	}
}

// When the storage behind blobs/ goes away, every original looks missing. A
// backup that omitted them all would still look finished, so it stops.
func TestBackupStopsWithoutItsStorage(t *testing.T) {
	remove := func(blobs string) error { return os.Rename(blobs, blobs+"-gone") }
	unmount := func(blobs string) error { return errors.Join(remove(blobs), os.Mkdir(blobs, 0o700)) }
	nothing := func(string) error { return nil }
	for _, tt := range []struct {
		name          string
		before, after func(blobs string) error
	}{
		{"gone before the first original", remove, nothing},
		{"gone during the backup", nothing, remove},
		{"unmounted during the backup", nothing, unmount},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.store(t, mail(1))
			blobs := filepath.Join(f.dataDir, "blobs")
			if err := tt.before(blobs); err != nil {
				t.Fatal(err)
			}

			var out bytes.Buffer
			result, err := Run(context.Background(), Options{
				DataDir: f.dataDir, Now: time.Now, Progress: func(Progress) {},
				Open: func() (io.Writer, error) { return &out, tt.after(blobs) },
			})

			if !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("Run = %+v, %v; want fs.ErrNotExist", result, err)
			}
			if bytes.Contains(out.Bytes(), []byte("backup-complete.json")) {
				t.Error("the backup holds a completion record")
			}
		})
	}
}

// An archive that never stored a message may have no blobs/.
func TestBackupOfAnEmptyArchive(t *testing.T) {
	f := newFixture(t)
	if err := os.RemoveAll(filepath.Join(f.dataDir, "blobs")); err != nil {
		t.Fatal(err)
	}

	backup, _ := backupOf(t, f.dataDir)

	if got := entryNames(readEntries(t, backup)); !slices.Equal(got, []string{"backup-header.json", "catalog.db", "backup-complete.json"}) {
		t.Errorf("entries = %v, want no original", got)
	}
}

// fileState names every file and directory under dir with its size and
// modification time.
func fileState(t *testing.T, dir string) map[string]string {
	t.Helper()
	state := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		state[relative] = fmt.Sprintf("%s %d %s", info.Mode(), info.Size(), info.ModTime())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// A data directory the backup refuses stays exactly as it was, and nothing
// is written.
func TestBackupRefusals(t *testing.T) {
	for _, tt := range []struct {
		name    string
		prepare func(t *testing.T, f *fixture)
		want    error
	}{
		{"an unfinished restore", func(t *testing.T, f *fixture) {
			f.close(t)
			f.seed(t, ".restore-in-progress", []byte("unfinished"))
		}, archive.ErrRestoreInProgress},
		{"no catalog", func(t *testing.T, f *fixture) {
			f.close(t)
			for _, name := range []string{"catalog.db", "catalog.db-wal", "catalog.db-shm"} {
				if err := os.Remove(filepath.Join(f.dataDir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
					t.Fatal(err)
				}
			}
		}, ErrNoArchive},
		{"a newer catalog", func(t *testing.T, f *fixture) {
			f.exec(t, fmt.Sprintf("PRAGMA user_version = %d", sqlitedb.SchemaVersion()+1))
			f.close(t)
		}, sqlitedb.ErrNewerDatabase},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.store(t, mail(1))
			tt.prepare(t, f)
			before := fileState(t, f.dataDir)

			opened := false
			_, err := Run(context.Background(), Options{
				DataDir: f.dataDir, Now: time.Now, Progress: func(Progress) {},
				Open: func() (io.Writer, error) { opened = true; return io.Discard, nil },
			})

			if !errors.Is(err, tt.want) {
				t.Errorf("Run = %v, want %v", err, tt.want)
			}
			if opened {
				t.Error("the refused backup opened its output")
			}
			if after := fileState(t, f.dataDir); !maps.Equal(after, before) {
				t.Errorf("the data directory changed:\nbefore %v\nafter  %v", before, after)
			}
		})
	}

	t.Run("a missing data directory", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing")
		if _, err := Run(context.Background(), Options{DataDir: missing, Open: writeTo(io.Discard), Now: time.Now, Progress: func(Progress) {}}); !errors.Is(err, ErrNoArchive) {
			t.Errorf("Run = %v, want ErrNoArchive", err)
		}
		if _, err := os.Stat(missing); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the refusal created the directory: %v", err)
		}
	})
}

// copyTree copies the files under from to to, except the names in skip.
func copyTree(t *testing.T, from, to string, skip ...string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		if slices.Contains(skip, relative) {
			return nil
		}
		target := filepath.Join(to, relative)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A server that died with its catalog's newest commits still in the WAL, and
// whose -shm file is gone, is backed up with those commits. The live files
// stay as they are, except that SQLite creates the -shm file for its locks.
func TestBackupOfACatalogWithOnlyItsWAL(t *testing.T) {
	f := newFixture(t)
	f.exec(t, "PRAGMA wal_autocheckpoint = 0")
	f.store(t, mail(1))
	f.store(t, mail(2))
	stopped := filepath.Join(t.TempDir(), "data")
	copyTree(t, f.dataDir, stopped, "catalog.db-shm")
	f.close(t)
	if info, err := os.Stat(filepath.Join(stopped, "catalog.db-wal")); err != nil || info.Size() == 0 {
		t.Fatalf("the copy's WAL is %v, %v; want the commits in it", info, err)
	}
	liveFiles := func() map[string]string {
		state := fileState(t, stopped)
		for _, name := range []string{".", "tmp", "catalog.db-shm"} {
			delete(state, name)
		}
		return state
	}
	before := liveFiles()

	backup, result := backupOf(t, stopped)

	if result.MessagesInCatalog != 2 || result.OriginalsIncluded != 2 {
		t.Errorf("result = %+v, want the 2 messages from the WAL", result)
	}
	if got := rows(t, archivedCatalog(t, readEntries(t, backup)), "message"); len(got) != 2 {
		t.Errorf("the copy lists %d messages, want 2", len(got))
	}
	if after := liveFiles(); !maps.Equal(after, before) {
		t.Errorf("the live files changed:\nbefore %v\nafter  %v", before, after)
	}
}

// backupTempFiles names what a backup left in tmp/.
func backupTempFiles(t *testing.T, dataDir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dataDir, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "backup-") {
			names = append(names, entry.Name())
		}
	}
	return names
}

// failingWriter takes limit bytes, then fails every write with err.
type failingWriter struct {
	limit   int
	err     error
	written bytes.Buffer
}

func (w *failingWriter) Write(p []byte) (int, error) {
	if room := w.limit - w.written.Len(); room < len(p) {
		w.written.Write(p[:max(room, 0)])
		return max(room, 0), w.err
	}
	return w.written.Write(p)
}

// A backup removes its snapshot however it ends.
func TestBackupRemovesItsTempFiles(t *testing.T) {
	f := newFixture(t)
	for n := range 5 {
		f.store(t, mail(n))
	}

	t.Run("after success", func(t *testing.T) {
		backupOf(t, f.dataDir)
		if left := backupTempFiles(t, f.dataDir); len(left) != 0 {
			t.Errorf("tmp/ holds %v", left)
		}
	})

	// A pipe whose reader went away gives EPIPE once SIGPIPE is ignored.
	t.Run("after a broken pipe", func(t *testing.T) {
		out := &failingWriter{limit: 2048, err: syscall.EPIPE}
		_, err := Run(context.Background(), Options{DataDir: f.dataDir, Open: writeTo(out), Now: time.Now, Progress: func(Progress) {}})
		if !errors.Is(err, syscall.EPIPE) {
			t.Errorf("Run = %v, want EPIPE", err)
		}
		if bytes.Contains(out.written.Bytes(), []byte("backup-complete.json")) {
			t.Error("the cut backup holds a completion record")
		}
		if left := backupTempFiles(t, f.dataDir); len(left) != 0 {
			t.Errorf("tmp/ holds %v", left)
		}
	})

	t.Run("after cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var out bytes.Buffer
		_, err := Run(ctx, Options{DataDir: f.dataDir, Open: writeTo(&out), Now: time.Now, Progress: func(Progress) {}, afterSnapshot: cancel})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run = %v, want context.Canceled", err)
		}
		if bytes.Contains(out.Bytes(), []byte("backup-complete.json")) {
			t.Error("the cancelled backup holds a completion record")
		}
		if left := backupTempFiles(t, f.dataDir); len(left) != 0 {
			t.Errorf("tmp/ holds %v", left)
		}
	})

	// A write that never returns, as to a pipe nobody reads, doesn't keep a
	// cancelled backup's snapshot.
	t.Run("after cancellation during a blocked write", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		blocked := make(chan struct{})
		release := make(chan struct{})
		defer close(release)
		out := blockingWriter{blocked: blocked, release: release}
		done := make(chan error, 1)
		go func() {
			_, err := Run(ctx, Options{DataDir: f.dataDir, Open: writeTo(out), Now: time.Now, Progress: func(Progress) {}})
			done <- err
		}()
		<-blocked
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("Run = %v, want context.Canceled", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the cancelled backup waited for its blocked write")
		}
		if left := backupTempFiles(t, f.dataDir); len(left) != 0 {
			t.Errorf("tmp/ holds %v", left)
		}
	})
}

// blockingWriter blocks its first write until release closes.
type blockingWriter struct {
	blocked chan struct{}
	release chan struct{}
}

func (w blockingWriter) Write(p []byte) (int, error) {
	close(w.blocked)
	<-w.release
	return 0, io.ErrClosedPipe
}
