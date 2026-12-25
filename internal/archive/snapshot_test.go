package archive

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// itemIDs returns the items' message IDs in order.
func itemIDs(items []Item) []int64 {
	ids := make([]int64, len(items))
	for i, item := range items {
		ids[i] = item.MessageID
	}
	return ids
}

// Snapshot reads each selected message once and sorts the items into the
// list's order: list date, then first archive time, then ID, each newest
// first. The dates come from TestListOrder, so neither time alone, nor the
// ID, gives the order, and the IDs arrive in an order that isn't it either.
func TestSnapshotSortsIntoListOrder(t *testing.T) {
	f := newFixture(t)
	bodies := make([][]byte, 5)
	ids := make([]int64, 5)
	for i := range ids {
		bodies[i] = fmt.Appendf(nil, "Subject: %d\r\n\r\nBody\r\n", i)
		stored, ok := f.importBytes(t, bodies[i], nil).(Stored)
		if !ok {
			t.Fatalf("import %d = %#v, want Stored", i, stored)
		}
		ids[i] = stored.Message.ID
	}
	dates := []struct{ listDate, firstArchived int64 }{
		{5_000, 1_000},
		{9_000, 1_000},
		{5_000, 2_000},
		{3_000, 4_000},
		{3_000, 4_000},
	}
	for i, date := range dates {
		f.setDates(t, ids[i], date.listDate, date.firstArchived)
	}

	for _, given := range [][]int64{
		{ids[0], ids[1], ids[2], ids[3], ids[4]},
		{ids[3], ids[0], ids[4], ids[2], ids[1]},
	} {
		items, err := f.archive.Snapshot(context.Background(), given)
		if err != nil {
			t.Fatalf("Snapshot(%v): %v", given, err)
		}

		order := []int{1, 2, 0, 4, 3}
		if got, want := itemIDs(items), []int64{ids[1], ids[2], ids[0], ids[4], ids[3]}; !slices.Equal(got, want) {
			t.Fatalf("Snapshot(%v) = %v, want %v", given, got, want)
		}
		for i, item := range items {
			k := order[i]
			want := Item{
				MessageID:       ids[k],
				ContentHash:     testutil.SHA256Hex(bodies[k]),
				Size:            int64(len(bodies[k])),
				FirstArchivedAt: time.UnixMilli(dates[k].firstArchived).UTC(),
			}
			if !item.FirstArchivedAt.Equal(want.FirstArchivedAt) || item.FirstArchivedAt.Location() != time.UTC {
				t.Errorf("item %d FirstArchivedAt = %v, want %v in UTC", item.MessageID, item.FirstArchivedAt, want.FirstArchivedAt)
			}
			if item.MessageID != want.MessageID || item.ContentHash != want.ContentHash || item.Size != want.Size {
				t.Errorf("item %d = %+v, want %+v", i, item, want)
			}
		}
	}
}

// IDs that name no message refuse the whole snapshot, and the error lists
// them in the order given.
func TestSnapshotRefusesUnknownIDs(t *testing.T) {
	f := newFixture(t)
	known := f.importNew(t, "known")

	_, err := f.archive.Snapshot(context.Background(), []int64{known + 7, known, known + 3})

	unknown, ok := errors.AsType[*UnknownMessagesError](err)
	if !ok {
		t.Fatalf("err = %v, want *UnknownMessagesError", err)
	}
	if want := []int64{known + 7, known + 3}; !slices.Equal(unknown.IDs, want) {
		t.Fatalf("unknown IDs = %v, want %v", unknown.IDs, want)
	}
}

// A selection of 10,000 IDs reaches SQLite as one JSON array, not one
// placeholder each, and every unknown one is named.
func TestSnapshotTakesTenThousandIDs(t *testing.T) {
	f := newFixture(t)
	known := []int64{f.importNew(t, "a"), f.importNew(t, "b"), f.importNew(t, "c")}

	ids := slices.Clone(known)
	var wantUnknown []int64
	for id := int64(1_000_000); len(ids) < 10_000; id++ {
		ids = append(ids, id)
		wantUnknown = append(wantUnknown, id)
	}
	_, err := f.archive.Snapshot(context.Background(), ids)

	unknown, ok := errors.AsType[*UnknownMessagesError](err)
	if !ok {
		t.Fatalf("err = %v, want *UnknownMessagesError", err)
	}
	if len(unknown.IDs) != 9_997 || !slices.Equal(unknown.IDs, wantUnknown) {
		t.Fatalf("unknown IDs = %d, want the 9,997 unknown ones in the order given", len(unknown.IDs))
	}
}

