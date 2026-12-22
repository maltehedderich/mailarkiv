package archive

import (
	"context"
	"testing"
)

// Anyone can send a crafted journal report to a mailbox, so only an import
// makes a message trusted, whatever else its history holds.
func TestTrust(t *testing.T) {
	type entry func(t *testing.T, f *fixture, body []byte) Result
	imported := func(t *testing.T, f *fixture, body []byte) Result {
		return f.importBytes(t, body, name("report.eml"))
	}
	archiveImported := func(t *testing.T, f *fixture, body []byte) Result {
		return f.storeEntry(t, body, entryMeta("MailArchiva", "ab/report.eml"))
	}
	collected := func(t *testing.T, f *fixture, body []byte) Result {
		return f.collectBytes(t, body, CollectedMeta{SourceID: sourceAnna, FolderID: annaInbox})
	}
	collectedElsewhere := func(t *testing.T, f *fixture, body []byte) Result {
		return f.collectBytes(t, body, CollectedMeta{SourceID: sourceOffice, FolderID: officeInbox})
	}
	tests := []struct {
		name    string
		entries []entry
		want    bool
	}{
		{"a browser import", []entry{imported}, true},
		{"an archive file import", []entry{archiveImported}, true},
		{"a collection", []entry{collected}, false},
		{"collections from two sources", []entry{collected, collectedElsewhere}, false},
		{"an import, then a collection", []entry{imported, collected}, true},
		{"a collection, then an import", []entry{collected, imported}, true},
		{"an archive import, then a collection", []entry{archiveImported, collected}, true},
		{"a collection, then an archive import", []entry{collected, archiveImported}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.addSources(t)
			// Another message's import must not count for this one.
			f.importNew(t, "another message")
			var id int64
			for _, add := range tt.entries {
				stored, ok := add(t, f, []byte("Subject: Report\r\n\r\nBody\r\n")).(Stored)
				if !ok {
					t.Fatal("the message wasn't stored")
				}
				id = stored.Message.ID
			}
			if got, err := f.archive.Trusted(context.Background(), id); err != nil || got != tt.want {
				t.Errorf("Trusted = %t, %v; want %t", got, err, tt.want)
			}
		})
	}

	t.Run("a message that doesn't exist", func(t *testing.T) {
		f := newFixture(t)
		if got, err := f.archive.Trusted(context.Background(), 999); err != nil || got {
			t.Errorf("Trusted = %t, %v; want false", got, err)
		}
	})
}
