package archive

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
)

// catalogState is what a refused or rolled-back operation must leave as it
// was: the mail, its history and processing data, and the audit rows.
type catalogState struct {
	messages, observations, summaries, problems int
	rereads, indexUpdates                       int
	operations, items                           int
	blobs                                       []string
}

func (f *fixture) catalogState(t *testing.T) catalogState {
	t.Helper()
	return catalogState{
		messages:     f.count(t, "SELECT COUNT(*) FROM message"),
		observations: f.count(t, "SELECT COUNT(*) FROM source_observation"),
		summaries:    f.count(t, "SELECT COUNT(*) FROM message_summary"),
		problems:     f.count(t, "SELECT COUNT(*) FROM message_problem"),
		rereads:      f.count(t, "SELECT COUNT(*) FROM reread"),
		indexUpdates: f.count(t, "SELECT COUNT(*) FROM index_update"),
		operations:   f.count(t, "SELECT COUNT(*) FROM problem_operation"),
		items:        f.count(t, "SELECT COUNT(*) FROM problem_item"),
		blobs:        files(t, filepath.Join(f.dataDir, "blobs")),
	}
}

func (f *fixture) assertUnchanged(t *testing.T, what string, before catalogState) {
	t.Helper()
	if after := f.catalogState(t); !reflect.DeepEqual(after, before) {
		t.Errorf("%s changed the catalog from %+v to %+v", what, before, after)
	}
}

// withAccounts adds accounts 1 and 2, which operations name as their actor.
func (f *fixture) withAccounts(t *testing.T) {
	t.Helper()
	if _, err := f.db.Writer.Exec("INSERT INTO account (id, email, password_hash, created_at) VALUES (1,'admin@example.test','unused',0),(2,'other@example.test','unused',0)"); err != nil {
		t.Fatal(err)
	}
}

// queue puts a message in both work queues.
func (f *fixture) queue(t *testing.T, id int64) {
	t.Helper()
	for _, query := range []string{"INSERT INTO reread (message_id) VALUES (?)", "INSERT INTO index_update (message_id) VALUES (?)"} {
		if _, err := f.db.Writer.Exec(query, id); err != nil {
			t.Fatal(err)
		}
	}
}

// updateIDs returns the IDs of the waiting search updates, which must be for
// the messages in want.
func (f *fixture) updateIDs(t *testing.T, want ...int64) []int64 {
	t.Helper()
	updates, err := f.archive.IndexUpdates(t.Context(), 10)
	if err != nil {
		t.Fatal(err)
	}
	var ids, messages []int64
	for _, update := range updates {
		ids = append(ids, update.ID)
		messages = append(messages, update.Message.ID)
	}
	if !slices.Equal(messages, want) {
		t.Fatalf("search updates wait for messages %v, want %v", messages, want)
	}
	return ids
}

func mailWithSubject(subject string) []byte {
	return []byte("Subject: " + subject + "\r\n\r\nbody of " + subject)
}

func (f *fixture) storeMail(t *testing.T, subject string) Message {
	t.Helper()
	return f.importBytes(t, mailWithSubject(subject), nil).(Stored).Message
}

func assertStale(t *testing.T, what string, err error, want ...int64) {
	t.Helper()
	stale, ok := errors.AsType[*UnknownMessagesError](err)
	if !ok || !slices.Equal(stale.IDs, want) {
		t.Errorf("%s = %v, want unknown messages %v", what, err, want)
	}
}