// describeEntry spells out every field of an entry, so two lists of entries
// compare as strings and a failure shows both.
func describeEntry(entry Entry) string {
	switch entry := entry.(type) {
	case ImportEntry:
		fileName := "<none>"
		if entry.FileName != nil {
			fileName = fmt.Sprintf("%q", *entry.FileName)
		}
		return fmt.Sprintf("import at %s by %q as %s", entry.ObservedAt.Format(time.RFC3339Nano), entry.AccountEmail, fileName)
	case CollectionEntry:
		receivedAt := "<none>"
		if entry.ReceivedAt != nil {
			receivedAt = entry.ReceivedAt.Format(time.RFC3339Nano)
		}
		return fmt.Sprintf("collection at %s from source %d folder %d, received %s",
			entry.ObservedAt.Format(time.RFC3339Nano), entry.SourceID, entry.FolderID, receivedAt)
	case ArchiveImportEntry:
		return fmt.Sprintf("archive import at %s labelled %q from %q at %q",
			entry.ObservedAt.Format(time.RFC3339Nano), entry.SourceLabel, entry.ArchiveName, entry.EntryPath)
	case DeliveryEntry:
		sender := "<none>"
		if entry.EnvelopeSender != nil {
			sender = fmt.Sprintf("%q", *entry.EnvelopeSender)
		}
		return fmt.Sprintf("delivery at %s from source %d by %s", entry.ObservedAt.Format(time.RFC3339Nano), entry.SourceID, sender)
	default:
		return fmt.Sprintf("unknown entry %T", entry)
	}
}

func describeEntries(entries []Entry) []string {
	described := make([]string, len(entries))
	for i, entry := range entries {
		described[i] = describeEntry(entry)
	}
	return described
}

