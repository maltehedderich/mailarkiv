package accesslog

import (
	"context"
	"math"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

var start = time.Date(2026, 11, 6, 15, 50, 52, 123_000_000, time.UTC)

type fixture struct {
	*Log
	clock *testutil.FakeClock
}

// newFixture is a log that records, over a catalog with one account, whose ID
// is 1. Turning it on left the first record.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	clock := testutil.NewFakeClock(start)
	if _, err := db.Writer.Exec("INSERT INTO account (email, created_at) VALUES ('admin@example.test', 0)"); err != nil {
		t.Fatal(err)
	}
	f := &fixture{Log: New(db, clock.Now), clock: clock}
	f.setRecording(t, true)
	return f
}

func (f *fixture) setRecording(t *testing.T, on bool) {
	t.Helper()
	if err := f.SetRecording(t.Context(), on); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) begin(t *testing.T, request Request) *Record {
	t.Helper()
	record, err := f.Begin(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func (f *fixture) finish(t *testing.T, record *Record, outcome Outcome) {
	t.Helper()
	if err := record.Finish(t.Context(), outcome); err != nil {
		t.Fatal(err)
	}
}

// entries is the first page without the record of turning it on.
func (f *fixture) entries(t *testing.T) []Entry {
	t.Helper()
	page, err := f.List(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	return page.Entries[:len(page.Entries)-1]
}

// opening is a request to open a message in the session that n names.
func opening(session byte, message int64) Request {
	return Request{Session: [32]byte{session}, AccountID: 1, Action: MessageOpen, MessageID: message}
}

func TestRecordOfARequest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	record := f.begin(t, opening(1, 17))

	entries := f.entries(t)
	if len(entries) != 1 {
		t.Fatalf("%d entries before the request ended, want 1", len(entries))
	}
	entry := entries[0]
	if entry.ID != record.ID() || !entry.At.Equal(start) || entry.Action != "message_open" || entry.Outcome != Unknown {
		t.Errorf("entry = %+v, want message_open at %v with the outcome unknown", entry, start)
	}
	if entry.Actor != Person || entry.AccountID == nil || *entry.AccountID != 1 {
		t.Errorf("%s %v acted, want person 1", entry.Actor, entry.AccountID)
	}
	if entry.Messages != 1 || entry.MessageID == nil || *entry.MessageID != 17 {
		t.Errorf("%d messages, %v, want only 17", entry.Messages, entry.MessageID)
	}
	if entry.AboutAccountID != nil || entry.IMAPSourceID != nil || entry.SMTPSourceID != nil {
		t.Errorf("entry = %+v, want it to be about no account or source", entry)
	}

	f.finish(t, record, Refused)
	if got := f.entries(t)[0].Outcome; got != Refused {
		t.Errorf("outcome = %s, want refused", got)
	}
}

// Some requests learn what they are about only after they began.
func TestRecordLearnsWhatItIsAbout(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	source := func(t *testing.T, action Action, set func(*Record) error) Entry {
		t.Helper()
		if err := set(f.begin(t, Request{AccountID: 1, Action: action})); err != nil {
			t.Fatal(err)
		}
		return f.entries(t)[0]
	}
	if got := source(t, IMAPSourceAdd, func(r *Record) error { return r.SetIMAPSource(t.Context(), 4) }); got.IMAPSourceID == nil || *got.IMAPSourceID != 4 || got.SMTPSourceID != nil {
		t.Errorf("entry = %+v, want IMAP source 4", got)
	}
	if got := source(t, SMTPSourceAdd, func(r *Record) error { return r.SetSMTPSource(t.Context(), 4) }); got.SMTPSourceID == nil || *got.SMTPSourceID != 4 || got.IMAPSourceID != nil {
		t.Errorf("entry = %+v, want SMTP source 4", got)
	}
	if got := source(t, MessageDelete, func(r *Record) error { return r.AddMessages(t.Context(), ids(3, 10_000)) }); got.Messages != 10_000 || got.MessageID != nil {
		t.Errorf("entry = %+v, want 10,000 messages and none singled out", got)
	}

	f.begin(t, Request{AccountID: 1, Action: IMAPSourceEdit, IMAPSourceID: 5})
	if got := f.entries(t)[0]; got.IMAPSourceID == nil || *got.IMAPSourceID != 5 {
		t.Errorf("entry = %+v, want IMAP source 5", got)
	}
	f.begin(t, Request{AccountID: 1, Action: SMTPSourceEdit, SMTPSourceID: 6})
	if got := f.entries(t)[0]; got.SMTPSourceID == nil || *got.SMTPSourceID != 6 {
		t.Errorf("entry = %+v, want SMTP source 6", got)
	}
}

func TestRequestsShareARecord(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name          string
		first, second Request
		wait          time.Duration
		want          int
	}{
		{"the same message in one session", opening(1, 17), opening(1, 17), 59 * time.Second, 1},
		{"a minute later", opening(1, 17), opening(1, 17), time.Minute, 2},
		{"another message", opening(1, 17), opening(1, 18), 0, 2},
		{"another session", opening(1, 17), opening(2, 17), 0, 2},
		{"pages of the log", Request{AccountID: 1, Action: LogOpen}, Request{AccountID: 1, Action: LogOpen}, 0, 1},
		{
			"two downloads",
			Request{AccountID: 1, Action: OriginalDownload, MessageID: 17},
			Request{AccountID: 1, Action: OriginalDownload, MessageID: 17}, 0, 2,
		},
		{
			"two attachments",
			Request{AccountID: 1, Action: AttachmentDownload, MessageID: 17},
			Request{AccountID: 1, Action: AttachmentDownload, MessageID: 17}, 0, 2,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.begin(t, tt.first)
			f.clock.Advance(tt.wait)
			f.begin(t, tt.second)
			if got := len(f.entries(t)); got != tt.want {
				t.Errorf("%d records, want %d", got, tt.want)
			}
		})
	}
}

