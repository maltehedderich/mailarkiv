package search

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// batchLog records each batch the indexer sent, with the cursor stored when
// its answer had been handled.
type batchLog struct {
	f       *fixture
	mu      sync.Mutex
	batches []loggedBatch
}

type loggedBatch struct {
	messages  []int64
	documents int
	commit    bool
	cursor    int64
}

func (l *batchLog) record(batch sentBatch) {
	var cursor int64
	if err := l.f.db.Reader.QueryRow("SELECT cursor FROM search_generation WHERE id = ?", batch.generation).Scan(&cursor); err != nil {
		l.f.t.Error(err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.batches = append(l.batches, loggedBatch{batch.messages, batch.documents, batch.commit, cursor})
}

func (l *batchLog) list() []loggedBatch {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.batches)
}

func watchBatches(f *fixture) *batchLog {
	log := &batchLog{f: f}
	f.module.batchSent = log.record
	return log
}

func TestBatchesCommitWhenTheQueueIsEmpty(t *testing.T) {
	tests := []struct {
		name     string
		messages int
		bytes    int
		sizes    []int
	}{
		{"default bounds", 0, 0, []int{5}},
		{"500 messages lowered to 2", 2, 0, []int{2, 2, 1}},
		{"32 MiB lowered below one document", 0, 1, []int{1, 1, 1, 1, 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, testutil.SearchBinary(t))
			if tt.messages > 0 {
				f.module.batchMessages = tt.messages
			}
			if tt.bytes > 0 {
				f.module.batchBytes = tt.bytes
			}
			for _, name := range []string{"plain-text.eml", "html-only.eml", "attachment.eml", "recipients.eml", "no-date.eml"} {
				f.importFixture(name)
			}
			f.runProcessing()
			f.waitForProcessed(5)
			batches := watchBatches(f)
			f.runSearch()
			f.waitForIndexing(IndexingUpToDate)

			got := batches.list()
			if len(got) != len(tt.sizes) {
				t.Fatalf("batches %+v, want sizes %v", got, tt.sizes)
			}
			var seen []int64
			for i, batch := range got {
				last := i == len(got)-1
				if len(batch.messages) != tt.sizes[i] || batch.documents != tt.sizes[i] || batch.commit != last {
					t.Errorf("batch %d is %+v, want %d messages, committed %t", i, batch, tt.sizes[i], last)
				}
				// The cursor moves only after a commit's answer.
				wantCursor := int64(0)
				if last {
					wantCursor = 5
				}
				if batch.cursor != wantCursor {
					t.Errorf("after batch %d the cursor is %d, want %d", i, batch.cursor, wantCursor)
				}
				seen = append(seen, batch.messages...)
			}
			if len(seen) != 5 {
				t.Errorf("batches sent %v, want 5 messages", seen)
			}
		})
	}
}

func TestUnreadableMessageGetsNoDocument(t *testing.T) {
	f := newFixture(t, testutil.SearchBinary(t))
	unreadable := f.collectBytes(unreadableMessage())
	plan := f.importFixture("plain-text.eml")
	f.runProcessing()
	f.waitForProcessed(2)
	batches := watchBatches(f)
	f.runSearch()
	f.waitForIndexing(IndexingUpToDate)

	got := batches.list()
	if len(got) != 1 || !slices.Contains(got[0].messages, unreadable) || got[0].documents != 1 || got[0].cursor != 2 {
		t.Errorf("batches %+v, want one holding %d without a document, and the cursor at 2", got, unreadable)
	}
	if ids := f.ids("teilwort"); len(ids) != 0 {
		t.Errorf("a word of the unreadable message finds %v", ids)
	}
	if ids := f.ids("steht"); !slices.Equal(ids, []int64{plan}) {
		t.Errorf("steht finds %v, want %d", ids, plan)
	}
}

func TestMissingOriginalIsIndexedFromItsSummary(t *testing.T) {
	f := newFixture(t, testutil.SearchBinary(t))
	contract := f.importFixture("attachment.eml")
	f.runProcessing()
	f.waitForProcessed(1)
	hash := f.archiveHash(contract)
	if err := os.Remove(filepath.Join(f.dataDir, "blobs", hash[0:2], hash[2:4], hash)); err != nil {
		t.Fatal(err)
	}

	f.runSearch()
	f.waitForIndexing(IndexingUpToDate)
	for _, words := range []string{"vertrag", "dora klein"} {
		if got := f.ids(words); !slices.Equal(got, []int64{contract}) {
			t.Errorf("%q finds %v, want %d from the summary", words, got, contract)
		}
	}
	if got := f.ids("anbei"); len(got) != 0 {
		t.Errorf("a body word finds %v without the original", got)
	}
	missing := f.failures(opstatus.StoredOriginalMissing)
	if len(missing) == 0 || *missing[0].MessageID != contract {
		t.Errorf("events %+v, want stored_original_missing for %d", missing, contract)
	}
}

