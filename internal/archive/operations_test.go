package archive

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// catalogState is what a refused or rolled-back operation must leave as it
// was: the mail, its history and processing data, and the audit rows.
type catalogState struct {
	messages, observations, summaries, problems, rechecks int
	operations, items                                     int
	blobs                                                 []string
}

func (f *fixture) catalogState(t *testing.T) catalogState {
	t.Helper()
	return catalogState{
		messages:     f.count(t, "SELECT COUNT(*) FROM message"),
		observations: f.count(t, "SELECT COUNT(*) FROM source_observation"),
		summaries:    f.count(t, "SELECT COUNT(*) FROM message_summary"),
		problems:     f.count(t, "SELECT COUNT(*) FROM message_problem"),
		rechecks:     f.count(t, "SELECT COUNT(*) FROM mime_recheck"),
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
	if _, err := f.db.Writer.Exec("INSERT INTO account VALUES (1,'admin@example.test','unused',0),(2,'other@example.test','unused',0)"); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) storeMail(t *testing.T, subject string) Message {
	t.Helper()
	return f.importBytes(t, []byte("Subject: "+subject+"\r\n\r\nbody of "+subject), nil).(Stored).Message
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
	result := ProcessingResult{State: Processed, ListDate: testNow, Summary: &Summary{Subject: text("repaired")}}
	if err := f.archive.RecordRetry(ctx, repaired.ID, result); err != nil {
		t.Fatal(err)
	}
	if err := f.archive.FinishMIMEIndexUpdates(ctx, []int64{repaired.ID}); err != nil {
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
// history, processing data, and source counts, and leaves cleanup queued.
func TestDeleteMessageInAnyState(t *testing.T) {
	f := newFixture(t)
	f.withAccounts(t)
	ctx := t.Context()
	waiting := f.storeMail(t, "waiting")
	processed := f.storeMail(t, "processed")
	partly := f.storeMail(t, "partly")
	unreadable := f.storeMail(t, "unreadable")
	control := f.storeMail(t, "control")
	f.record(t, processed.ID, ProcessingResult{State: Processed, ListDate: testNow, Summary: &Summary{Subject: text("processed")}})
	f.record(t, partly.ID, readSummary(testNow))
	f.record(t, unreadable.ID, unreadableAt(testNow))
	f.record(t, control.ID, readSummary(testNow))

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
		rechecks:     f.count(t, "SELECT COUNT(*) FROM mime_recheck"),
		operations:   f.count(t, "SELECT COUNT(*) FROM problem_operation"),
		items:        f.count(t, "SELECT COUNT(*) FROM problem_item"),
	}
	// The control message keeps its entry, summary and two problems.
	want := catalogState{messages: 1, observations: 1, summaries: 1, problems: 2, operations: 4, items: 4}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("after the deletions the catalog holds %+v, want %+v", got, want)
	}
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
