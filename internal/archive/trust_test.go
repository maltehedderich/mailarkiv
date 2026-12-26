package archive

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

func (f *fixture) trusted(t *testing.T, id int64) bool {
	t.Helper()
	is, err := f.archive.Trusted(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return is
}

// journalKind is one kind of source with a journal report setting. Both kinds
// have the sources 1 and 2.
type journalKind struct {
	name string
	set  func(a *Archive, ctx context.Context, tx *sql.Tx, sourceID int64, journal bool) error
	read func(a *Archive, ctx context.Context, sourceIDs []int64) (map[int64]bool, error)
	// first and second add an entry from source 1 and source 2, and again adds
	// source 1's message in the second way that kind has.
	first, second, again addEntry
}

var (
	imapKind = journalKind{
		name: "IMAP", set: (*Archive).SetIMAPJournalSource, read: (*Archive).IMAPJournalSources,
		first: collectedByAnna, second: collectedByOffice, again: collectedFromAnnasArchive,
	}
	smtpKind = journalKind{
		name: "SMTP", set: (*Archive).SetSMTPJournalSource, read: (*Archive).SMTPJournalSources,
		first: deliveredByPostfix, second: deliveredByExchange, again: deliveredByPostfix,
	}
)

func (f *fixture) setJournal(t *testing.T, kind journalKind, sourceID int64, journal bool) {
	t.Helper()
	err := sqlitedb.InTx(context.Background(), f.db.Writer, func(tx *sql.Tx) error {
		return kind.set(f.archive, context.Background(), tx, sourceID, journal)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) setIMAPJournalSource(t *testing.T, sourceID int64, journal bool) {
	t.Helper()
	f.setJournal(t, imapKind, sourceID, journal)
}

// assertRereads checks which messages wait to be read again, in any order,
// and takes them off the queue.
func (f *fixture) assertRereads(t *testing.T, what string, want ...int64) {
	t.Helper()
	got, err := f.archive.Rereads(context.Background(), 1000, nil)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s: messages %v wait to be read again, want %v", what, got, want)
	}
	if _, err := f.db.Writer.Exec("DELETE FROM reread"); err != nil {
		t.Fatal(err)
	}
}

// addEntry adds one history entry for body and returns its message ID.
type addEntry func(t *testing.T, f *fixture, body []byte) int64

func storedID(t *testing.T, result Result) int64 {
	t.Helper()
	stored, ok := result.(Stored)
	if !ok {
		t.Fatalf("capture gave %#v, want Stored", result)
	}
	return stored.Message.ID
}

func imported(t *testing.T, f *fixture, body []byte) int64 {
	t.Helper()
	return storedID(t, f.importBytes(t, body, name("report.eml")))
}

func archiveImported(t *testing.T, f *fixture, body []byte) int64 {
	t.Helper()
	return storedID(t, f.storeEntry(t, body, entryMeta("MailArchiva", "ab/report.eml")))
}

func collectedByAnna(t *testing.T, f *fixture, body []byte) int64 {
	t.Helper()
	return storedID(t, f.collectBytes(t, body, CollectedMeta{SourceID: sourceAnna, FolderID: annaInbox}))
}

func collectedByOffice(t *testing.T, f *fixture, body []byte) int64 {
	t.Helper()
	return storedID(t, f.collectBytes(t, body, CollectedMeta{SourceID: sourceOffice, FolderID: officeInbox}))
}

func collectedFromAnnasArchive(t *testing.T, f *fixture, body []byte) int64 {
	t.Helper()
	return storedID(t, f.collectBytes(t, body, CollectedMeta{SourceID: sourceAnna, FolderID: annaArchive}))
}

func deliveredByPostfix(t *testing.T, f *fixture, body []byte) int64 {
	t.Helper()
	return f.deliver(t, body, nil, sourcePostfix).Message.ID
}

func deliveredByExchange(t *testing.T, f *fixture, body []byte) int64 {
	t.Helper()
	return f.deliver(t, body, nil, sourceExchange).Message.ID
}

// Anyone can send a crafted journal report to a mailbox, and a mail server that
// sends plain copies passes it on. So only an import, a collection from a
// journal mailbox, or a delivery from a sender of journal reports makes a
// message trusted, whatever else its history holds.
func TestTrust(t *testing.T) {
	tests := []struct {
		name    string
		entries []addEntry
		// journal holds the sources marked as journal mailboxes.
		journal []int64
		// smtpJournal holds the SMTP sources marked as sending journal reports.
		smtpJournal []int64
		// removed is set when sources 1 of both kinds were removed after they
		// stored their mail.
		removed bool
		want    bool
	}{
		{name: "a browser import", entries: []addEntry{imported}, want: true},
		{name: "an archive file import", entries: []addEntry{archiveImported}, want: true},
		{name: "a collection", entries: []addEntry{collectedByAnna}},
		{name: "collections from two sources", entries: []addEntry{collectedByAnna, collectedByOffice}},
		{name: "an import, then a collection", entries: []addEntry{imported, collectedByAnna}, want: true},
		{name: "a collection, then an import", entries: []addEntry{collectedByAnna, imported}, want: true},
		{name: "an archive import, then a collection", entries: []addEntry{archiveImported, collectedByAnna}, want: true},
		{name: "a collection, then an archive import", entries: []addEntry{collectedByAnna, archiveImported}, want: true},
		{name: "a journal mailbox", entries: []addEntry{collectedByAnna}, journal: []int64{sourceAnna}, want: true},
		{name: "a removed journal mailbox", entries: []addEntry{collectedByAnna}, journal: []int64{sourceAnna}, removed: true, want: true},
		{name: "another source is a journal mailbox", entries: []addEntry{collectedByAnna}, journal: []int64{sourceOffice}},
		{name: "a journal mailbox, then an ordinary one", entries: []addEntry{collectedByAnna, collectedByOffice}, journal: []int64{sourceAnna}, want: true},
		{name: "an ordinary mailbox, then a journal mailbox", entries: []addEntry{collectedByOffice, collectedByAnna}, journal: []int64{sourceAnna}, want: true},
		{name: "an import beside a journal mailbox", entries: []addEntry{imported, collectedByAnna}, journal: []int64{sourceAnna}, want: true},
		{name: "a delivery", entries: []addEntry{deliveredByPostfix}},
		{name: "a delivery from a sender of reports", entries: []addEntry{deliveredByPostfix}, smtpJournal: []int64{sourcePostfix}, want: true},
		{name: "a delivery from a removed sender of reports", entries: []addEntry{deliveredByPostfix}, smtpJournal: []int64{sourcePostfix}, removed: true, want: true},
		{name: "another SMTP source sends reports", entries: []addEntry{deliveredByPostfix}, smtpJournal: []int64{sourceExchange}},
		{name: "a delivery and a collection", entries: []addEntry{deliveredByPostfix, collectedByAnna}},
		{name: "a delivery beside a journal mailbox", entries: []addEntry{deliveredByPostfix, collectedByOffice}, journal: []int64{sourceOffice}, want: true},
		{name: "a sender of reports beside a collection", entries: []addEntry{deliveredByExchange, collectedByAnna}, smtpJournal: []int64{sourceExchange}, want: true},
		{name: "an import, then a delivery", entries: []addEntry{imported, deliveredByPostfix}, want: true},
		{name: "a delivery, then an import", entries: []addEntry{deliveredByPostfix, imported}, want: true},
		{name: "a delivery, and the mailbox with the same ID is a journal mailbox", entries: []addEntry{deliveredByPostfix}, journal: []int64{sourceAnna}},
		{name: "a collection, and the SMTP source with the same ID sends reports", entries: []addEntry{collectedByAnna}, smtpJournal: []int64{sourcePostfix}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.addSources(t)
			// Another message's import must not count for this one.
			f.importNew(t, "another message")
			for _, source := range tt.journal {
				f.setIMAPJournalSource(t, source, true)
			}
			for _, source := range tt.smtpJournal {
				f.setJournal(t, smtpKind, source, true)
			}
			var id int64
			for _, add := range tt.entries {
				id = add(t, f, []byte("Subject: Report\r\n\r\nBody\r\n"))
			}
			if tt.removed {
				for _, statement := range []string{
					"UPDATE imap_source SET removed_at = 1, sealed_password = NULL WHERE id = 1",
					"UPDATE smtp_source SET removed_at = 1, address_key = NULL WHERE id = 1",
				} {
					if _, err := f.db.Writer.Exec(statement); err != nil {
						t.Fatal(err)
					}
				}
			}
			if got := f.trusted(t, id); got != tt.want {
				t.Errorf("Trusted = %t, want %t", got, tt.want)
			}
		})
	}

	t.Run("a message that doesn't exist", func(t *testing.T) {
		f := newFixture(t)
		if f.trusted(t, 999) {
			t.Error("Trusted = true, want false")
		}
	})
}

// A message whose trust changed must be read again, or it keeps a result that
// no longer fits. Any other would be read for nothing.
func TestSetJournalSource(t *testing.T) {
	for _, kind := range []journalKind{imapKind, smtpKind} {
		t.Run(kind.name, func(t *testing.T) { testSetJournalSource(t, kind) })
	}
}

func testSetJournalSource(t *testing.T, kind journalKind) {
	const first, second int64 = 1, 2
	f := newFixture(t)
	f.addSources(t)
	add := func(label string, result *ProcessingResult, entries ...addEntry) int64 {
		t.Helper()
		var id int64
		for _, entry := range entries {
			id = entry(t, f, []byte("Subject: "+label+"\r\n\r\nBody\r\n"))
		}
		if result != nil {
			f.record(t, id, *result)
		}
		return id
	}
	processed := &ProcessingResult{State: Processed, ListDate: testNow, Summary: &Summary{}}
	withProblems, unread := readSummary(testNow), unreadableAt(testNow)

	alone := add("only from this source", processed, kind.first)
	partly := add("with problems", &withProblems, kind.first)
	unreadable := add("unreadable", &unread, kind.first)
	both := add("from both sources", processed, kind.second, kind.first)
	waiting := add("not processed", nil, kind.first)
	add("imported too", processed, kind.first, imported)
	add("imported from a file too", processed, archiveImported, kind.first)
	other := add("only from the other source", processed, kind.second)
	add("only imported", processed, imported)
	// A message the source stored twice waits once.
	add("only from this source", nil, kind.again)
	f.assertRereads(t, "before any source is marked")

	f.setJournal(t, kind, first, false)
	f.assertRereads(t, "leaving the source unmarked")
	f.setJournal(t, kind, first, true)
	f.assertRereads(t, "marking the source", alone, partly, unreadable, both)
	f.setJournal(t, kind, first, true)
	f.assertRereads(t, "marking it again")
	if !f.trusted(t, waiting) {
		t.Error("a message not processed yet isn't trusted after its source was marked")
	}

	// The message in both sources is trusted through the first one already.
	f.setJournal(t, kind, second, true)
	f.assertRereads(t, "marking the other source", other)
	journal, err := kind.read(f.archive, t.Context(), []int64{first, second, 99})
	if err != nil || fmt.Sprint(journal) != fmt.Sprint(map[int64]bool{first: true, second: true, 99: false}) {
		t.Errorf("the setting read = %v, %v; want both sources and not 99", journal, err)
	}

	// The same message stays trusted through the other source.
	f.setJournal(t, kind, first, false)
	f.assertRereads(t, "unmarking the source", alone, partly, unreadable)
	f.setJournal(t, kind, second, false)
	f.assertRereads(t, "unmarking the other source", both, other)
	if journal, err := kind.read(f.archive, t.Context(), []int64{first}); err != nil || journal[first] {
		t.Errorf("the setting read = %v, %v; want the source unmarked", journal, err)
	}

	// A message that already waits stays there once.
	f.queue(t, alone)
	f.setJournal(t, kind, first, true)
	f.assertRereads(t, "marking a source with a waiting message", alone, partly, unreadable, both)
}

// A new entry can make a message with a result trusted. It must be read
// again, and processing woken for it.
func TestCaptureQueuesReread(t *testing.T) {
	body := []byte("Subject: Report\r\n\r\nBody\r\n")
	for _, tt := range []struct {
		name string
		// before are the entries the message has when it gets a result.
		before []addEntry
		// unread leaves the message without a result.
		unread bool
		add    addEntry
		want   bool
	}{
		{name: "a collected message is imported", before: []addEntry{collectedByOffice}, add: imported, want: true},
		{name: "a collected message is imported from a file", before: []addEntry{collectedByOffice}, add: archiveImported, want: true},
		{name: "a journal mailbox collects it too", before: []addEntry{collectedByOffice}, add: collectedByAnna, want: true},
		{name: "an ordinary mailbox collects it again", before: []addEntry{collectedByOffice}, add: collectedByOffice},
		{name: "an imported message is imported again", before: []addEntry{imported}, add: imported},
		{name: "a journal mailbox collects an imported message", before: []addEntry{imported}, add: collectedByAnna},
		{name: "an ordinary mailbox collects a journal mailbox's message", before: []addEntry{collectedByAnna}, add: collectedByOffice},
		{name: "a message without a result is imported", before: []addEntry{collectedByOffice}, unread: true, add: imported},
		{name: "a delivered message is imported", before: []addEntry{deliveredByExchange}, add: imported, want: true},
		{name: "a delivered message is imported from a file", before: []addEntry{deliveredByExchange}, add: archiveImported, want: true},
		{name: "a sender of reports delivers it too", before: []addEntry{deliveredByExchange}, add: deliveredByPostfix, want: true},
		{name: "a sender of reports delivers a collected message", before: []addEntry{collectedByOffice}, add: deliveredByPostfix, want: true},
		{name: "an ordinary mail server delivers it again", before: []addEntry{deliveredByExchange}, add: deliveredByExchange},
		{name: "a sender of reports delivers an imported message", before: []addEntry{imported}, add: deliveredByPostfix},
		{name: "an ordinary mail server delivers a report sender's message", before: []addEntry{deliveredByPostfix}, add: deliveredByExchange},
		{name: "a sender of reports delivers a message without a result", before: []addEntry{deliveredByExchange}, unread: true, add: deliveredByPostfix},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.addSources(t)
			f.setIMAPJournalSource(t, sourceAnna, true)
			f.setJournal(t, smtpKind, sourcePostfix, true)
			var id int64
			for _, add := range tt.before {
				id = add(t, f, body)
			}
			if !tt.unread {
				f.record(t, id, readSummary(testNow))
			}
			signalled(f.archive.CaptureSignal())

			tt.add(t, f, body)

			if got := signalled(f.archive.CaptureSignal()); got != tt.want {
				t.Errorf("the capture signal fired: %t, want %t", got, tt.want)
			}
			if tt.want {
				f.assertRereads(t, "after the capture", id)
			} else {
				f.assertRereads(t, "after the capture")
			}
		})
	}
}

