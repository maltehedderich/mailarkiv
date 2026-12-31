package processing

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

type processingFixture struct {
	t         *testing.T
	dataDir   string
	db        *sqlitedb.DB
	archive   *archive.Archive
	status    *opstatus.Status
	pool      *Pool
	processor *Processor
	log       *testutil.LockedBuffer
}

func newProcessingFixture(t *testing.T) *processingFixture {
	t.Helper()
	return newProcessingFixtureWith(t, 2, MessageLimit, testutil.ParseWorkerCommand)
}

func newProcessingFixtureWith(t *testing.T, workers int, limit time.Duration, command func() *exec.Cmd) *processingFixture {
	t.Helper()
	logger, log := testutil.NewLogger()
	pool, err := NewPool(workers, limit, command, logger)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	t.Cleanup(pool.Close)
	return newProcessingFixtureOn(t, pool, logger, log)
}

// newProcessingFixtureOn opens a new data directory whose processing reads
// through pool.
func newProcessingFixtureOn(t *testing.T, pool *Pool, logger *slog.Logger, log *testutil.LockedBuffer) *processingFixture {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, a, status := openArchive(t, dataDir, logger)
	return &processingFixture{
		t: t, dataDir: dataDir, db: db, archive: a, status: status, pool: pool,
		processor: New(a, pool, logger), log: log,
	}
}

// openArchive opens the catalog and the archive in dataDir, as each process
// that captures does for itself.
func openArchive(t *testing.T, dataDir string, logger *slog.Logger) (*sqlitedb.DB, *archive.Archive, *opstatus.Status) {
	t.Helper()
	db := testutil.OpenCatalog(t, filepath.Join(dataDir, "catalog.db"))
	t.Cleanup(func() { db.Close() })
	status := opstatus.New(logger, time.Now)
	a, err := archive.Open(dataDir, db, status, logger, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	return db, a, status
}

func (f *processingFixture) importBytes(original []byte) archive.Stored {
	f.t.Helper()
	result, err := f.archive.Import(context.Background(), bytes.NewReader(original),
		archive.ImportMeta{AccountEmail: "admin@example.test"})
	if err != nil {
		f.t.Fatal(err)
	}
	stored, ok := result.(archive.Stored)
	if !ok {
		f.t.Fatalf("import gave %#v, want Stored", result)
	}
	return stored
}

func (f *processingFixture) importFixture(name string) int64 {
	f.t.Helper()
	return f.importBytes(plainFixture(f.t, name)).Message.ID
}

type processingRow struct {
	state string
	seq   int64
}

func (f *processingFixture) processing(id int64) processingRow {
	f.t.Helper()
	var row processingRow
	var seq *int64
	err := f.db.Reader.QueryRow("SELECT processing_state, processed_seq FROM message WHERE id = ?", id).Scan(&row.state, &seq)
	if err != nil {
		f.t.Fatal(err)
	}
	if seq != nil {
		row.seq = *seq
	}
	return row
}

func (f *processingFixture) row(id int64) archive.Message {
	f.t.Helper()
	rows, err := f.archive.Rows(context.Background(), []int64{id})
	if err != nil || len(rows) != 1 {
		f.t.Fatalf("Rows(%d) = %v, %v", id, rows, err)
	}
	return rows[0]
}

func (f *processingFixture) runOnce(processor *Processor) int {
	f.t.Helper()
	taken, err := processor.runOnce(context.Background())
	if err != nil {
		f.t.Fatalf("runOnce: %v", err)
	}
	return taken
}

// run starts processing in the background until the test ends.
func (f *processingFixture) run() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.processor.Run(ctx)
	}()
	f.t.Cleanup(func() {
		cancel()
		<-done
	})
}