// Each item carries every entry for its bytes, of every kind, in the order
// they were recorded. The recorded times run backwards here, so
// only the entries' order of recording gives the expected order.
func TestSnapshotReadsHistory(t *testing.T) {
	f := newFixture(t)
	f.addSources(t)
	shared := []byte("Subject: shared\r\n\r\nBody\r\n")
	alone := []byte("Subject: alone\r\n\r\nBody\r\n")
	recorded := func(seconds int) time.Time { return time.UnixMilli(5_000_000_000_000 - int64(seconds)*1000).UTC() }
	step := 0
	// backdate gives the entry just recorded a time before every earlier one.
	backdate := func() time.Time {
		t.Helper()
		step++
		at := recorded(step)
		if _, err := f.db.Writer.Exec("UPDATE source_observation SET observed_at = ? WHERE id = (SELECT MAX(id) FROM source_observation)",
			at.UnixMilli()); err != nil {
			t.Fatal(err)
		}
		return at
	}

	first, ok := f.importBytes(t, shared, name("q3.eml")).(Stored)
	if !ok {
		t.Fatalf("import = %#v, want Stored", first)
	}
	sharedID := first.Message.ID
	importedAt := backdate()
	f.collectBytes(t, shared, CollectedMeta{SourceID: 1, FolderID: 2, ReceivedAt: receivedAt(received)})
	collectedAt := backdate()
	second, ok := f.importBytes(t, alone, nil).(Stored)
	if !ok {
		t.Fatalf("import = %#v, want Stored", second)
	}
	aloneID := second.Message.ID
	aloneAt := backdate()
	f.importBytes(t, shared, nil)
	reimportedAt := backdate()
	f.collectBytes(t, shared, CollectedMeta{SourceID: 2, FolderID: 3})
	otherSourceAt := backdate()
	f.storeEntry(t, shared, entryMeta(mailArchiva, "ab/cd/1234.eml"))
	archiveAt := backdate()
	f.deliver(t, shared, name("anna@example.test"), sourcePostfix)
	deliveredAt := backdate()
	f.deliver(t, shared, nil, sourceExchange)
	bouncedAt := backdate()

	items, err := f.archive.Snapshot(context.Background(), []int64{aloneID, sharedID})
	if err != nil {
		t.Fatal(err)
	}

	want := map[int64][]Entry{
		sharedID: {
			ImportEntry{ObservedAt: importedAt, AccountEmail: account, FileName: name("q3.eml")},
			CollectionEntry{ObservedAt: collectedAt, SourceID: 1, FolderID: 2, ReceivedAt: receivedAt(received)},
			ImportEntry{ObservedAt: reimportedAt, AccountEmail: account},
			CollectionEntry{ObservedAt: otherSourceAt, SourceID: 2, FolderID: 3},
			ArchiveImportEntry{ObservedAt: archiveAt, SourceLabel: mailArchiva, ArchiveName: exportName, EntryPath: "ab/cd/1234.eml"},
			DeliveryEntry{ObservedAt: deliveredAt, SourceID: sourcePostfix, EnvelopeSender: name("anna@example.test")},
			DeliveryEntry{ObservedAt: bouncedAt, SourceID: sourceExchange},
		},
		aloneID: {
			ImportEntry{ObservedAt: aloneAt, AccountEmail: account},
		},
	}
	if len(items) != 2 {
		t.Fatalf("Snapshot returned %d items, want 2", len(items))
	}
	for _, item := range items {
		got, want := describeEntries(item.History), describeEntries(want[item.MessageID])
		if !slices.Equal(got, want) {
			t.Errorf("message %d's history =\n%s\nwant\n%s", item.MessageID, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		for _, entry := range item.History {
			if at := entryTime(entry); at.Location() != time.UTC {
				t.Errorf("message %d has an entry at %v, want UTC", item.MessageID, at)
			}
		}
	}
}

func entryTime(entry Entry) time.Time {
	switch entry := entry.(type) {
	case ImportEntry:
		return entry.ObservedAt
	case CollectionEntry:
		return entry.ObservedAt
	case ArchiveImportEntry:
		return entry.ObservedAt
	case DeliveryEntry:
		return entry.ObservedAt
	}
	return time.Time{}
}

// The manifest writes each recorded string exactly, and JSON would replace
// bytes that aren't UTF-8. So the snapshot refuses such a string and names
// where it is, without its value.
func TestSnapshotRefusesInvalidUTF8(t *testing.T) {
	const invalid = "q3\xff.eml"
	body := []byte("Subject: odd\r\n\r\nBody\r\n")
	imported := func(t *testing.T, f *fixture) Result { return f.importBytes(t, body, name("q3.eml")) }
	archived := func(t *testing.T, f *fixture) Result {
		return f.storeEntry(t, body, ArchiveImportMeta{SourceLabel: "q3", ArchiveName: "q3.tar.gz", EntryPath: "q3.eml"})
	}
	delivered := func(t *testing.T, f *fixture) Result {
		f.addSources(t)
		return f.deliver(t, body, name("q3@example.test"), sourcePostfix)
	}
	for _, tt := range []struct {
		field string
		store func(t *testing.T, f *fixture) Result
	}{
		{"file_name", imported},
		{"account_email", imported},
		{"source_label", archived},
		{"archive_name", archived},
		{"entry_path", archived},
		{"envelope_sender", delivered},
	} {
		t.Run(tt.field, func(t *testing.T) {
			f := newFixture(t)
			stored, ok := tt.store(t, f).(Stored)
			if !ok {
				t.Fatalf("capture = %#v, want Stored", stored)
			}
			id := stored.Message.ID
			if _, err := f.db.Writer.Exec("UPDATE source_observation SET "+tt.field+" = CAST(? AS TEXT) WHERE message_id = ?",
				[]byte(invalid), id); err != nil {
				t.Fatal(err)
			}

			items, err := f.archive.Snapshot(context.Background(), []int64{id})

			if err == nil {
				t.Fatalf("Snapshot = %+v, want an error", items)
			}
			if items != nil {
				t.Errorf("Snapshot returned %d items with its error, want none", len(items))
			}
			message := err.Error()
			if !strings.Contains(message, fmt.Sprintf("message %d", id)) || !strings.Contains(message, tt.field) {
				t.Errorf("error %q doesn't name message %d and %s", message, id, tt.field)
			}
			if strings.Contains(message, "q3") || strings.ContainsRune(message, utf8.RuneError) {
				t.Errorf("error %q holds the value", message)
			}
		})
	}
}

// CheckStored only looks at each original's size, so a file that kept its size
// passes here and fails later, when the export hashes it.
func TestCheckStored(t *testing.T) {
	f := newFixture(t)
	bodies := map[string][]byte{}
	var ids []int64
	for _, label := range []string{"kept", "removed", "grown", "changed"} {
		bodies[label] = fmt.Appendf(nil, "Subject: %s\r\n\r\nBody\r\n", label)
		stored, ok := f.importBytes(t, bodies[label], nil).(Stored)
		if !ok {
			t.Fatalf("import %s = %#v, want Stored", label, stored)
		}
		ids = append(ids, stored.Message.ID)
	}
	blob := func(label string) string {
		return filepath.Join(f.dataDir, blobPath(testutil.SHA256Hex(bodies[label])))
	}
	items, err := f.archive.Snapshot(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("every original in place", func(t *testing.T) {
		unavailable, err := f.archive.CheckStored(context.Background(), items)
		if err != nil || len(unavailable) != 0 {
			t.Fatalf("CheckStored = %+v, %v; want nothing", unavailable, err)
		}
		if failures := f.status.Snapshot().Failures; len(failures) != 0 {
			t.Errorf("failures = %+v, want none", failures)
		}
	})

	if err := os.Remove(blob("removed")); err != nil {
		t.Fatal(err)
	}
	appendByte(t, blob("grown"))
	changed := append([]byte(nil), bodies["changed"]...)
	changed[len(changed)-1] ^= 0xff
	if err := os.WriteFile(blob("changed"), changed, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("a missing and a resized original", func(t *testing.T) {
		unavailable, err := f.archive.CheckStored(context.Background(), items)
		if err != nil {
			t.Fatal(err)
		}
		// The items are in list order: newest first, which is the highest ID
		// here, because every message has the same dates.
		want := []Unavailable{
			{MessageID: ids[2], Category: opstatus.StoredOriginalDamaged},
			{MessageID: ids[1], Category: opstatus.StoredOriginalMissing},
		}
		if !slices.Equal(unavailable, want) {
			t.Fatalf("CheckStored = %+v, want %+v", unavailable, want)
		}

		// One failure event per failed original, in the same order, each with
		// the message's ID and content hash, as a single download records it.
		failures := f.status.Snapshot().Failures
		wantEvents := []struct {
			category opstatus.Category
			id       int64
			hash     string
			size     int64
		}{
			{opstatus.StoredOriginalDamaged, ids[2], testutil.SHA256Hex(bodies["grown"]), int64(len(bodies["grown"]))},
			{opstatus.StoredOriginalMissing, ids[1], testutil.SHA256Hex(bodies["removed"]), int64(len(bodies["removed"]))},
		}
		if len(failures) != len(wantEvents) {
			t.Fatalf("failures = %+v, want %d", failures, len(wantEvents))
		}
		for i, want := range wantEvents {
			got := failures[i]
			if got.Category != want.category || got.MessageID == nil || *got.MessageID != want.id ||
				got.ContentHash == nil || *got.ContentHash != want.hash || got.Repeats != 1 {
				t.Errorf("failure %d = %+v, want %s for message %d with hash %s", i, got, want.category, want.id, want.hash)
			}
			// The size is the message's, not that of what is on disk.
			if got.CapturedAt == nil || !got.CapturedAt.Equal(testNow) || got.Size == nil || *got.Size != want.size {
				t.Errorf("failure %d = %+v, want captured at %s with %d bytes", i, got, testNow, want.size)
			}
		}
	})
}

// CheckStored never reads an original. A file that can't be opened for
// reading still passes, because opening it would be a read.
func TestCheckStoredReadsNoFile(t *testing.T) {
	f := newFixture(t)
	body := []byte("Subject: closed\r\n\r\nBody\r\n")
	stored, ok := f.importBytes(t, body, nil).(Stored)
	if !ok {
		t.Fatalf("import = %#v, want Stored", stored)
	}
	path := filepath.Join(f.dataDir, blobPath(testutil.SHA256Hex(body)))
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o600) })
	items, err := f.archive.Snapshot(context.Background(), []int64{stored.Message.ID})
	if err != nil {
		t.Fatal(err)
	}

	unavailable, err := f.archive.CheckStored(context.Background(), items)

	if err != nil || len(unavailable) != 0 {
		t.Fatalf("CheckStored = %+v, %v; want nothing", unavailable, err)
	}
}

func appendByte(t *testing.T, path string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
}