// A message repaired after it was selected on Processing problems can't be
// retried or deleted through that selection, alone or with others. The
// message sheet can still delete it, and its key replays only itself.
func TestRepairedSelection(t *testing.T) {
	f := newFixture(t)
	f.withAccounts(t)
	ctx := t.Context()
	broken := f.storeMail(t, "broken")
	repaired := f.storeMail(t, "repaired")
	f.record(t, broken.ID, unreadableAt(testNow))
	f.record(t, repaired.ID, unreadableAt(testNow))

	if err := f.archive.StartOperation(ctx, "repair-operation-key", 1, Retry, []int64{repaired.ID}); err != nil {
		t.Fatal(err)
	}
	result := ProcessingResult{Trusted: true, State: Processed, ListDate: testNow, Summary: &Summary{Subject: text("repaired")}}
	if err := f.archive.RecordRetry(ctx, repaired.ID, result); err != nil {
		t.Fatal(err)
	}
	if err := f.archive.FinishIndexUpdates(ctx, f.updateIDs(t, repaired.ID)); err != nil {
		t.Fatal(err)
	}

	before := f.catalogState(t)
	for _, action := range []Action{Retry, Delete} {
		for _, selected := range [][]int64{{broken.ID, repaired.ID}, {repaired.ID}} {
			err := f.archive.StartOperation(ctx, "stale-selection-key-"+string(action), 1, action, selected)
			assertStale(t, fmt.Sprint(action, " of ", selected), err, repaired.ID)
			f.assertUnchanged(t, string(action)+" of a repaired selection", before)
		}
	}

	const key = "sheet-deletion-key-0001"
	if err := f.archive.DeleteMessage(ctx, key, 1, repaired.ID); err != nil {
		t.Fatalf("delete the repaired message: %v", err)
	}
	op, err := f.archive.Operation(ctx, key, 1)
	want := Operation{ID: key, Action: Delete, Total: 1, Removed: []int64{repaired.ID}}
	if err != nil || !reflect.DeepEqual(op, want) {
		t.Fatalf("operation = %+v, %v; want %+v", op, err, want)
	}
	if n := f.count(t, fmt.Sprint("SELECT COUNT(*) FROM message WHERE id = ", repaired.ID)); n != 0 {
		t.Errorf("the deleted message is still in the catalog")
	}
	if _, _, err := f.archive.ReadMessage(ctx, broken.ID); err != nil {
		t.Errorf("the other message: %v", err)
	}

	accepted := f.catalogState(t)
	if err := f.archive.DeleteMessage(ctx, key, 1, repaired.ID); err != nil {
		t.Errorf("replay after removal: %v", err)
	}
	f.assertUnchanged(t, "a replay", accepted)

	conflicts := []struct {
		name  string
		start func() error
	}{
		{"another account", func() error { return f.archive.DeleteMessage(ctx, key, 2, repaired.ID) }},
		{"another action", func() error { return f.archive.StartOperation(ctx, key, 1, Retry, []int64{repaired.ID}) }},
		{"another target", func() error { return f.archive.DeleteMessage(ctx, key, 1, broken.ID) }},
		{"a problem deletion with more targets", func() error {
			return f.archive.StartOperation(ctx, key, 1, Delete, []int64{repaired.ID, broken.ID})
		}},
	}
	for _, conflict := range conflicts {
		if err := conflict.start(); !errors.Is(err, ErrBusy) {
			t.Errorf("the key with %s = %v, want ErrBusy", conflict.name, err)
		}
		f.assertUnchanged(t, "the key with "+conflict.name, accepted)
	}

	err = f.archive.DeleteMessage(ctx, "fresh-deletion-key-0001", 1, repaired.ID)
	assertStale(t, "a new key for the deleted message", err, repaired.ID)
	f.assertUnchanged(t, "a new key for the deleted message", accepted)
}

// The message sheet deletes a message in every processing state, with its
// history, processing data, queued work, and source counts, and leaves
// cleanup queued.
func TestDeleteMessageInAnyState(t *testing.T) {
	f := newFixture(t)
	f.addSources(t)
	f.withAccounts(t)
	ctx := t.Context()
	waiting := f.storeMail(t, "waiting")
	processed := f.storeMail(t, "processed")
	partly := f.storeMail(t, "partly")
	unreadable := f.storeMail(t, "unreadable")
	control := f.storeMail(t, "control")
	// Three of the four messages to delete came from one mail server, one of
	// them also from the other, and the control message from both.
	for _, subject := range []string{"waiting", "processed", "unreadable"} {
		f.deliver(t, mailWithSubject(subject), nil, sourcePostfix)
	}
	f.deliver(t, mailWithSubject("processed"), nil, sourceExchange)
	f.deliver(t, mailWithSubject("control"), nil, sourcePostfix, sourceExchange)
	f.record(t, processed.ID, ProcessingResult{State: Processed, ListDate: testNow, Summary: &Summary{Subject: text("processed")}})
	f.record(t, partly.ID, readSummary(testNow))
	f.record(t, unreadable.ID, unreadableAt(testNow))
	f.record(t, control.ID, readSummary(testNow))
	for _, message := range []Message{processed, partly, unreadable, control} {
		f.queue(t, message.ID)
	}

	for _, message := range []Message{waiting, processed, partly, unreadable} {
		key := fmt.Sprint("sheet-deletion-key-", message.ID)
		if err := f.archive.DeleteMessage(ctx, key, 1, message.ID); err != nil {
			t.Fatalf("delete message %d: %v", message.ID, err)
		}
		var stage, blob string
		if err := f.db.Reader.QueryRow("SELECT stage, blob FROM problem_item WHERE operation_id = ?", key).Scan(&stage, &blob); err != nil {
			t.Fatal(err)
		}
		if stage != "remove" || blob != message.ContentHash {
			t.Errorf("message %d's item is at %s with blob %s, want remove with its hash", message.ID, stage, blob)
		}
		if _, err := os.Stat(f.archive.blobPath(message.ContentHash)); err != nil {
			t.Errorf("message %d's original before cleanup: %v", message.ID, err)
		}
	}
	got := catalogState{
		messages:     f.count(t, "SELECT COUNT(*) FROM message"),
		observations: f.count(t, "SELECT COUNT(*) FROM source_observation"),
		summaries:    f.count(t, "SELECT COUNT(*) FROM message_summary"),
		problems:     f.count(t, "SELECT COUNT(*) FROM message_problem"),
		rereads:      f.count(t, "SELECT COUNT(*) FROM reread"),
		indexUpdates: f.count(t, "SELECT COUNT(*) FROM index_update"),
		operations:   f.count(t, "SELECT COUNT(*) FROM problem_operation"),
		items:        f.count(t, "SELECT COUNT(*) FROM problem_item"),
	}
	// The control message keeps its three entries, summary, two problems, and place in both queues.
	want := catalogState{messages: 1, observations: 3, summaries: 1, problems: 2, rereads: 1, indexUpdates: 1, operations: 4, items: 4}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("after the deletions the catalog holds %+v, want %+v", got, want)
	}
	// Deleting messages doesn't change when the mail server last delivered.
	f.assertDeliveries(t, sourcePostfix, 1, testNow)
	f.assertDeliveries(t, sourceExchange, 1, testNow)
}