// Reading a message can take a minute, and its source can be marked or
// unmarked meanwhile. A result read under the earlier trust would show a
// crafted report as archived mail, or hide a real one, so it is refused. The
// message stays queued and is read again.
func TestRecordRefusesOutdatedTrust(t *testing.T) {
	for _, readTrusted := range []bool{false, true} {
		outdated := ProcessingResult{
			Trusted: readTrusted, State: Processed, ListDate: testNow,
			Summary: &Summary{Subject: text("outdated"), Unwrapped: readTrusted},
		}
		current := ProcessingResult{
			Trusted: !readTrusted, State: Processed, ListDate: testNow,
			Summary: &Summary{Subject: text("current"), Unwrapped: !readTrusted},
		}
		// begin collects a message from a source that is marked as readTrusted
		// says.
		begin := func(t *testing.T) (*fixture, int64) {
			f := newFixture(t)
			f.addSources(t)
			f.withAccounts(t)
			f.setIMAPJournalSource(t, sourceAnna, readTrusted)
			return f, collectedByAnna(t, f, []byte("Subject: Report\r\n\r\nBody\r\n"))
		}
		subject := func(t *testing.T, f *fixture, id int64) string {
			t.Helper()
			message, _, err := f.archive.ReadMessage(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if message.Summary == nil {
				return ""
			}
			return *message.Summary.Subject
		}
		earlier := ProcessingResult{State: Processed, ListDate: testNow, Summary: &Summary{Subject: text("earlier")}}

		t.Run(fmt.Sprintf("first processing, read as trusted %t", readTrusted), func(t *testing.T) {
			f, id := begin(t)
			f.setIMAPJournalSource(t, sourceAnna, !readTrusted)

			if recorded, err := f.archive.RecordProcessed(t.Context(), id, outdated); err != nil || recorded {
				t.Errorf("RecordProcessed = %t, %v; want it refused", recorded, err)
			}
			if got, want := f.storedProcessing(t, id), (storedProcessing{state: "not_processed", listDate: testNow.UnixMilli()}); got != want {
				t.Errorf("the message holds %+v, want %+v", got, want)
			}
			if recorded, err := f.archive.RecordProcessed(t.Context(), id, current); err != nil || !recorded {
				t.Errorf("RecordProcessed with the current trust = %t, %v; want it recorded", recorded, err)
			}
			if got := subject(t, f, id); got != "current" {
				t.Errorf("the message shows %q, want current", got)
			}
		})

		t.Run(fmt.Sprintf("a reread, read as trusted %t", readTrusted), func(t *testing.T) {
			f, id := begin(t)
			f.record(t, id, earlier)
			f.setIMAPJournalSource(t, sourceAnna, !readTrusted)

			if err := f.archive.RecordReread(t.Context(), id, outdated); err != nil {
				t.Fatal(err)
			}
			if got := subject(t, f, id); got != "earlier" {
				t.Errorf("the message shows %q, want earlier", got)
			}
			if rereads, err := f.archive.Rereads(t.Context(), 10, nil); err != nil || !slices.Equal(rereads, []int64{id}) {
				t.Errorf("messages %v wait to be read again, %v; want %d", rereads, err, id)
			}
			f.updateIDs(t)

			if err := f.archive.RecordReread(t.Context(), id, current); err != nil {
				t.Fatal(err)
			}
			if got := subject(t, f, id); got != "current" {
				t.Errorf("the message shows %q, want current", got)
			}
			f.assertRereads(t, "after the current result")
			f.updateIDs(t, id)
		})

		t.Run(fmt.Sprintf("a retry, read as trusted %t", readTrusted), func(t *testing.T) {
			f, id := begin(t)
			f.record(t, id, unreadableAt(testNow))
			if err := f.archive.StartOperation(t.Context(), "outdated-retry-key-01", 1, Retry, []int64{id}); err != nil {
				t.Fatal(err)
			}
			f.setIMAPJournalSource(t, sourceAnna, !readTrusted)

			if err := f.archive.RecordRetry(t.Context(), id, outdated); err != nil {
				t.Fatal(err)
			}
			if got := subject(t, f, id); got != "" {
				t.Errorf("the message shows %q, want nothing", got)
			}
			if retries, err := f.archive.Retries(t.Context(), 10); err != nil || !slices.Equal(retries, []int64{id}) {
				t.Errorf("retries of %v wait, %v; want %d", retries, err, id)
			}
			f.updateIDs(t)

			if err := f.archive.RecordRetry(t.Context(), id, current); err != nil {
				t.Fatal(err)
			}
			if got := subject(t, f, id); got != "current" {
				t.Errorf("the message shows %q, want current", got)
			}
			if retries, err := f.archive.Retries(t.Context(), 10); err != nil || len(retries) != 0 {
				t.Errorf("retries of %v wait, %v; want none", retries, err)
			}
			f.updateIDs(t, id)
		})
	}
}
