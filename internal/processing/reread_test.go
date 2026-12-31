package processing

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// importLater adds an import to the history of a message that has a result,
// which makes it trusted, and queues it to be read again.
func (f *processingFixture) importLater(id int64) {
	f.t.Helper()
	if _, err := f.db.Writer.Exec(`INSERT INTO source_observation (message_id, source_type, observed_at, account_email)
		VALUES (?, 'manual_import', 1, 'admin@example.test')`, id); err != nil {
		f.t.Fatal(err)
	}
	f.queueReread(id)
}

func (f *processingFixture) queueReread(ids ...int64) {
	f.t.Helper()
	for _, id := range ids {
		if _, err := f.db.Writer.Exec("INSERT INTO reread (message_id) VALUES (?)", id); err != nil {
			f.t.Fatal(err)
		}
	}
}

// assertWaiting checks which messages wait to be read again, newest first.
func (f *processingFixture) assertWaiting(want ...int64) {
	f.t.Helper()
	got, err := f.archive.Rereads(context.Background(), 1000, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		f.t.Errorf("messages %v wait to be read again, want %v", got, want)
	}
}

func (f *processingFixture) assertIndexUpdates(want ...int64) {
	f.t.Helper()
	updates, err := f.archive.IndexUpdates(context.Background(), 1000)
	if err != nil {
		f.t.Fatal(err)
	}
	var got []int64
	for _, update := range updates {
		got = append(got, update.Message.ID)
	}
	if !slices.Equal(got, want) {
		f.t.Errorf("messages %v wait for a search update, want %v", got, want)
	}
}

// When a message can't be read again, its earlier result is the best there
// is, so it stays. The message keeps waiting, and the next start tries it
// again. Trying before then would fail the same way every few seconds.
func TestRereadKeepsResult(t *testing.T) {
	report := journalFixture(t, "exchange.eml")
	hash := testutil.SHA256Hex(report)
	for _, tt := range []struct {
		name string
		// damage changes the stored original. nil leaves it whole.
		damage func(path string) error
		// worker is the mode of a broken worker. "" reads as usual.
		worker   string
		limit    time.Duration
		category string
	}{
		{name: "missing original", damage: os.Remove, category: "stored_original_missing"},
		{
			name:     "damaged original",
			damage:   func(path string) error { return os.WriteFile(path, []byte("Subject: other\r\n\r\n"), 0o600) },
			category: "stored_original_damaged",
		},
		{name: "worker that dies", worker: "die", limit: MessageLimit, category: "worker"},
		{name: "worker that takes too long", worker: "hang", limit: 200 * time.Millisecond, category: "worker"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newProcessingFixture(t)
			id := f.collectBytes(report)
			f.runOnce(f.processor)
			f.importLater(id)
			path := filepath.Join(f.dataDir, "blobs", hash[:2], hash[2:4], hash)
			if tt.damage != nil {
				if err := tt.damage(path); err != nil {
					t.Fatal(err)
				}
			}
			logger, log := testutil.NewLogger()
			pool := f.pool
			if tt.worker != "" {
				var err error
				if pool, err = NewPool(1, tt.limit, modeWorkerCommand("", tt.worker), slogDiscard()); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(pool.Close)
			}

			failing := New(f.archive, pool, logger)
			for i, want := range []int{1, 0} {
				if taken := f.runOnce(failing); taken != want {
					t.Errorf("run %d took %d messages, want %d", i+1, taken, want)
				}
			}
			f.assertResult(id, "processed", reportSummary("Journalbericht Exchange", true), reportDate)
			f.assertWaiting(id)
			var skipped []any
			for _, entry := range log.Entries(t) {
				if entry["level"] == "WARN" && entry["message_id"] == float64(id) {
					skipped = append(skipped, entry["category"])
				}
			}
			if !slices.Equal(skipped, []any{tt.category}) {
				t.Errorf("logged skips %v, want one %s", skipped, tt.category)
			}

			if err := os.WriteFile(path, report, 0o600); err != nil {
				t.Fatal(err)
			}
			if taken := f.runOnce(New(f.archive, f.pool, slogDiscard())); taken != 1 {
				t.Errorf("after a restart, reading again took %d messages, want 1", taken)
			}
			f.assertResult(id, "processed", journaledSummary(true), journaledDate)
			f.assertWaiting()
		})
	}
}

// The parser answers the same every time, so a message whose header it can't
// read would otherwise wait forever and never leave the count on Status.
func TestRereadRecordsUnreadableAnswer(t *testing.T) {
	f := newProcessingFixture(t)
	id := f.collectBytes(malformedFixture(t, "unreadable-header.eml"))
	subject := "Earlier"
	if _, err := f.archive.RecordProcessed(t.Context(), id, archive.ProcessingResult{
		State: archive.Processed, ListDate: reportDate, Summary: &archive.Summary{Subject: &subject},
	}); err != nil {
		t.Fatal(err)
	}
	f.queueReread(id)

	if taken := f.runOnce(f.processor); taken != 1 {
		t.Errorf("reading again took %d messages, want 1", taken)
	}
	if got := f.processing(id); got != (processingRow{"unreadable", 1}) {
		t.Errorf("the message is %+v, want unreadable under its first processed_seq", got)
	}
	if row := f.row(id); row.Summary != nil {
		t.Errorf("the message keeps the summary %+v, want none", row.Summary)
	}
	f.assertWaiting()
	f.assertIndexUpdates(id)
}

// An upgrade queues every imported message with an attachment, and most of
// them read the same as before. Indexing those again would change nothing.
func TestUnchangedRereadKeepsIndex(t *testing.T) {
	f := newProcessingFixture(t)
	id := f.importBytes(journalFixture(t, "journaled.eml")).Message.ID
	f.runOnce(f.processor)
	f.queueReread(id)

	if taken := f.runOnce(f.processor); taken != 1 {
		t.Errorf("reading again took %d messages, want 1", taken)
	}
	f.assertResult(id, "processed", journaledSummary(false), journaledDate)
	f.assertWaiting()
	f.assertIndexUpdates()
}

// Reading earlier mail again can take hours, and new mail must not wait for
// it.
func TestCapturesBeforeRereads(t *testing.T) {
	f := newProcessingFixture(t)
	first, second := f.importFixture("plain-text.eml"), f.importFixture("html-only.eml")
	f.runOnce(f.processor)
	f.queueReread(first, second)

	captured := f.importFixture("attachment.eml")
	if taken := f.runOnce(f.processor); taken != 1 || f.processing(captured).state != "processed" {
		t.Errorf("processing took %d messages and the new one is %s, want only the new one, processed",
			taken, f.processing(captured).state)
	}
	f.assertWaiting(second, first)

	if taken := f.runOnce(f.processor); taken != 2 {
		t.Errorf("reading again took %d messages, want 2", taken)
	}
	f.assertWaiting()
}