func TestFailedBatchWaitsAndIsSentAgain(t *testing.T) {
	f := newFixture(t, testutil.SearchBinary(t))
	f.importFixture("plain-text.eml")
	f.runProcessing()
	// Otherwise the build may finish empty, and the first message joins the
	// failing batch.
	f.waitForProcessed(1)

	var mu sync.Mutex
	var waits []time.Duration
	// restoreAt says after how many waits the directory is writable again.
	restoreAt := 3
	var generation string
	f.module.retryAfter = func(d time.Duration) <-chan time.Time {
		mu.Lock()
		waits = append(waits, d)
		if len(waits) == restoreAt {
			if err := os.Chmod(generation, 0o700); err != nil {
				t.Error(err)
			}
		}
		mu.Unlock()
		return time.After(time.Millisecond)
	}
	waitsSoFar := func() []time.Duration {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(waits)
	}
	f.runSearch()
	f.waitForIndexing(IndexingUpToDate)
	rows := f.generations()
	generation = filepath.Join(f.dataDir, "index", itoa64(rows[0].id))

	if err := os.Chmod(generation, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(generation, 0o700) })
	report := f.importFixture("html-only.eml")
	f.waitFor("the batch to commit", func() bool { return slices.Equal(f.ids("quartals"), []int64{report}) })

	if got, want := waitsSoFar(), []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}; !slices.Equal(got, want) {
		t.Errorf("waits %v, want %v", got, want)
	}
	if got := f.failureCount(opstatus.IndexWriteFailed); got != 3 {
		t.Fatalf("%d index_write_failed failures, want 3", got)
	}
	for _, event := range f.failures(opstatus.IndexWriteFailed) {
		d := event.Detail
		if d == nil || d.GenerationID == nil || d.FirstMessageID == nil || d.LastMessageID == nil {
			t.Errorf("detail %+v, want generation and message IDs", d)
			continue
		}
		if *d.GenerationID != rows[0].id || *d.FirstMessageID != report || *d.LastMessageID != report ||
			d.Cause != opstatus.CausePermissionDenied {
			t.Errorf("detail generation %d, messages %d to %d, cause %s; want generation %d, message %d, permission_denied",
				*d.GenerationID, *d.FirstMessageID, *d.LastMessageID, d.Cause, rows[0].id, report)
		}
	}

	// A committed batch resets the wait.
	mu.Lock()
	restoreAt = 4
	mu.Unlock()
	if err := os.Chmod(generation, 0o500); err != nil {
		t.Fatal(err)
	}
	contract := f.importFixture("attachment.eml")
	f.waitFor("the second batch to commit", func() bool { return slices.Equal(f.ids("vertrag"), []int64{contract}) })
	if got := waitsSoFar(); len(got) != 4 || got[3] != time.Second {
		t.Errorf("waits %v, want a fourth of 1 s", got)
	}
}