// A refused or rolled-back deletion leaves the message, its history, and the
// audit rows as they were.
func TestDeleteMessageRefusals(t *testing.T) {
	f := newFixture(t)
	f.withAccounts(t)
	ctx := t.Context()
	retried := f.storeMail(t, "retried")
	target := f.storeMail(t, "target")
	f.record(t, retried.ID, unreadableAt(testNow))
	if err := f.archive.StartOperation(ctx, "unfinished-retry-key", 1, Retry, []int64{retried.ID}); err != nil {
		t.Fatal(err)
	}
	before := f.catalogState(t)

	if err := f.archive.DeleteMessage(ctx, "sheet-deletion-key-0001", 1, retried.ID); !errors.Is(err, ErrBusy) {
		t.Errorf("deletion during a retry = %v, want ErrBusy", err)
	}
	f.assertUnchanged(t, "deletion during a retry", before)

	assertStale(t, "deletion of an unknown ID", f.archive.DeleteMessage(ctx, "sheet-deletion-key-0002", 1, 9_223_372_036_854_775_807), 9_223_372_036_854_775_807)
	f.assertUnchanged(t, "deletion of an unknown ID", before)

	if _, err := f.db.Writer.Exec("CREATE TRIGGER hold BEFORE DELETE ON message BEGIN SELECT RAISE(ABORT, 'held'); END"); err != nil {
		t.Fatal(err)
	}
	if err := f.archive.DeleteMessage(ctx, "sheet-deletion-key-0003", 1, target.ID); !errors.Is(err, ErrRolledBack) {
		t.Errorf("a failed write = %v, want ErrRolledBack", err)
	}
	f.assertUnchanged(t, "a failed write", before)

	if _, err := f.db.Writer.Exec("DROP TRIGGER hold"); err != nil {
		t.Fatal(err)
	}
	if err := f.archive.DeleteMessage(ctx, "sheet-deletion-key-0003", 1, target.ID); err != nil {
		t.Errorf("the same key after the failed write: %v", err)
	}
}

// auditRow is one accepted deletion as the operator guide's audit query
// returns it: the internal account ID, the acceptance time in Unix
// milliseconds, and the message ID.
type auditRow struct{ account, acceptedAt, message int64 }

