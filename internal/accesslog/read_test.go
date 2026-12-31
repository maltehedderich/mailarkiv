package accesslog

import (
	"math"
	"slices"
	"testing"
	"time"
)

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
		page, err := f.List(t.Context(), Filter{}, tt.page)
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
	if _, err := f.List(t.Context(), Filter{}, 0); err == nil {
		t.Error("page 0 was accepted")
	}
}

// matching returns the IDs of the records that List finds, newest first, and
// checks that Older finds the same ones and that the total counts them.
func (f *fixture) matching(t *testing.T, filter Filter) []int64 {
	t.Helper()
	page, err := f.List(t.Context(), filter, 1)
	if err != nil {
		t.Fatal(err)
	}
	listed := entryIDs(page.Entries)
	older, err := f.Older(t.Context(), filter, math.MaxInt64)
	if err != nil {
		t.Fatal(err)
	}
	if got := entryIDs(older); !slices.Equal(got, listed) {
		t.Errorf("Older(%+v) = %v, and List has %v", filter, got, listed)
	}
	if page.Total != len(listed) {
		t.Errorf("List(%+v) counts %d records and has %d", filter, page.Total, len(listed))
	}
	return listed
}

func entryIDs(entries []Entry) []int64 {
	ids := []int64{}
	for _, entry := range entries {
		ids = append(ids, entry.ID)
	}
	return ids
}

func TestFilter(t *testing.T) {
	t.Parallel()
	f := newFixture(t) // Leaves record 1.
	if _, err := f.db.Writer.Exec("INSERT INTO account (email, created_at) VALUES ('second@example.test', 0)"); err != nil {
		t.Fatal(err)
	}
	second := opening(2, 7)
	second.AccountID = 2
	f.clock.Advance(time.Hour)
	f.begin(t, opening(1, 7)) // 2
	f.begin(t, second)        // 3
	f.clock.Advance(time.Hour)
	f.begin(t, opening(1, 8)) // 4
	export := f.begin(t, Request{Session: [32]byte{1}, AccountID: 1, Action: ExportDownload})
	if err := export.AddMessages(t.Context(), []int64{7, 8, 9}); err != nil { // 5
		t.Fatal(err)
	}

	hour := func(n int) time.Time { return start.Add(time.Duration(n) * time.Hour) }
	for _, tt := range []struct {
		name   string
		filter Filter
		want   []int64
	}{
		{"nothing", Filter{}, []int64{5, 4, 3, 2, 1}},
		{"a person", Filter{AccountID: 1}, []int64{5, 4, 2}},
		{"an unknown person", Filter{AccountID: 99}, []int64{}},
		{"a message, also among others", Filter{MessageID: 7}, []int64{5, 3, 2}},
		{"an action", Filter{Action: "message_open"}, []int64{4, 3, 2}},
		{"an action that nobody took", Filter{Action: "message_delete"}, []int64{}},
		{"from an instant on", Filter{From: hour(1)}, []int64{5, 4, 3, 2}},
		{"before an instant", Filter{Before: hour(1)}, []int64{1}},
		{"a period", Filter{From: hour(1), Before: hour(2)}, []int64{3, 2}},
		{"all at once", Filter{AccountID: 1, MessageID: 7, Action: "message_open", From: hour(1), Before: hour(2)}, []int64{2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := f.matching(t, tt.filter); !slices.Equal(got, tt.want) {
				t.Errorf("records = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestOlder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	const records = batchSize + 10
	for message := range int64(records) {
		f.begin(t, opening(1, message+1))
	}
	// Without the record of turning it on, which isn't about a person.
	filter := Filter{AccountID: 1}
	var got []int64
	before := int64(records + 1)
	for {
		entries, err := f.Older(t.Context(), filter, before)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) == 0 {
			break
		}
		got = append(got, entryIDs(entries)...)
		before = got[len(got)-1]
	}
	// Records 2 to batchSize+11, from before the last one down.
	if len(got) != records-1 || got[0] != records || got[len(got)-1] != 2 || !slices.IsSortedFunc(got, func(a, b int64) int { return int(b - a) }) {
		t.Errorf("read %d records from %d to %d, want %d from %d to 2", len(got), got[0], got[len(got)-1], records-1, records)
	}
}

func TestMessages(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	record := f.begin(t, Request{AccountID: 1, Action: MessageDelete})
	if err := record.AddMessages(t.Context(), []int64{9, 7, 8}); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		record int64
		want   []int64
	}{{record.ID(), []int64{7, 8, 9}}, {1, nil}} {
		got, err := f.Messages(t.Context(), tt.record)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("Messages(%d) = %v, want %v", tt.record, got, tt.want)
		}
	}
}
