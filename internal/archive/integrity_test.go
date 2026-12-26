package archive

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// runChecks runs the server's part of the integrity check until the returned
// function, or the test, ends it.
func (f *fixture) runChecks(t *testing.T) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.archive.RunIntegrityChecks(ctx)
	}()
	stop = func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)
	return stop
}

func (f *fixture) startCheck(t *testing.T) {
	t.Helper()
	if _, started := f.archive.StartIntegrityCheck(t.Context()); !started {
		t.Fatal("the check didn't start")
	}
}

// awaitCheck waits until no check runs and returns the state it left.
func (f *fixture) awaitCheck(t *testing.T) opstatus.Snapshot {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		snapshot := f.status.Snapshot()
		if snapshot.Integrity.State != opstatus.IntegrityRunning {
			return snapshot
		}
		if time.Now().After(deadline) {
			t.Fatalf("the check still runs: %+v", snapshot.Integrity)
		}
		time.Sleep(time.Millisecond)
	}
}

// check runs one whole check and returns the state it left.
func (f *fixture) check(t *testing.T) opstatus.Snapshot {
	t.Helper()
	stop := f.runChecks(t)
	defer stop()
	f.startCheck(t)
	return f.awaitCheck(t)
}

func assertFinished(t *testing.T, snapshot opstatus.Snapshot, want opstatus.IntegrityCounts) {
	t.Helper()
	if snapshot.Integrity.State != opstatus.IntegrityFinished || snapshot.Integrity.Counts != want {
		t.Errorf("the check is %s with %+v, want finished with %+v", snapshot.Integrity.State, snapshot.Integrity.Counts, want)
	}
}

// assertFinding checks that failures hold one event of this category, with
// everything the screen shows about the message.
func assertFinding(t *testing.T, failures []opstatus.FailureEvent, category opstatus.Category, message Message) {
	t.Helper()
	matching := slices.DeleteFunc(slices.Clone(failures), func(event opstatus.FailureEvent) bool { return event.Category != category })
	if len(matching) != 1 {
		t.Errorf("%d %s failures, want 1: %+v", len(matching), category, failures)
		return
	}
	got := matching[0]
	if got.MessageID == nil || *got.MessageID != message.ID || got.ContentHash == nil || *got.ContentHash != message.ContentHash ||
		got.Size == nil || *got.Size != message.Size || got.CapturedAt == nil || !got.CapturedAt.Equal(testNow) {
		t.Errorf("%s = %+v, want message %d captured at %s with %d bytes and hash %s",
			category, got, message.ID, testNow, message.Size, message.ContentHash)
	}
}

// damage changes one byte of the message's original.
func (f *fixture) damage(t *testing.T, message Message) {
	t.Helper()
	path := f.archive.blobPath(message.ContentHash)
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content[len(content)/2] ^= 0x01
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) removeOriginal(t *testing.T, message Message) {
	t.Helper()
	if err := os.Remove(f.archive.blobPath(message.ContentHash)); err != nil {
		t.Fatal(err)
	}
}

