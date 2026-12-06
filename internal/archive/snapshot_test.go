package archive

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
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
				ContentHash:     hashOf(bodies[k]),
				Size:            int64(len(bodies[k])),
				FirstArchivedAt: time.UnixMilli(dates[k].firstArchived).UTC(),
			}
			if !item.FirstArchivedAt.Equal(want.FirstArchivedAt) || item.FirstArchivedAt.Location() != time.UTC {
				t.Errorf("item %d FirstArchivedAt = %v, want %v in UTC", item.MessageID, item.FirstArchivedAt, want.FirstArchivedAt)
			}
			item.FirstArchivedAt = want.FirstArchivedAt
			if item != want {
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
		return filepath.Join(f.dataDir, blobPath(hashOf(bodies[label])))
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
	path := filepath.Join(f.dataDir, blobPath(hashOf(body)))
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