// The interface asks for a message's parts at the same time, so later requests
// have to wait for the first one's save instead of adding their own.
func TestRequestsAtTheSameTimeShareARecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			record, err := f.Begin(context.Background(), opening(1, 17))
			if err != nil {
				t.Error(err)
				return
			}
			if err := record.Finish(context.Background(), Done); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if entries := f.entries(t); len(entries) != 1 || entries[0].Outcome != Done {
		t.Errorf("entries = %+v, want one that is done", entries)
	}
}

func TestSharedRecordStaysDone(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name     string
		outcomes []Outcome
		want     Outcome
	}{
		{"a failure after a success", []Outcome{Done, Failed}, Done},
		{"a success after a failure", []Outcome{Failed, Done, Cut}, Done},
		{"no success", []Outcome{Failed, Refused}, Refused},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			for _, outcome := range tt.outcomes {
				f.finish(t, f.begin(t, opening(1, 17)), outcome)
			}
			if got := f.entries(t)[0].Outcome; got != tt.want {
				t.Errorf("outcome = %s, want %s", got, tt.want)
			}
		})
	}
}

// A request that has no record must learn it, and so must the next one, which
// tries to save it again instead of sharing the record that isn't there.
func TestFailedSave(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.db.Writer.Exec(
		"CREATE TRIGGER no_space BEFORE INSERT ON access_record_message BEGIN SELECT RAISE(ABORT, 'no space'); END"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if record, err := f.Begin(t.Context(), opening(1, 17)); err == nil || record != nil {
			t.Fatalf("Begin = %v, %v, want no record and an error", record, err)
		}
	}
	// The record without its message would have been half the truth.
	if entries := f.entries(t); len(entries) != 0 {
		t.Errorf("entries = %+v, want none", entries)
	}

	if _, err := f.db.Writer.Exec("DROP TRIGGER no_space"); err != nil {
		t.Fatal(err)
	}
	f.begin(t, opening(1, 17))
	if got := len(f.entries(t)); got != 1 {
		t.Errorf("%d records once the catalog takes writes again, want 1", got)
	}
}

// Another writer may hold the catalog, such as a large import. A request waits
// for its record only so long.
func TestSaveGivesUp(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tx, err := f.db.Writer.Begin()
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	_, err = f.Begin(t.Context(), opening(1, 17))
	if waited := time.Since(began); err == nil || waited < saveLimit || waited > 2*saveLimit {
		t.Errorf("Begin = %v after %s, want an error after %s", err, waited, saveLimit)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	f.begin(t, opening(1, 17))
}

// Someone who leaves at once has still asked for the message, and others may
// wait for the same record.
func TestSaveOutlastsTheCaller(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	record, err := f.Begin(ctx, opening(1, 17))
	if err != nil {
		t.Fatal(err)
	}
	if err := record.Finish(ctx, Cut); err != nil {
		t.Fatal(err)
	}
	if entries := f.entries(t); len(entries) != 1 || entries[0].Outcome != Cut {
		t.Errorf("entries = %+v, want one that was cut", entries)
	}
}

func TestSetRecording(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setRecording(t, true)
	f.setRecording(t, false)
	f.setRecording(t, false)
	if _, err := f.Begin(t.Context(), opening(1, 17)); err == nil {
		t.Error("Begin succeeded while recording is off")
	}
	f.setRecording(t, true)

	page, err := f.List(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"recording_on", "recording_off", "recording_on"}
	if len(page.Entries) != len(want) {
		t.Fatalf("entries = %+v, want %v", page.Entries, want)
	}
	for i, entry := range page.Entries {
		if entry.Action != want[i] || entry.Outcome != Done || entry.Actor != Server || entry.AccountID != nil || entry.Messages != 0 || entry.MessageID != nil {
			t.Errorf("entry %d = %+v, want %s by the server", i, entry, want[i])
		}
	}
}

func TestList(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for message := range int64(PageSize) {
		f.begin(t, opening(1, message+1))
	}
	// With the record of turning it on, one more than a page.
	for _, tt := range []struct {
		page, entries int
	}{{1, PageSize}, {2, 1}, {3, 0}, {math.MaxInt, 0}} {
		page, err := f.List(t.Context(), tt.page)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Entries) != tt.entries || page.Total != PageSize+1 {
			t.Errorf("page %d has %d of %d entries, want %d of %d", tt.page, len(page.Entries), page.Total, tt.entries, PageSize+1)
		}
		if tt.page == 1 && *page.Entries[0].MessageID != PageSize {
			t.Errorf("the first entry is about message %d, want the newest, %d", *page.Entries[0].MessageID, PageSize)
		}
	}
	if _, err := f.List(t.Context(), 0); err == nil {
		t.Error("page 0 was accepted")
	}
}