// A message archived after the index last caught up isn't in a search's answer
// or in Select all's. Both count it as not included.
func TestSearchCountsWhatIsNotIncluded(t *testing.T) {
	f := newFixture(t, testutil.SearchBinary(t))
	plan := f.importFixture("plain-text.eml")
	ctx, stopProcessing := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.processor.Run(ctx)
	}()
	f.waitForProcessed(1)
	stopProcessing()
	<-done
	f.runSearch()
	f.waitForIndexing(IndexingUpToDate)

	f.importFixture("html-only.eml")
	result, err := f.module.Search(context.Background(), Query{Words: "wochenplan", Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rows) != 1 || result.Rows[0].ID != plan || result.Total != 1 || result.NotIncluded != 1 || result.FullList {
		t.Errorf("result %+v, want %d, total 1, 1 not included", result, plan)
	}
	if result.Rows[0].Summary == nil || *result.Rows[0].Summary.Subject != "Wochenplan" {
		t.Errorf("row %+v, want the list row with its summary", result.Rows[0])
	}
	matching, err := f.matching(Query{Words: "wochenplan"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(matching.IDs, []int64{plan}) || matching.Total != 1 || matching.NotIncluded != 1 {
		t.Errorf("matching = %+v, want only %d, total 1, 1 not included", matching, plan)
	}

	// Words without letters or digits give the full list.
	result, err = f.module.Search(context.Background(), Query{Words: " -- ", Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !result.FullList || result.Total != 2 || len(result.Rows) != 2 || result.NotIncluded != 0 {
		t.Errorf("result %+v, want the full list of 2", result)
	}
}

func TestCallLimitValues(t *testing.T) {
	tests := []struct {
		operation opstatus.Operation
		want      time.Duration
	}{
		{opstatus.OperationOpen, 60 * time.Second},
		{opstatus.OperationIndex, 120 * time.Second},
		{opstatus.OperationSearch, 12 * time.Second},
		{opstatus.OperationMaintain, 30 * time.Minute},
		{opstatus.OperationClose, 60 * time.Second},
	}
	for _, tt := range tests {
		if got := callLimit(tt.operation); got != tt.want {
			t.Errorf("%s: limit %s, want %s", tt.operation, got, tt.want)
		}
	}
}

// Keep the original unavailable so indexing reads the saved sender even
// when the current parser would already recover it from the original.
func (f *fixture) seedFallbackSender() {
	f.t.Helper()
	id := f.importBytes([]byte("From: Ben <ben@sender.test >\r\nSubject: Another\r\n\r\nBody"))
	f.runProcessing()
	f.waitForProcessed(2)
	hash := f.archiveHash(id)
	if err := os.Remove(filepath.Join(f.dataDir, "blobs", hash[:2], hash[2:4], hash)); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.db.Writer.Exec("UPDATE message_summary SET sender_name='Ben <ben@sender.test >', sender_address=NULL WHERE message_id=?", id); err != nil {
		f.t.Fatal(err)
	}
}

const correctSummaries = `
UPDATE message_summary SET has_attachments=0 WHERE message_id=1;
UPDATE message_summary SET sender_name='Ben', sender_address='ben@sender.test' WHERE message_id=2;
INSERT INTO index_update (message_id) VALUES (1), (2)`

func (f *fixture) checkSenderFilters(want int) {
	f.t.Helper()
	for _, from := range []string{"ben@sender.test", "sender.test"} {
		matches, err := f.matching(Query{From: from}, 10)
		if err != nil || matches.Total != want {
			f.t.Fatalf("From %q gave %v, %v, want %d", from, matches, err, want)
		}
	}
}

func TestIndexUpdate(t *testing.T) {
	f := newFixture(t, testutil.SearchBinary(t))
	id := f.importFixture("plain-text.eml")
	f.seedFallbackSender()
	if _, err := f.db.Writer.Exec("UPDATE message_summary SET has_attachments=1 WHERE message_id=?", id); err != nil {
		t.Fatal(err)
	}
	stop := f.startSearch()
	f.waitForIndexing(IndexingUpToDate)
	check := func(want int) {
		t.Helper()
		matches, err := f.matching(Query{HasAttachments: true}, 10)
		if err != nil || matches.Total != want {
			t.Fatalf("attachment filter %v, %v, want %d", matches, err, want)
		}
		if ids := f.ids("wochenplan"); !slices.Equal(ids, []int64{id}) {
			t.Fatalf("word matches %v", ids)
		}
	}
	check(1)
	f.checkSenderFilters(0)
	stop()
	for range 2 {
		// The second pass replays an update committed before acknowledgement.
		if _, err := f.db.Writer.Exec(correctSummaries); err != nil {
			t.Fatal(err)
		}
		f.newModule()
		stop = f.startSearch()
		f.waitForIndexing(IndexingUpToDate)
		check(0)
		f.checkSenderFilters(1)
		if pending, err := f.archive.IndexUpdates(t.Context(), 1); err != nil || len(pending) != 0 {
			t.Fatalf("pending updates %v, %v", pending, err)
		}
		stop()
	}
}

func TestIndexUpdateDuringRebuild(t *testing.T) {
	f := newFixture(t, testutil.SearchBinary(t))
	account := f.account()
	id := f.importFixture("plain-text.eml")
	f.seedFallbackSender()
	if _, err := f.db.Writer.Exec("UPDATE message_summary SET has_attachments=1 WHERE message_id=?", id); err != nil {
		t.Fatal(err)
	}
	// The second batch has just committed the old flag to the rebuild.
	batches := 0
	f.module.batchSent = func(b sentBatch) {
		batches++
		if batches == 2 {
			if _, err := f.db.Writer.Exec(correctSummaries); err != nil {
				t.Error(err)
			}
		}
	}
	f.runSearch()
	f.waitForIndexing(IndexingUpToDate)
	f.checkSenderFilters(0)
	old := f.activeID()
	if _, err := f.module.StartRebuild(t.Context(), account); err != nil {
		t.Fatal(err)
	}
	f.waitFor("rebuilt generation", func() bool { return f.activeID() != old })
	f.waitForIndexing(IndexingUpToDate)
	f.checkSenderFilters(1)
	if matches, err := f.matching(Query{HasAttachments: true}, 10); err != nil || matches.Total != 0 {
		t.Fatalf("attachment filter after swap %v, %v", matches, err)
	}
	if ids := f.ids("wochenplan"); !slices.Equal(ids, []int64{id}) {
		t.Fatalf("word matches %v", ids)
	}
}

func TestDeleteDuringRebuild(t *testing.T) {
	f := newFixture(t, testutil.SearchBinary(t))
	ctx := t.Context()
	account := f.account()
	broken, err := os.ReadFile("../mailparse/testdata/malformed/broken-base64.eml")
	if err != nil {
		t.Fatal(err)
	}
	id := f.importBytes(broken)
	f.runProcessing()
	f.waitForProcessed(1)
	batches := 0
	f.module.batchSent = func(b sentBatch) {
		batches++
		if batches != 2 {
			return
		}
		if err := f.archive.StartOperation(ctx, "delete", account, archive.Delete, []int64{id}); err != nil {
			t.Error(err)
			return
		}
		if _, err := f.module.Search(ctx, Query{Words: "bericht", Page: 1}); !errors.Is(err, ErrDeleting) {
			t.Errorf("search while deleting: %v", err)
		}
		if _, err := f.module.MatchingIDs(ctx, Query{Words: "bericht"}, 10); !errors.Is(err, ErrDeleting) {
			t.Errorf("selection while deleting: %v", err)
		}
	}
	f.runSearch()
	f.waitForIndexing(IndexingUpToDate)
	if !slices.Equal(f.ids("bericht"), []int64{id}) {
		t.Fatal("missing initial document")
	}
	old := f.activeID()
	if _, err := f.module.StartRebuild(ctx, account); err != nil {
		t.Fatal(err)
	}
	f.waitFor("rebuilt generation", func() bool { return f.activeID() != old })
	f.waitFor("cleanup", func() bool { op, err := f.archive.Operation(ctx, "delete", account); return err == nil && op.Done == 1 })
	if result := f.search("bericht"); result.Total != 0 || result.NotIncluded != 0 {
		t.Fatalf("deleted document in rebuild: %+v", result)
	}
	next := f.importBytes(broken)
	f.waitForProcessed(2)
	f.waitFor("recapture indexed", func() bool { return slices.Equal(f.ids("bericht"), []int64{next}) })
}

func TestRetryRemovesUnreadableDocumentAheadOfCursor(t *testing.T) {
	f := newFixture(t, testutil.SearchBinary(t))
	ctx := t.Context()
	account := f.account()
	broken, err := os.ReadFile("../mailparse/testdata/malformed/broken-base64.eml")
	if err != nil {
		t.Fatal(err)
	}
	id := f.importBytes(broken)
	if _, err := f.archive.RecordProcessed(ctx, id, archive.ProcessingResult{
		Trusted: true, State: archive.ProcessedWithProblems, ListDate: time.Unix(1, 0), Summary: &archive.Summary{}, Problems: []archive.Problem{{Kind: "invalid_encoding"}},
	}); err != nil {
		t.Fatal(err)
	}
	stop := f.startSearch()
	f.waitForIndexing(IndexingUpToDate)
	if !slices.Equal(f.ids("bericht"), []int64{id}) {
		t.Fatal("missing initial document")
	}
	stop()
	// Simulate a crash after the search commit, before saving the cursor.
	if _, err := f.db.Writer.Exec("UPDATE search_generation SET cursor=0"); err != nil {
		t.Fatal(err)
	}
	if err := f.archive.StartOperation(ctx, "retry", account, archive.Retry, []int64{id}); err != nil {
		t.Fatal(err)
	}
	if err := f.archive.RecordRetry(ctx, id, archive.ProcessingResult{Trusted: true, State: archive.Unreadable, ListDate: time.Unix(1, 0), Problems: []archive.Problem{{Kind: "malformed_structure"}}}); err != nil {
		t.Fatal(err)
	}
	f.newModule()
	f.runSearch()
	f.waitForIndexing(IndexingUpToDate)
	if result := f.search("bericht"); result.Total != 0 || result.NotIncluded != 0 {
		t.Fatalf("old document after retry: %+v", result)
	}
}

// stage is how far the deletion of message id has got.
func (f *fixture) stage(id int64) string {
	f.t.Helper()
	var stage string
	if err := f.db.Reader.QueryRow("SELECT stage FROM problem_item WHERE message_id = ?", id).Scan(&stage); err != nil {
		f.t.Fatal(err)
	}
	return stage
}

// holdCleanup takes the blob directory's lock that cleanup needs to remove
// an original, and returns its release.
func (f *fixture) holdCleanup() (release func()) {
	f.t.Helper()
	dir, err := os.Open(filepath.Join(f.dataDir, "blobs"))
	if err != nil {
		f.t.Fatal(err)
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		dir.Close()
		f.t.Fatal(err)
	}
	release = sync.OnceFunc(func() { dir.Close() })
	f.t.Cleanup(release)
	return release
}

// A deletion accepted while the search process is down waits for it. Until
// the index has removed the message, Search and Select all refuse, and the
// search epoch says why. Once removed, they find the rest while only the
// original's cleanup waits, and that cleanup changes nothing they see.
// Deleting the newest message doesn't let the index skip a later capture.
func TestDeletionWaitsForTheIndex(t *testing.T) {
	f := newFixture(t, testutil.SearchBinary(t))
	ctx := t.Context()
	account := f.account()
	older := f.importNote(1)
	newest := f.importNote(2)
	f.runProcessing()
	f.waitForProcessed(2)
	stop := f.startSearch()
	f.waitForIndexing(IndexingUpToDate)
	if ids := f.ids("notiz"); len(ids) != 2 {
		t.Fatalf("notiz finds %v, want both notes", ids)
	}
	before, err := f.archive.SearchEpoch(ctx)
	if err != nil || before < 0 {
		t.Fatalf("the epoch before = %d, %v", before, err)
	}

	stop()
	if err := f.archive.DeleteMessage(ctx, "sheet-deletion-key-0001", account, newest); err != nil {
		t.Fatal(err)
	}
	if epoch, err := f.archive.SearchEpoch(ctx); err != nil || epoch != -1 {
		t.Errorf("the epoch while the removal waits = %d, %v; want -1", epoch, err)
	}
	if _, err := f.module.Search(ctx, Query{Words: "notiz", Page: 1}); !errors.Is(err, ErrDeleting) {
		t.Errorf("search while the removal waits: %v, want ErrDeleting", err)
	}
	if _, err := f.module.MatchingIDs(ctx, Query{Words: "notiz"}, 10); !errors.Is(err, ErrDeleting) {
		t.Errorf("Select all while the removal waits: %v, want ErrDeleting", err)
	}

	release := f.holdCleanup()
	f.newModule()
	f.runSearch()
	f.waitFor("the index's removal", func() bool { return f.stage(newest) == "unlink" })
	removed, err := f.archive.SearchEpoch(ctx)
	if err != nil || removed < 0 || removed == before {
		t.Errorf("the epoch after the removal = %d, %v; want a new one, not %d", removed, err, before)
	}
	if result := f.search("notiz"); result.Total != 1 || len(result.Rows) != 1 || result.Rows[0].ID != older || result.NotIncluded != 0 {
		t.Errorf("notiz finds %+v while cleanup waits, want only note %d", result, older)
	}
	if result := f.search("notiz2"); result.Total != 0 || len(result.Rows) != 0 {
		t.Errorf("the deleted note's word finds %+v", result)
	}
	if matching, err := f.module.MatchingIDs(ctx, Query{Words: "notiz"}, 10); err != nil || !slices.Equal(matching.IDs, []int64{older}) || matching.Total != 1 {
		t.Errorf("Select all while cleanup waits = %+v, %v; want only %d", matching, err, older)
	}
	if op, err := f.archive.Operation(ctx, "sheet-deletion-key-0001", account); err != nil || op.Done != 0 {
		t.Errorf("the operation while cleanup waits = %+v, %v; want not done", op, err)
	}

	release()
	f.waitFor("cleanup", func() bool {
		op, err := f.archive.Operation(ctx, "sheet-deletion-key-0001", account)
		return err == nil && op.Done == 1
	})
	if epoch, err := f.archive.SearchEpoch(ctx); err != nil || epoch != removed {
		t.Errorf("the epoch after cleanup = %d, %v; want %d", epoch, err, removed)
	}
	next := f.importNote(3)
	f.waitFor("the next capture in the index", func() bool { return slices.Equal(f.ids("notiz3"), []int64{next}) })
	// A message is searchable just before the cursor that NotIncluded reads is saved.
	f.waitForIndexing(IndexingUpToDate)
	if result := f.search("notiz"); result.Total != 2 || result.NotIncluded != 0 {
		t.Errorf("notiz finds %+v, want notes %d and %d", result, older, next)
	}
}
