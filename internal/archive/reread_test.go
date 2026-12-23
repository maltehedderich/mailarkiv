package archive

import (
	"testing"
)

// A message can change again while the search process writes its earlier
// document. Finishing that earlier update must leave the newer one waiting,
// and with it the retry it completes. Otherwise search keeps the old
// document.
func TestIndexUpdateReplaced(t *testing.T) {
	f := newFixture(t)
	f.withAccounts(t)
	ctx := t.Context()
	message := f.storeMail(t, "changing")
	f.record(t, message.ID, unreadableAt(testNow))
	const key = "replaced-update-key-01"
	if err := f.archive.StartOperation(ctx, key, 1, Retry, []int64{message.ID}); err != nil {
		t.Fatal(err)
	}
	retryDone := func() bool {
		t.Helper()
		op, err := f.archive.Operation(ctx, key, 1)
		if err != nil {
			t.Fatal(err)
		}
		return op.Done == 1
	}
	result := func(subject string) ProcessingResult {
		return ProcessingResult{Trusted: true, State: Processed, ListDate: testNow, Summary: &Summary{Subject: text(subject)}}
	}
	if err := f.archive.RecordRetry(ctx, message.ID, result("first")); err != nil {
		t.Fatal(err)
	}
	first := f.updateIDs(t, message.ID)

	if _, err := f.db.Writer.Exec("INSERT INTO reread (message_id) VALUES (?)", message.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.archive.RecordReread(ctx, message.ID, result("second")); err != nil {
		t.Fatal(err)
	}
	if err := f.archive.FinishIndexUpdates(ctx, first); err != nil {
		t.Fatal(err)
	}
	updates, err := f.archive.IndexUpdates(ctx, 10)
	if err != nil || len(updates) != 1 {
		t.Fatalf("after the first update finished, %+v wait, %v; want the second", updates, err)
	}
	if subject := updates[0].Message.Summary.Subject; subject == nil || *subject != "second" {
		t.Errorf("the waiting update has the subject %v, want second", subject)
	}
	if retryDone() {
		t.Error("the first update completed the retry, want it to wait for the second")
	}

	if err := f.archive.FinishIndexUpdates(ctx, []int64{updates[0].ID}); err != nil {
		t.Fatal(err)
	}
	f.updateIDs(t)
	if !retryDone() {
		t.Error("the retry isn't done after the second update finished")
	}
}
