package search

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
	collected := f.collectBytes([]byte(strings.ReplaceAll(string(journalFixture(t, "workmail.eml")),
		"@example.test", "@untrusted.test")))
	f.runProcessing()
	f.waitForProcessed(2)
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

	// As received, the envelope is body text, which Words finds in any mail.
	for _, name := range []string{"buero", "leitung", "nora", "tom", "vertrieb", "paul", "empfang", "revision", "lager"} {
		expect("an untrusted report's "+name+", in From,", Query{From: name + "@untrusted.test"})
		expect("an untrusted report's "+name+", in To,", Query{To: name + "@untrusted.test"})
	}
	expect("an untrusted report's own sender, in From,", Query{From: "journaling@untrusted.test"}, collected)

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