// overwritePage fills a table's or an index's first page in the catalog file
// with a byte no page starts with, and opens the archive on the result.
func (f *fixture) overwritePage(t *testing.T, name string) *fixture {
	t.Helper()
	pageSize := int64(f.count(t, "PRAGMA page_size"))
	root := int64(f.count(t, "SELECT rootpage FROM sqlite_schema WHERE name = '"+name+"'"))
	// The last close moves the whole WAL into the file.
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.dataDir, "catalog.db")
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteAt(bytes.Repeat([]byte{0xff}, int(pageSize)), (root-1)*pageSize); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitedb.Open(path)
	if err != nil {
		t.Fatalf("open the damaged catalog: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return (&fixture{db: db, dataDir: f.dataDir}).restarted(t)
}

// failCatalogReads makes SQLite's reads of the catalog file fail, as on a disk
// with bad sectors: each open descriptor of the file becomes one that can only
// write.
func (f *fixture) failCatalogReads(t *testing.T) {
	t.Helper()
	// The pages have to come from the file, not from the WAL or the cache of a
	// connection that's already open.
	if _, err := f.db.Writer.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	f.db.Reader.SetMaxIdleConns(0)
	f.db.Reader.SetMaxIdleConns(1)
	if err := f.db.Reader.Ping(); err != nil {
		t.Fatal(err)
	}
	writeOnly, err := os.OpenFile(filepath.Join(f.dataDir, "catalog.db"), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writeOnly.Close()
	replacement := int(writeOnly.Fd())
	var catalog, other unix.Stat_t
	if err := unix.Fstat(replacement, &catalog); err != nil {
		t.Fatal(err)
	}
	for fd := range 1024 {
		if fd == replacement || unix.Fstat(fd, &other) != nil || other.Dev != catalog.Dev || other.Ino != catalog.Ino {
			continue
		}
		if err := unix.Dup2(replacement, fd); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCheckFindsPlantedDamage(t *testing.T) {
	f := newFixture(t)
	f.storeMail(t, "healthy")
	changed := f.storeMail(t, "changed")
	removed := f.storeMail(t, "removed")
	extra := []byte("Subject: extra\r\n\r\nnever committed")
	extraHash := testutil.SHA256Hex(extra)
	f.damage(t, changed)
	f.removeOriginal(t, removed)
	f.seed(t, blobPath(extraHash), extra)
	// Not a stored original's name, so it isn't one.
	f.seed(t, "blobs/notes.txt", []byte("x"))
	// The list's order needs this index, and the check doesn't.
	f = f.overwritePage(t, "message_list_order")

	snapshot := f.check(t)

	assertFinished(t, snapshot, opstatus.IntegrityCounts{MissingOriginal: 1, DamagedOriginal: 1, UnreferencedOriginal: 1, CatalogDamaged: 1})
	if len(snapshot.Failures) != 3 || snapshot.Failures[0].Category != opstatus.CatalogDamaged {
		t.Errorf("failures = %+v, want catalog damaged and one for each of two messages", snapshot.Failures)
	}
	assertFinding(t, snapshot.Failures, opstatus.StoredOriginalMissing, removed)
	assertFinding(t, snapshot.Failures, opstatus.StoredOriginalDamaged, changed)
	f.assertUnreferenced(t, opstatus.UnreferencedOriginal{ContentHash: extraHash, Size: int64(len(extra))})
	f.assertInvalidNamesLogged(t, 1)
	if got := f.status.ProblemCount(); got != 4 {
		t.Errorf("problem count = %d, want 4", got)
	}
}

// A catalog whose messages can't be read still gives a finished check that
// says so.
func TestCheckWithAnUnreadableCatalog(t *testing.T) {
	f := newFixture(t)
	f.storeMail(t, "one")
	f = f.overwritePage(t, "message")

	snapshot := f.check(t)

	if snapshot.Integrity.State != opstatus.IntegrityFinished || snapshot.Integrity.Counts.CatalogDamaged != 1 {
		t.Errorf("the check is %+v, want finished with a damaged catalog", snapshot.Integrity)
	}
}

// Damage that ends the check early leaves the earlier findings about the
// messages it didn't get to, starting with the one it ended at.
func TestCheckCutShortKeepsEarlierFindings(t *testing.T) {
	f := newFixture(t)
	f.storeMail(t, "healthy")
	back, unreadable, later := f.storeMail(t, "back"), f.storeMail(t, "unreadable"), f.storeMail(t, "later")
	backPath := f.archive.blobPath(back.ContentHash)
	original, err := os.ReadFile(backPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range []Message{back, unreadable, later} {
		f.removeOriginal(t, message)
	}
	assertFinished(t, f.check(t), opstatus.IntegrityCounts{MissingOriginal: 3})
	if err := os.WriteFile(backPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Writer.Exec("UPDATE message SET content_hash = 'x' WHERE id = ?", unreadable.ID); err != nil {
		t.Fatal(err)
	}

	snapshot := f.check(t)

	assertFinished(t, snapshot, opstatus.IntegrityCounts{MissingOriginal: 2, CatalogDamaged: 1})
	var missing []int64
	for _, event := range snapshot.Failures {
		if event.Category == opstatus.StoredOriginalMissing {
			missing = append(missing, *event.MessageID)
		}
	}
	if want := []int64{unreadable.ID, later.ID}; !slices.Equal(missing, want) {
		t.Errorf("messages with a missing original = %v, want %v", missing, want)
	}
}

func TestCheckFindsBadRows(t *testing.T) {
	for _, tt := range []struct {
		name       string
		statements []string
	}{
		{"a broken reference", []string{
			"PRAGMA foreign_keys = OFF",
			"UPDATE message SET latest_observation_id = 999",
			"PRAGMA foreign_keys = ON",
		}},
		{"a value of the wrong type", []string{
			"PRAGMA writable_schema = ON",
			"UPDATE sqlite_schema SET sql = replace(sql, 'STRICT', '') WHERE name = 'message'",
			"PRAGMA writable_schema = RESET",
			"UPDATE message SET size = 'x'",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.storeMail(t, "one")
			conn, err := f.db.Writer.Conn(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, statement := range tt.statements {
				if _, err := conn.ExecContext(t.Context(), statement); err != nil {
					t.Fatal(err)
				}
			}
			if err := conn.Close(); err != nil {
				t.Fatal(err)
			}

			assertFinished(t, f.check(t), opstatus.IntegrityCounts{CatalogDamaged: 1})
		})
	}
}

// SQLite's own check lists a page that the disk didn't give it among its
// findings, and that isn't damage.
func TestCheckCatalogWithADiskError(t *testing.T) {
	f := newFixture(t)
	f.storeMail(t, "one")
	f.failCatalogReads(t)

	if err := f.archive.checkCatalog(t.Context()); err == nil || errors.Is(err, errCatalogDamaged) {
		t.Errorf("checkCatalog = %v, want an error other than damage", err)
	}
}

// An operator can keep blobs/ on another disk behind a symbolic link.
func TestCheckFollowsALinkToBlobs(t *testing.T) {
	f := newFixture(t)
	f.storeMail(t, "one")
	extra := []byte("Subject: extra\r\n\r\nbody")
	f.seed(t, blobPath(testutil.SHA256Hex(extra)), extra)
	blobs, elsewhere := filepath.Join(f.dataDir, "blobs"), filepath.Join(t.TempDir(), "elsewhere")
	if err := errors.Join(os.Rename(blobs, elsewhere), os.Symlink(elsewhere, blobs)); err != nil {
		t.Fatal(err)
	}

	assertFinished(t, f.check(t), opstatus.IntegrityCounts{UnreferencedOriginal: 1})
}

// Startup recovery and the check list the same original once.
func TestCheckReplacesRecoverysList(t *testing.T) {
	f := newFixture(t)
	for _, subject := range []string{"kept", "gone by then"} {
		body := []byte("Subject: " + subject + "\r\n\r\nbody")
		f.seed(t, blobPath(testutil.SHA256Hex(body)), body)
	}
	kept := []byte("Subject: kept\r\n\r\nbody")
	f = f.recovered(t)
	if err := os.Remove(filepath.Join(f.dataDir, blobPath(testutil.SHA256Hex([]byte("Subject: gone by then\r\n\r\nbody"))))); err != nil {
		t.Fatal(err)
	}

	assertFinished(t, f.check(t), opstatus.IntegrityCounts{UnreferencedOriginal: 1})
	f.assertUnreferenced(t, opstatus.UnreferencedOriginal{ContentHash: testutil.SHA256Hex(kept), Size: int64(len(kept))})
	if got := f.status.ProblemCount(); got != 1 {
		t.Errorf("problem count = %d, want 1", got)
	}
}

// The original of a deleted message isn't a finding, whether it's still
// there for the cleanup, gone before it, or removed by it.
func TestCheckIgnoresPendingDeletions(t *testing.T) {
	f := newFixture(t)
	f.withAccounts(t)
	ctx := t.Context()
	waiting, gone, cleaned := f.storeMail(t, "waiting"), f.storeMail(t, "gone"), f.storeMail(t, "cleaned")
	for i, message := range []Message{waiting, gone, cleaned} {
		if err := f.archive.DeleteMessage(ctx, fmt.Sprint("deletion-key-", i), 1, message.ID); err != nil {
			t.Fatal(err)
		}
	}
	f.removeOriginal(t, gone)
	if err := f.archive.FinishRemovals(ctx, []int64{cleaned.ID}); err != nil {
		t.Fatal(err)
	}
	if n, err := f.archive.Cleanup(ctx, 10); err != nil || n != 1 {
		t.Fatalf("cleanup = %d, %v; want 1", n, err)
	}

	assertFinished(t, f.check(t), opstatus.IntegrityCounts{})
	f.assertNoFailures(t)
}

// A check that can't read the catalog or part of blobs/ stops and says why. It
// doesn't report what it couldn't see, and earlier findings stay.
func TestCheckStops(t *testing.T) {
	for _, tt := range []struct {
		name  string
		want  opstatus.IntegrityStopCause
		spoil func(t *testing.T, f *fixture, message Message)
	}{
		{"a closed directory", opstatus.StopCausePermissionDenied, func(t *testing.T, f *fixture, message Message) {
			if os.Geteuid() == 0 {
				t.Skip("root reads every directory")
			}
			dir := filepath.Dir(filepath.Dir(f.archive.blobPath(message.ContentHash)))
			if err := os.Chmod(dir, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(dir, 0o700) })
		}},
		{"no blobs directory", opstatus.StopCauseStorageUnreadable, func(t *testing.T, f *fixture, _ Message) {
			if err := os.RemoveAll(filepath.Join(f.dataDir, "blobs")); err != nil {
				t.Fatal(err)
			}
		}},
		{"a file in its place", opstatus.StopCauseStorageUnreadable, func(t *testing.T, f *fixture, _ Message) {
			blobs := filepath.Join(f.dataDir, "blobs")
			if err := errors.Join(os.RemoveAll(blobs), os.WriteFile(blobs, nil, 0o600)); err != nil {
				t.Fatal(err)
			}
		}},
		{"a disk that goes away during the check", opstatus.StopCauseStorageUnreadable, func(t *testing.T, f *fixture, message Message) {
			f.onInspect(message, func(look func() blobState) blobState {
				blobs := filepath.Join(f.dataDir, "blobs")
				// The empty directory is the mount point that's left.
				if err := errors.Join(os.Rename(blobs, blobs+"-gone"), os.Mkdir(blobs, 0o700)); err != nil {
					t.Error(err)
				}
				return look()
			})
		}},
		{"a catalog that can't be opened", opstatus.StopCauseStorageError, func(t *testing.T, f *fixture, _ Message) {
			// Closes the open connection, so the check needs a new one.
			f.db.Reader.SetMaxIdleConns(0)
			catalog := filepath.Join(f.dataDir, "catalog.db")
			if err := errors.Join(os.Rename(catalog, catalog+"-gone"), os.Mkdir(catalog, 0o700)); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			message, removed := f.storeMail(t, "one"), f.storeMail(t, "removed")
			f.removeOriginal(t, removed)
			assertFinished(t, f.check(t), opstatus.IntegrityCounts{MissingOriginal: 1})
			tt.spoil(t, f, message)

			snapshot := f.check(t)

			check := snapshot.Integrity
			if check.State != opstatus.IntegrityStopped || check.StopCause != tt.want || check.StoppedAt == nil {
				t.Errorf("the check is %+v, want stopped with %s", check, tt.want)
			}
			if check.LastFinishedAt == nil || snapshot.MissingOriginalTotal != 1 || len(snapshot.Failures) != 1 {
				t.Errorf("the finding of the check before is gone: %+v", snapshot)
			}
		})
	}
}

// A capture holds its blob in place for a moment before the catalog has it.
// The check waits for the capture instead of reporting that blob.
func TestCheckWaitsForACapture(t *testing.T) {
	f := newFixture(t)
	body := []byte("Subject: in between\r\n\r\nbody")
	blob := filepath.Join(f.dataDir, blobPath(testutil.SHA256Hex(body)))
	// The writer has one connection, so holding it stops the commit.
	writer, err := f.db.Writer.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(func() { writer.Close() })
	defer release()
	imported := beginConcurrentImport(t, f, body, "between.eml")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(blob); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) || time.Now().After(deadline) {
			t.Fatalf("the blob isn't in place: %v", err)
		}
		time.Sleep(time.Millisecond)
	}

	f.runChecks(t)
	f.startCheck(t)
	// Long enough for a check that doesn't wait to end.
	time.Sleep(300 * time.Millisecond)
	if state := f.status.Snapshot().Integrity.State; state != opstatus.IntegrityRunning {
		t.Fatalf("the check is %s while the capture hasn't committed, want running", state)
	}
	release()
	awaitConcurrentImport(t, imported)

	assertFinished(t, f.awaitCheck(t), opstatus.IntegrityCounts{})
	f.assertUnreferenced(t)
}

// onInspect lets act stand in for the check's look at the message's original.
// act gets the real one. Whatever act does with the archive isn't intercepted.
func (f *fixture) onInspect(message Message, act func(look func() blobState) blobState) {
	f.archive.inspectBlob = func(path, contentHash string) blobState {
		look := func() blobState { return inspectBlob(path, contentHash) }
		if contentHash != message.ContentHash {
			return look()
		}
		f.archive.inspectBlob = inspectBlob
		return act(look)
	}
}

// A message deleted between the check's read of its row and of its original
// isn't a finding, even when the status never heard of the deletion, as after
// a commit that reported an error and went through.
func TestCheckDuringADeletion(t *testing.T) {
	f := newFixture(t)
	f.withAccounts(t)
	message := f.storeMail(t, "deleted meanwhile")
	unheard := f.restarted(t).archive
	f.onInspect(message, func(look func() blobState) blobState {
		ctx := t.Context()
		if err := unheard.DeleteMessage(ctx, "deletion-key-0001", 1, message.ID); err != nil {
			t.Error(err)
		}
		if err := unheard.FinishRemovals(ctx, []int64{message.ID}); err != nil {
			t.Error(err)
		}
		if n, err := unheard.Cleanup(ctx, 10); err != nil || n != 1 {
			t.Errorf("cleanup = %d, %v; want 1", n, err)
		}
		return look()
	})

	assertFinished(t, f.check(t), opstatus.IntegrityCounts{})
	f.assertNoFailures(t)
}

// An original imported again after the check found it missing isn't a
// finding any more when the check gets to report it.
func TestCheckDuringARestore(t *testing.T) {
	f := newFixture(t)
	body := []byte("Subject: restored meanwhile\r\n\r\nbody")
	message := f.importBytes(t, body, nil).(Stored).Message
	f.removeOriginal(t, message)
	f.onInspect(message, func(look func() blobState) blobState {
		found := look()
		if stored, ok := f.importBytes(t, body, nil).(Stored); !ok || stored.Outcome != Restored {
			t.Errorf("the import = %+v, want restored", stored)
		}
		return found
	})

	snapshot := f.check(t)

	assertFinished(t, snapshot, opstatus.IntegrityCounts{})
	if len(snapshot.Failures) != 1 || !snapshot.Failures[0].Restored || snapshot.MissingOriginalTotal != 0 {
		t.Errorf("failures = %+v, want only the import's restored event", snapshot.Failures)
	}
}

// Captures, imports, and deletions beside running checks give no finding.
func TestCheckBesideOtherWork(t *testing.T) {
	const rounds = 60
	f := newFixture(t)
	f.withAccounts(t)
	for i := range 40 {
		f.storeMail(t, fmt.Sprint("standing ", i))
	}
	f.runChecks(t)

	var work sync.WaitGroup
	work.Go(func() {
		for i := range rounds {
			f.importBytes(t, fmt.Appendf(nil, "Subject: imported %d\r\n\r\nbody", i), nil)
		}
	})
	work.Go(func() {
		for i := range rounds {
			f.storeEntry(t, fmt.Appendf(nil, "Subject: host import %d\r\n\r\nbody", i), entryMeta("Archive", fmt.Sprint(i, ".eml")))
		}
	})
	work.Go(func() {
		ctx := context.Background()
		for i := range rounds {
			// Every other body comes back after its deletion.
			body := fmt.Appendf(nil, "Subject: deleted %d\r\n\r\nbody", i/2)
			stored, ok := f.importBytes(t, body, nil).(Stored)
			if !ok {
				t.Error("an import failed")
				return
			}
			if err := errors.Join(
				f.archive.DeleteMessage(ctx, fmt.Sprint("deletion-key-", i), 1, stored.Message.ID),
				f.archive.FinishRemovals(ctx, []int64{stored.Message.ID}),
			); err != nil {
				t.Error(err)
			}
			if _, err := f.archive.Cleanup(ctx, 10); err != nil {
				t.Error(err)
			}
		}
	})
	var done atomic.Bool
	go func() {
		work.Wait()
		done.Store(true)
	}()

	checks := 0
	for last := false; !last; checks++ {
		// One check starts after the work ended.
		last = done.Load()
		f.startCheck(t)
		assertFinished(t, f.awaitCheck(t), opstatus.IntegrityCounts{})
	}
	if checks < 2 {
		t.Errorf("%d checks ran, want at least one beside the work", checks)
	}
	f.assertNoFailures(t)
	f.assertUnreferenced(t)
}

func TestCheckProgress(t *testing.T) {
	f := newFixture(t)
	f.storeMail(t, "one")
	second := f.storeMail(t, "two")
	f.storeMail(t, "three")
	type progress struct{ checked, total int64 }
	var seen []progress
	observe := func(path, contentHash string) blobState {
		check := f.status.Snapshot().Integrity
		seen = append(seen, progress{check.Checked, check.Total})
		return inspectBlob(path, contentHash)
	}
	f.archive.inspectBlob = func(path, contentHash string) blobState {
		if contentHash == second.ContentHash {
			// Two messages arrive while the check runs.
			f.archive.inspectBlob = inspectBlob
			f.storeMail(t, "four")
			f.storeMail(t, "five")
			f.archive.inspectBlob = observe
		}
		return observe(path, contentHash)
	}

	check := f.check(t).Integrity

	want := []progress{{0, 3}, {1, 3}, {2, 3}, {3, 3}, {4, 4}}
	if !slices.Equal(seen, want) {
		t.Errorf("progress before each original = %v, want %v", seen, want)
	}
	if check.State != opstatus.IntegrityFinished || check.Checked != 0 || check.Total != 0 {
		t.Errorf("after the finish the check is %+v, want no progress", check)
	}
}

func TestStartIntegrityCheckTwice(t *testing.T) {
	f := newFixture(t)
	f.storeMail(t, "one")

	check, started := f.archive.StartIntegrityCheck(t.Context())
	if !started || check.State != opstatus.IntegrityRunning || check.Total != 1 {
		t.Fatalf("the first start = %+v, %t; want a running check of 1 original", check, started)
	}
	if again, started := f.archive.StartIntegrityCheck(t.Context()); started || again != check {
		t.Fatalf("the second start = %+v, %t; want the running check", again, started)
	}
	stop := f.runChecks(t)
	assertFinished(t, f.awaitCheck(t), opstatus.IntegrityCounts{})
	// The status shows the finish before the log does.
	stop()
	if n := strings.Count(f.log.String(), "integrity check finished"); n != 1 {
		t.Errorf("%d checks finished, want 1", n)
	}
}

// The server's shutdown ends the check, which then publishes nothing.
func TestCheckEndsWithItsContext(t *testing.T) {
	f := newFixture(t)
	message := f.storeMail(t, "one")
	f.removeOriginal(t, message)
	reached, release := make(chan struct{}), make(chan struct{})
	f.archive.inspectBlob = func(path, contentHash string) blobState {
		close(reached)
		<-release
		return inspectBlob(path, contentHash)
	}
	stop := f.runChecks(t)
	f.startCheck(t)
	<-reached
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		stop()
	}()
	// stop cancels before it waits, so this gives the cancel time to land.
	time.Sleep(50 * time.Millisecond)
	close(release)
	<-stopped

	f.assertNoFailures(t)
	if check := f.status.Snapshot().Integrity; check.LastFinishedAt != nil || check.StoppedAt != nil {
		t.Errorf("the check is %+v, want no result", check)
	}
}