// waitForState polls until a message reaches state, for at most 30 s.
func (f *processingFixture) waitForState(id int64, state string) {
	f.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for f.processing(id).state != state {
		if time.Now().After(deadline) {
			f.t.Fatalf("message %d is %s after 30 s, want %s", id, f.processing(id).state, state)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestProcessingOrderAndStates(t *testing.T) {
	f := newProcessingFixture(t)
	names := []string{"plain-text.eml", "html-only.eml", "attachment.eml", "encoded-subject.eml", "no-date.eml"}
	var ids []int64
	for _, name := range names {
		ids = append(ids, f.importFixture(name))
	}

	if taken := f.runOnce(f.processor); taken != 5 {
		t.Fatalf("processing took %d messages, want 5", taken)
	}
	// Newest capture first, and no gaps.
	for i, id := range ids {
		want := processingRow{state: "processed", seq: int64(len(ids) - i)}
		if got := f.processing(id); got != want {
			t.Errorf("%s: %+v, want %+v", names[i], got, want)
		}
	}

	row := f.row(ids[2])
	if s := row.Summary; s == nil || *s.SenderName != "Dora Klein" || *s.SenderAddress != "dora@example.test" ||
		*s.Subject != "Vertrag" || !s.HasAttachments || s.DateReason != nil {
		t.Errorf("attachment.eml's summary %+v", row.Summary)
	}
	if want := time.Date(2026, 11, 7, 14, 0, 0, 0, time.UTC); !row.ListDate.Equal(want) || row.ListDateIsArchiveTime {
		t.Errorf("attachment.eml's list date %s, archive time %t; want %s from its header", row.ListDate, row.ListDateIsArchiveTime, want)
	}
	row = f.row(ids[4])
	if row.Summary == nil || row.Summary.DateReason == nil || *row.Summary.DateReason != "missing" || !row.ListDateIsArchiveTime {
		t.Errorf("no-date.eml reads as %+v, want its archive time with the reason missing", row)
	}

	select {
	case <-f.processor.Processed():
	default:
		t.Error("results didn't signal search")
	}

	// A new processor on the same catalog finds nothing to do.
	again := New(f.archive, f.pool, slogDiscard())
	if taken := f.runOnce(again); taken != 0 {
		t.Errorf("a second processor took %d messages, want 0", taken)
	}
}

func TestProcessingWakesOnCapture(t *testing.T) {
	f := newProcessingFixture(t)
	f.run()

	first := f.importFixture("plain-text.eml")
	f.waitForState(first, "processed")

	// An unknown character set is a problem, not a failure.
	withProblem := f.importBytes([]byte("From: anna@example.test\r\nContent-Type: text/plain; charset=x-unknown\r\n\r\nK\xf6ln\r\n")).Message.ID
	f.waitForState(withProblem, "processed_with_problems")
	var position, declared, kind string
	err := f.db.Reader.QueryRow("SELECT position, declared_type, kind FROM message_problem WHERE message_id = ?", withProblem).
		Scan(&position, &declared, &kind)
	if err != nil || position != "1" || declared != "text/plain" || kind != "unknown_charset" {
		t.Errorf("problem %q %q %q, %v; want unknown_charset in part 1, text/plain", position, declared, kind, err)
	}
	if got := f.processing(withProblem).seq; got != 2 {
		t.Errorf("the second message has processed_seq %d, want 2", got)
	}
}

// The import command captures through its own catalog connections and
// archive, so no capture signal reaches the server's processing. Idle
// processing still finds the message within the 5 s poll.
func TestProcessingFindsAnotherProcessCapture(t *testing.T) {
	// Workers are processes, so the pool stays outside the bubble: a bubbled
	// goroutine waiting on a worker would stop the fake clock for good.
	pool := newTestPool(t, 1, slogDiscard())
	synctest.Test(t, func(t *testing.T) {
		logger, log := testutil.NewLogger()
		f := newProcessingFixtureOn(t, pool, logger, log)
		f.run()
		synctest.Wait() // Processing found nothing and is idle.

		_, importer, _ := openArchive(t, f.dataDir, slogDiscard())
		result, err := importer.Import(context.Background(), bytes.NewReader(plainFixture(t, "plain-text.eml")),
			archive.ImportMeta{AccountEmail: "admin@example.test"})
		stored, ok := result.(archive.Stored)
		if err != nil || !ok || stored.Outcome != archive.Archived {
			t.Fatalf("import in another process gave %#v, %v; want Stored as Archived", result, err)
		}

		start := time.Now()
		for f.processing(stored.Message.ID).state != "processed" {
			if time.Since(start) > 6*time.Second {
				t.Fatalf("the message is %s 6 s after another process stored it, want processed",
					f.processing(stored.Message.ID).state)
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
}

func TestProcessingSkipsMissingOriginal(t *testing.T) {
	f := newProcessingFixture(t)
	original := plainFixture(t, "plain-text.eml")
	stored := f.importBytes(original)
	id, hash := stored.Message.ID, stored.Message.ContentHash
	if err := os.Remove(filepath.Join(f.dataDir, "blobs", hash[0:2], hash[2:4], hash)); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		f.runOnce(f.processor)
	}
	if got := f.processing(id); got.state != "not_processed" {
		t.Errorf("a message without its original is %s, want not_processed", got.state)
	}
	var events int
	for _, event := range f.status.Snapshot().Failures {
		if event.Category == opstatus.StoredOriginalMissing && *event.MessageID == id {
			events++
		}
	}
	if events != 1 {
		t.Errorf("%d stored_original_missing events, want 1 across two runs", events)
	}
	var skipped int
	for _, entry := range f.log.Entries(t) {
		if entry["msg"] == "processing skipped" {
			skipped++
			if entry["message_id"] != float64(id) || entry["category"] != "stored_original_missing" || entry["level"] != "WARN" {
				t.Errorf("log entry %v, want message_id %d and category stored_original_missing at WARN", entry, id)
			}
		}
	}
	if skipped != 1 {
		t.Errorf("logged processing skipped %d times, want once", skipped)
	}

	// Importing the file again restores the original, and processing reads it.
	if restored := f.importBytes(original); restored.Outcome != archive.Restored {
		t.Fatalf("import gave %v, want Restored", restored.Outcome)
	}
	f.run()
	f.waitForState(id, "processed")
}

func TestReadForIndex(t *testing.T) {
	f := newProcessingFixture(t)
	id := f.importFixture("recipients.eml")
	content, err := f.processor.Read(context.Background(), id, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if content.Subject == nil || *content.Subject != "Empfaenger" {
		t.Errorf("subject %v", content.Subject)
	}
	wantRecipients := []Address{
		{Name: "Team", Address: "team@example.test"},
		{Address: "bob@example.test"},
		{Name: "Carla Braun", Address: "carla@example.test"},
		{Address: "geheim@example.test"},
	}
	if len(content.Recipients) != len(wantRecipients) {
		t.Fatalf("recipients %+v, want %+v", content.Recipients, wantRecipients)
	}
	for i, want := range wantRecipients {
		if content.Recipients[i] != want {
			t.Errorf("recipient %d is %+v, want %+v", i, content.Recipients[i], want)
		}
	}
	if len(content.Text) != 1 || content.Text[0] != "Body.\n" {
		t.Errorf("text %q, want the plain body", content.Text)
	}

	attachment := f.importFixture("attachment.eml")
	content, err = f.processor.Read(context.Background(), attachment, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(content.AttachmentNames) != 1 || content.AttachmentNames[0] != "Vertrag_2026.pdf" || content.Text != nil {
		t.Errorf("attachment names %q and text %q, want Vertrag_2026.pdf and no text", content.AttachmentNames, content.Text)
	}

	t.Run("a journal report", func(t *testing.T) {
		header := []Address{{Name: "Nora Weiss", Address: "nora@example.test"}, {Name: "Paul Winter", Address: "paul@example.test"}}
		for _, tt := range []struct {
			name string
			// replace changes the envelope, old then new.
			replace          []string
			from, recipients []Address
		}{
			{
				name: "with every kind of line",
				from: []Address{{Address: "buero@example.test"}, {Address: "leitung@example.test"}},
				recipients: []Address{
					{Address: "nora@example.test"},
					{Address: "tom@example.test"}, {Address: "vertrieb@example.test"},
					{Address: "paul@example.test"}, {Address: "empfang@example.test"},
					{Address: "revision@example.test"},
					{Address: "lager@example.test"},
				},
			},
			{
				name: "without a sender, with values that aren't email addresses",
				replace: []string{
					"Sender: buero@example.test\nOn-Behalf-Of: leitung@example.test\n", "Sender: <>\n",
					"Bcc: revision@example.test", "Bcc: [EX:/o=Example, Inc/cn=Recipients/cn=revision]",
					"Recipient: lager@example.test", "Recipient: Lager Nord <lager@example.test>",
				},
				recipients: []Address{
					{Address: "nora@example.test"},
					{Address: "tom@example.test"}, {Address: "vertrieb@example.test"},
					{Address: "paul@example.test"}, {Address: "empfang@example.test"},
					{Name: "[EX:/o=Example, Inc/cn=Recipients/cn=revision]"},
					{Name: "Lager Nord <lager@example.test>"},
				},
			},
		} {
			t.Run(tt.name, func(t *testing.T) {
				report := strings.NewReplacer(tt.replace...).Replace(string(journalFixture(t, "exchange.eml")))
				content, err := f.processor.Read(t.Context(), f.importBytes([]byte(report)).Message.ID, false, true)
				if err != nil {
					t.Fatal(err)
				}
				if want := append([]Address{{Name: "Greta Sommer", Address: "greta@example.test"}}, tt.from...); !slices.Equal(content.From, want) {
					t.Errorf("From %+v, want %+v", content.From, want)
				}
				if want := slices.Concat(header, tt.recipients); !slices.Equal(content.Recipients, want) {
					t.Errorf("recipients %+v, want %+v", content.Recipients, want)
				}
			})
		}
	})
}

func TestMIMEUpgrade(t *testing.T) {
	f := newProcessingFixture(t)
	raw := []byte("Subject: Old\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\n\r\n\r\n--b\r\nContent-Type: text/html; boundary=x; charset=utf-8\r\n\r\nHello\r\n--b--\r\n")
	stored := f.importBytes(raw)
	id, hash := stored.Message.ID, stored.Message.ContentHash
	f.importBytes([]byte("From: a <\r\nSubject: Other\r\n\r\nBody"))
	f.importBytes([]byte("Subject: Mixed\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\n\r\n\r\n--b\r\n\r\ncontent\r\n--b--\r\n"))
	f.importBytes([]byte("From: Anna <anna@example.test >\r\nSubject: Saved\r\nContent-Type: text/plain; charset=unknown-charset\r\n\r\nBody"))
	f.runOnce(f.processor)
	before := f.processing(id)
	sender := f.processing(4)
	// Recreate the saved results from before the MIME upgrade.
	if _, err := f.db.Writer.Exec(`
 DROP TABLE problem_item; DROP TABLE problem_operation; DROP TABLE processing_counter; DROP TABLE reread; DROP TABLE index_update; DROP TABLE imap_journal_source;
 DROP TABLE smtp_source_network; DROP TABLE smtp_journal_source; DROP TABLE smtp_source_delivery; DROP TABLE smtp_source;
 DROP TABLE access_record_message; DROP TABLE access_record; DROP TABLE access_log_state;
 DROP TABLE account_link; ALTER TABLE account DROP COLUMN disabled;
 DROP TABLE oauth_client; ALTER TABLE imap_source DROP COLUMN oauth_subject; ALTER TABLE imap_source DROP COLUMN sign_in;
 DROP TABLE imap_download; ALTER TABLE imap_source DROP COLUMN resume_at;
 ALTER TABLE message_summary DROP COLUMN unwrapped;
 PRAGMA user_version=4;
 UPDATE message SET processing_state='processed_with_problems' WHERE id=1;
 UPDATE message_summary SET has_attachments=1 WHERE message_id=1;
 UPDATE message_summary SET sender_name='Anna <anna@example.test >', sender_address=NULL, subject='Preserved' WHERE message_id=4;
 INSERT INTO message_problem VALUES
 (4,'',NULL,'malformed_header'),
 (1,'1',NULL,'malformed_header'),(1,'','multipart/mixed','malformed_structure'),
 (3,'1',NULL,'malformed_header');`); err != nil {
		t.Fatal(err)
	}
	db, a, _ := openArchive(t, f.dataDir, slogDiscard())
	p := New(a, f.pool, slogDiscard())
	path := filepath.Join(f.dataDir, "blobs", hash[:2], hash[2:4], hash)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if n := f.runOnce(p); n != 4 {
		t.Fatalf("queued %d messages, want 4", n)
	}
	if f.runOnce(p) != 0 || f.processing(id).state != "processed_with_problems" {
		t.Fatal("missing original lost its warning or retried immediately")
	}
	_, problems, err := a.ReadMessage(t.Context(), 3)
	if err != nil || len(problems) != 1 || problems[0].Position != "2" {
		t.Fatalf("mixed problems %v, %v", problems, err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if f.runOnce(New(a, f.pool, slogDiscard())) != 1 || f.processing(id) != (processingRow{"processed", before.seq}) {
		t.Fatal("restart did not correct the message in place")
	}
	updates, err := a.IndexUpdates(t.Context(), 10)
	if err != nil || len(updates) != 2 || updates[0].Message.ID != id || updates[0].Message.Summary.HasAttachments {
		t.Fatalf("index updates %v, %v", updates, err)
	}
	s := updates[1].Message.Summary
	if updates[1].Message.ID != 4 || s.SenderName == nil || *s.SenderName != "Anna" ||
		s.SenderAddress == nil || *s.SenderAddress != "anna@example.test" || s.Subject == nil || *s.Subject != "Saved" {
		t.Fatalf("recovered summary %+v", s)
	}
	_, problems, err = a.ReadMessage(t.Context(), 4)
	if err != nil || len(problems) != 1 || problems[0].Kind != "unknown_charset" || f.processing(4) != (processingRow{"processed_with_problems", sender.seq}) {
		t.Fatalf("sender problems %v, %v", problems, err)
	}
	var observations int
	if err := db.Reader.QueryRow("SELECT COUNT(*) FROM source_observation").Scan(&observations); err != nil || observations != 4 {
		t.Fatalf("history count %d, %v", observations, err)
	}
}

func TestAdminRetry(t *testing.T) {
	f := newProcessingFixture(t)
	ctx := t.Context()
	if _, err := f.db.Writer.Exec("INSERT INTO account (id, email, password_hash, created_at) VALUES (1,'admin@example.test','unused',0)"); err != nil {
		t.Fatal(err)
	}
	first := f.importBytes(plainFixture(t, "plain-text.eml")).Message
	missing := f.importBytes([]byte("Subject: missing\r\n\r\nbody")).Message
	hash := missing.ContentHash
	if err := os.Remove(filepath.Join(f.dataDir, "blobs", hash[:2], hash[2:4], hash)); err != nil {
		t.Fatal(err)
	}
	ids := []int64{first.ID, missing.ID}
	for _, id := range ids {
		if _, err := f.archive.RecordProcessed(ctx, id, archive.ProcessingResult{Trusted: true, State: archive.Unreadable, ListDate: time.Unix(1, 0), Problems: []archive.Problem{{Kind: "malformed_structure"}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.archive.StartOperation(ctx, "retry", 1, archive.Retry, ids); err != nil {
		t.Fatal(err)
	}
	if err := f.archive.StartOperation(ctx, "overlap", 1, archive.Delete, ids); !errors.Is(err, archive.ErrBusy) {
		t.Fatalf("overlap: %v", err)
	}
	f.runOnce(f.processor)
	updates, err := f.archive.IndexUpdates(ctx, 2)
	if err != nil || len(updates) != 1 {
		t.Fatalf("updates %+v %v", updates, err)
	}
	if m := updates[0].Message; m.ID != first.ID || m.Seq != 1 || m.Summary == nil || m.State != archive.Processed || m.ListDate.Equal(time.Unix(1, 0)) {
		t.Fatalf("updated message %+v", m)
	}
	if err := f.archive.FinishIndexUpdates(ctx, []int64{updates[0].ID}); err != nil {
		t.Fatal(err)
	}
	op, err := f.archive.Operation(ctx, "retry", 1)
	if err != nil || op.Done != 2 || op.Original != 1 || len(op.Removed) != 1 || op.Removed[0] != first.ID || f.processing(missing.ID).state != "unreadable" {
		t.Fatalf("retry %+v %v", op, err)
	}
}

func TestRetryWorkerFailureKeepsResult(t *testing.T) {
	f := newProcessingFixtureWith(t, 1, MessageLimit, modeWorkerCommand("", "die"))
	ctx := t.Context()
	if _, err := f.db.Writer.Exec("INSERT INTO account (id, email, password_hash, created_at) VALUES (1,'admin@example.test','unused',0)"); err != nil {
		t.Fatal(err)
	}
	id := f.importFixture("plain-text.eml")
	subject := "Saved subject"
	result := archive.ProcessingResult{Trusted: true, State: archive.ProcessedWithProblems, ListDate: time.Unix(1, 0), Summary: &archive.Summary{Subject: &subject}, Problems: []archive.Problem{{Kind: "invalid_encoding"}}}
	if _, err := f.archive.RecordProcessed(ctx, id, result); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"first", "second"} {
		if err := f.archive.StartOperation(ctx, key, 1, archive.Retry, []int64{id}); err != nil {
			t.Fatal(err)
		}
		f.runOnce(f.processor)
		op, err := f.archive.Operation(ctx, key, 1)
		if err != nil || op.Done != 1 || op.Worker != 1 {
			t.Fatalf("outcome %+v %v", op, err)
		}
		row, problems, err := f.archive.ReadMessage(ctx, id)
		if err != nil || row.Summary == nil || row.Summary.Subject == nil || *row.Summary.Subject != subject || len(problems) != 1 || problems[0].Kind != "invalid_encoding" || !row.ListDate.Equal(result.ListDate) {
			t.Fatalf("result changed: %+v %+v %v", row, problems, err)
		}
	}
}

// A message deleted while a worker reads it doesn't come back through the
// late result, and one deleted while it waits later in the same batch isn't
// reported missing. Processing logs no error and records no failure.
func TestDeletionDuringProcessing(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "reading")
	f := newProcessingFixtureWith(t, 1, MessageLimit, modeWorkerCommand(marker, "pause"))
	ctx := t.Context()
	if _, err := f.db.Writer.Exec("INSERT INTO account (id, email, password_hash, created_at) VALUES (1,'admin@example.test','unused',0)"); err != nil {
		t.Fatal(err)
	}
	waiting := f.importBytes([]byte("Subject: waiting\r\n\r\nbody")).Message
	// Processing takes the newest capture first.
	reading := f.importBytes([]byte("Subject: reading\r\n\r\nbody")).Message
	result := make(chan error, 1)
	go func() {
		_, err := f.processor.runOnce(ctx)
		result <- err
	}()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no worker took the message within 30 s")
		}
		time.Sleep(10 * time.Millisecond)
	}

	ids := []int64{reading.ID, waiting.ID}
	for _, id := range ids {
		if err := f.archive.DeleteMessage(ctx, fmt.Sprintf("sheet-deletion-key-%04d", id), 1, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.archive.FinishRemovals(ctx, ids); err != nil {
		t.Fatal(err)
	}
	if n, err := f.archive.Cleanup(ctx, 10); err != nil || n != 2 {
		t.Fatalf("cleanup = %d, %v; want 2", n, err)
	}
	if err := os.WriteFile(marker+".go", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Errorf("processing after the deletions: %v", err)
	}

	var messages int
	if err := f.db.Reader.QueryRow("SELECT COUNT(*) FROM message").Scan(&messages); err != nil || messages != 0 {
		t.Errorf("%d messages after the deletions, %v; want none", messages, err)
	}
	if highest, err := f.archive.HighestProcessedSeq(ctx); err != nil || highest != 0 {
		t.Errorf("the highest processed sequence is %d, %v; want 0", highest, err)
	}
	if failures := f.status.Snapshot().Failures; len(failures) != 0 {
		t.Errorf("failure events %+v, want none", failures)
	}
	for _, entry := range f.log.Entries(t) {
		if entry["level"] == "ERROR" || entry["level"] == "WARN" {
			t.Errorf("the log holds %v, want no error or warning", entry)
		}
	}
}
