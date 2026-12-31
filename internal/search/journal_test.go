package search

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

func journalFixture(t *testing.T, name string) []byte {
	t.Helper()
	original, err := os.ReadFile(filepath.Join("..", "mailparse", "testdata", "journal", name))
	if err != nil {
		t.Fatal(err)
	}
	return original
}

// A journal report's envelope is the only record of Bcc and of the mailboxes
// behind a list or an alias, so its addresses must find the message. A report
// that isn't trusted may be made up, so its envelope must not.
func TestJournalSearch(t *testing.T) {
	f := newFixture(t, testutil.SearchBinary(t))
	account := f.account()
	// The journaled To header names only the alias, nora@example.test.
	imported := f.importBytes([]byte(strings.Replace(string(journalFixture(t, "exchange.eml")),
		"To: nora@example.test\n", "To: <postfach@example.test>, Forwarded: <nora@example.test>\n", 1)))
	collectedReport := []byte(strings.ReplaceAll(string(journalFixture(t, "workmail.eml")), "@example.test", "@untrusted.test"))
	collected := f.collectBytes(collectedReport)
	// The SMTP source has the ID of the mailbox, whose setting changes below.
	delivered := f.deliverBytes(testutil.CRLF([]byte(
		strings.ReplaceAll(string(journalFixture(t, "exchange.eml")), "@example.test", "@delivered.test"))))
	f.runProcessing()
	f.waitForProcessed(3)
	f.runSearch()
	f.waitForIndexing(IndexingUpToDate)

	expect := func(what string, q Query, want ...int64) {
		t.Helper()
		got, err := f.matching(q, 10)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if !slices.Equal(got.IDs, want) {
			t.Errorf("%s finds %v, want %v", what, got.IDs, want)
		}
	}

	for _, tt := range []struct{ what, address string }{
		{"an address only on a Bcc line", "revision@example.test"},
		{"an address only after Expanded", "vertrieb@example.test"},
		{"an address only after Forwarded", "empfang@example.test"},
		{"the mailbox behind an alias", "postfach@example.test"},
		{"the journaled To header's address", "nora@example.test"},
	} {
		expect(tt.what+", in To,", Query{To: tt.address}, imported)
		expect(tt.what+", in Words,", Query{Words: tt.address}, imported)
		expect(tt.what+", in From,", Query{From: tt.address})
	}
	for _, tt := range []struct{ what, address string }{
		{"the envelope sender", "buero@example.test"},
		{"the on-behalf-of address", "leitung@example.test"},
		{"the journaled From header's address", "greta@example.test"},
	} {
		expect(tt.what+", in From,", Query{From: tt.address}, imported)
		expect(tt.what+", in Words,", Query{Words: tt.address}, imported)
		expect(tt.what+", in To,", Query{To: tt.address})
	}
	expect("the journaling address, in From,", Query{From: "journaling@example.test"})
	expect("a delivered report's Bcc address, in To,", Query{To: "revision@delivered.test"}, delivered)
	expect("a delivered report's own sender, in From,", Query{From: "journaling@delivered.test"})

	// As received, the envelope is body text, which Words finds in any mail.
	expectAsReceived := func(when string) {
		t.Helper()
		for _, name := range []string{"buero", "leitung", "nora", "tom", "vertrieb", "paul", "empfang", "revision", "lager"} {
			expect(when+", an untrusted report's "+name+", in From,", Query{From: name + "@untrusted.test"})
			expect(when+", an untrusted report's "+name+", in To,", Query{To: name + "@untrusted.test"})
		}
		expect(when+", an untrusted report's own sender, in From,", Query{From: "journaling@untrusted.test"}, collected)
	}
	expectAsReceived("before its source is marked")

	notes := 0
	setJournal := func(journal bool) {
		t.Helper()
		if err := sqlitedb.InTx(t.Context(), f.db.Writer, func(tx *sql.Tx) error {
			return f.archive.SetIMAPJournalSource(t.Context(), tx, 1, journal)
		}); err != nil {
			t.Fatal(err)
		}
		// A capture wakes processing, which would otherwise look again within 5 s.
		notes++
		f.importNote(notes)
	}
	bcc := Query{To: "revision@untrusted.test"}
	waitForBcc := func(what string, want ...int64) {
		t.Helper()
		f.waitFor(what, func() bool {
			got, err := f.matching(bcc, 10)
			return err == nil && slices.Equal(got.IDs, want)
		})
	}
	setJournal(true)
	waitForBcc("the marked source's report", collected)
	expect("a marked source's report, by its envelope sender in From,", Query{From: "buero@untrusted.test"}, collected)
	expect("a marked source's report, by its own sender in From,", Query{From: "journaling@untrusted.test"})
	setJournal(false)
	waitForBcc("the unmarked source's report")
	expectAsReceived("after its source is unmarked")
	expect("a delivered report's Bcc address, after the mailbox is unmarked, in To,", Query{To: "revision@delivered.test"}, delivered)

	// An import trusts the report whatever its source's setting is.
	if id := f.importBytes(collectedReport); id != collected {
		t.Fatalf("the import made message %d, want %d again", id, collected)
	}
	waitForBcc("the report that was also imported", collected)
	setJournal(true)
	setJournal(false)
	if waiting, err := f.archive.Rereads(t.Context(), 10, nil); err != nil || len(waiting) != 0 {
		t.Errorf("messages %v wait to be read again, %v; want none", waiting, err)
	}
	expect("an imported report's Bcc address, in To, with its source unmarked,", bcc, collected)

	const key = "journal-deletion-key-0001"
	if err := f.archive.DeleteMessage(t.Context(), key, account, imported); err != nil {
		t.Fatal(err)
	}
	f.waitFor("the deletion", func() bool {
		op, err := f.archive.Operation(t.Context(), key, account)
		return err == nil && op.Done == 1
	})
	expect("a deleted report's Bcc address, in To,", Query{To: "revision@example.test"})
	expect("a deleted report's Bcc address, in Words,", Query{Words: "revision@example.test"})
}