func (f *fixture) audit(t *testing.T) []auditRow {
	t.Helper()
	rows, err := f.db.Reader.Query(`SELECT o.account_id, o.started_at, i.message_id
FROM problem_operation AS o
JOIN problem_item AS i ON i.operation_id = o.id
WHERE o.action = 'delete'
ORDER BY o.started_at, i.message_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	audit := []auditRow{}
	for rows.Next() {
		var row auditRow
		if err := rows.Scan(&row.account, &row.acceptedAt, &row.message); err != nil {
			t.Fatal(err)
		}
		audit = append(audit, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return audit
}

// sourceCounts is the message count of the two test mailboxes, then of the
// first mail server.
func (f *fixture) sourceCounts(t *testing.T) [3]int {
	t.Helper()
	counts, err := f.archive.DeliveryCounts(t.Context(), []int64{sourcePostfix})
	if err != nil {
		t.Fatal(err)
	}
	return [3]int{f.collectedCount(t, sourceAnna), f.collectedCount(t, sourceOffice), counts[sourcePostfix].Messages}
}

// One deletion wins when the message sheet and Processing problems race to
// delete a message collected from two sources, imported, and delivered. Requests with the
// winning key replay it, and every other key finds the message gone. A
// rolled-back attempt before them leaves the message whole, and cleanup keeps
// the audit row as it was accepted.
func TestConcurrentDeletions(t *testing.T) {
	f := newFixture(t)
	f.addSources(t)
	f.withAccounts(t)
	ctx := t.Context()
	body := []byte("Subject: shared\r\n\r\nbody of shared")
	target := f.collectBytes(t, body, CollectedMeta{SourceID: sourceAnna, FolderID: annaInbox}).(Stored).Message
	f.collectBytes(t, body, CollectedMeta{SourceID: sourceAnna, FolderID: annaArchive})
	f.collectBytes(t, body, CollectedMeta{SourceID: sourceOffice, FolderID: officeInbox})
	f.importBytes(t, body, nil)
	f.deliver(t, body, nil, sourcePostfix)
	f.deliver(t, []byte("Subject: another\r\n\r\nbody"), nil, sourcePostfix)
	control := f.collectBytes(t, []byte("Subject: control\r\n\r\nbody of control"), CollectedMeta{SourceID: sourceAnna, FolderID: annaInbox}).(Stored).Message
	for _, id := range []int64{target.ID, control.ID} {
		f.record(t, id, readSummary(testNow))
		f.queue(t, id)
	}
	history, err := f.archive.History(ctx, target.ID)
	if err != nil || len(history.Entries) != 5 {
		t.Fatalf("the target's history = %+v, %v; want 5 entries", history, err)
	}
	if counts := f.sourceCounts(t); counts != [3]int{2, 1, 2} {
		t.Fatalf("the sources count %v, want [2 1 2]", counts)
	}

	before := f.catalogState(t)
	if _, err := f.db.Writer.Exec("CREATE TRIGGER hold BEFORE DELETE ON source_observation BEGIN SELECT RAISE(ABORT, 'held'); END"); err != nil {
		t.Fatal(err)
	}
	if err := f.archive.DeleteMessage(ctx, "rolled-back-key-00001", 1, target.ID); !errors.Is(err, ErrRolledBack) {
		t.Fatalf("a failed write = %v, want ErrRolledBack", err)
	}
	f.assertUnchanged(t, "a failed write", before)
	if again, err := f.archive.History(ctx, target.ID); err != nil || !reflect.DeepEqual(again, history) {
		t.Errorf("after the failed write the history is %+v, %v; want %+v", again, err, history)
	}
	if counts := f.sourceCounts(t); counts != [3]int{2, 1, 2} {
		t.Errorf("after the failed write the sources count %v, want [2 1 2]", counts)
	}
	if _, err := f.db.Writer.Exec("DROP TRIGGER hold"); err != nil {
		t.Fatal(err)
	}

	keys := []string{"sheet-deletion-key-aaaa", "sheet-deletion-key-bbbb", "problem-deletion-key-cc"}
	type attempt struct {
		key string
		err error
	}
	start := make(chan struct{})
	attempts := make(chan attempt)
	for i := range 4 * len(keys) {
		key := keys[i%len(keys)]
		go func() {
			<-start
			var err error
			if key == keys[2] {
				err = f.archive.StartOperation(ctx, key, 1, Delete, []int64{target.ID})
			} else {
				err = f.archive.DeleteMessage(ctx, key, 1, target.ID)
			}
			attempts <- attempt{key, err}
		}()
	}
	close(start)
	var results []attempt
	accepted := map[string]bool{}
	for range 4 * len(keys) {
		a := <-attempts
		results = append(results, a)
		if a.err == nil {
			accepted[a.key] = true
		}
	}
	if len(accepted) != 1 {
		t.Fatalf("accepted keys %v, want exactly one", accepted)
	}
	for _, a := range results {
		if accepted[a.key] {
			if a.err != nil {
				t.Errorf("a replay of %s = %v, want the accepted operation", a.key, a.err)
			}
			continue
		}
		assertStale(t, "a competing "+a.key, a.err, target.ID)
	}

	if n := f.count(t, "SELECT COUNT(*) FROM problem_operation"); n != 1 {
		t.Errorf("%d operations, want 1", n)
	}
	if _, err := f.archive.History(ctx, target.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the deleted message's history: %v, want ErrNotFound", err)
	}
	if counts := f.sourceCounts(t); counts != [3]int{1, 0, 1} {
		t.Errorf("after the deletion the sources count %v, want [1 0 1]", counts)
	}
	// The control message keeps its entry, summary, two problems, and place in
	// both queues. The mail server's other message keeps its entry.
	got := f.catalogState(t)
	got.blobs = nil
	want := catalogState{messages: 2, observations: 2, summaries: 1, problems: 2, rereads: 1, indexUpdates: 1, operations: 1, items: 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("after the deletion the catalog holds %+v, want %+v", got, want)
	}
	if _, _, err := f.archive.ReadMessage(ctx, control.ID); err != nil {
		t.Errorf("the control message: %v", err)
	}

	wantAudit := []auditRow{{account: 1, acceptedAt: testNow.UnixMilli(), message: target.ID}}
	if audit := f.audit(t); !reflect.DeepEqual(audit, wantAudit) {
		t.Errorf("the pending audit rows are %+v, want %+v", audit, wantAudit)
	}
	if err := f.archive.FinishRemovals(ctx, []int64{target.ID}); err != nil {
		t.Fatal(err)
	}
	f.archive.now = func() time.Time { return testNow.Add(time.Hour) }
	if n, err := f.archive.Cleanup(ctx, 10); err != nil || n != 1 {
		t.Fatalf("cleanup = %d, %v; want 1", n, err)
	}
	if audit := f.audit(t); !reflect.DeepEqual(audit, wantAudit) {
		t.Errorf("the completed audit rows are %+v, want %+v", audit, wantAudit)
	}
	var stage, outcome string
	var blob, retryAt sql.NullString
	if err := f.db.Reader.QueryRow("SELECT stage, outcome, blob, retry_at FROM problem_item").Scan(&stage, &outcome, &blob, &retryAt); err != nil {
		t.Fatal(err)
	}
	if stage != "done" || outcome != "deleted" || blob.Valid || retryAt.Valid {
		t.Errorf("the completed item is %s, %s, blob %v, retry %v; want done, deleted, neither", stage, outcome, blob, retryAt)
	}
	if _, err := os.Stat(f.archive.blobPath(target.ContentHash)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the deleted original after cleanup: %v, want it gone", err)
	}
}

// Deleting a message takes its missing original off the status, whether a
// check or a failed read found it.
func TestDeletionClearsFindings(t *testing.T) {
	f := newFixture(t)
	f.withAccounts(t)
	ctx := t.Context()
	checked, read, both, kept := f.storeMail(t, "checked"), f.storeMail(t, "read"), f.storeMail(t, "both"), f.storeMail(t, "kept")
	for _, message := range []Message{checked, both, kept} {
		f.removeOriginal(t, message)
	}
	assertFinished(t, f.check(t), opstatus.IntegrityCounts{MissingOriginal: 3})
	f.removeOriginal(t, read)
	for _, message := range []Message{read, both} {
		if _, err := f.archive.OpenVerified(ctx, message.ID); !errors.Is(err, ErrOriginalMissing) {
			t.Fatalf("OpenVerified(%d) = %v, want a missing original", message.ID, err)
		}
	}
	if got := f.status.ProblemCount(); got != 4 {
		t.Fatalf("problem count = %d, want 4", got)
	}

	f.record(t, checked.ID, unreadableAt(testNow))
	f.record(t, read.ID, unreadableAt(testNow))
	if err := f.archive.StartOperation(ctx, "deletion-key-0001", 1, Delete, []int64{checked.ID, read.ID}); err != nil {
		t.Fatal(err)
	}
	if err := f.archive.DeleteMessage(ctx, "deletion-key-0002", 1, both.ID); err != nil {
		t.Fatal(err)
	}

	snapshot := f.status.Snapshot()
	if len(snapshot.Failures) != 1 || snapshot.MissingOriginalTotal != 1 {
		t.Errorf("failures = %+v, want only message %d", snapshot.Failures, kept.ID)
	}
	assertFinding(t, snapshot.Failures, opstatus.StoredOriginalMissing, kept)
	assertFinished(t, f.check(t), opstatus.IntegrityCounts{MissingOriginal: 1})

	// A retry leaves the message and its finding in place.
	f.record(t, kept.ID, unreadableAt(testNow))
	if err := f.archive.StartOperation(ctx, "retry-key-0001", 1, Retry, []int64{kept.ID}); err != nil {
		t.Fatal(err)
	}
	if got := f.status.ProblemCount(); got != 1 {
		t.Errorf("problem count after a retry = %d, want 1", got)
	}
}
