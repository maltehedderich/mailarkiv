package archive

import (
	"context"
	"slices"
	"testing"
	"time"
)

// Select all on the full list takes every message's ID and size in list
// order, and only the total once there are more than the limit.
func TestListSizes(t *testing.T) {
	f := newFixture(t)

	messages, total, err := f.archive.ListSizes(context.Background(), 3)
	if err != nil || len(messages) != 0 || total != 0 {
		t.Fatalf("an empty archive = %v, %d, %v; want nothing and 0", messages, total, err)
	}

	labels := []string{"first", "second, longer", "third, the longest of all"}
	ids := make([]int64, len(labels))
	for i, label := range labels {
		ids[i] = f.importNew(t, label)
	}
	// The list's order is neither the import order nor the IDs'.
	f.setDates(t, ids[0], 5_000, 1_000)
	f.setDates(t, ids[1], 9_000, 1_000)
	f.setDates(t, ids[2], 5_000, 2_000)
	size := func(label string) int64 { return int64(len("Subject: " + label + "\r\n\r\nBody\r\n")) }

	messages, total, err = f.archive.ListSizes(context.Background(), 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []MessageSize{
		{ID: ids[1], Size: size(labels[1])},
		{ID: ids[2], Size: size(labels[2])},
		{ID: ids[0], Size: size(labels[0])},
	}
	if !slices.Equal(messages, want) || total != 3 {
		t.Fatalf("ListSizes(3) = %v, %d; want %v, 3", messages, total, want)
	}

	f.importNew(t, "fourth")
	messages, total, err = f.archive.ListSizes(context.Background(), 3)
	if err != nil || len(messages) != 0 || total != 4 {
		t.Fatalf("ListSizes(3) of 4 = %v, %d, %v; want only the total, 4", messages, total, err)
	}
}

// Select all on a search takes the sizes of the IDs the search found, in
// the order it found them. An ID that names no message is left out.
func TestSizes(t *testing.T) {
	f := newFixture(t)
	short := f.importNew(t, "short")
	long := f.importNew(t, "a good deal longer")

	sizes, err := f.archive.Sizes(context.Background(), []int64{long, long + 100, short})
	if err != nil {
		t.Fatal(err)
	}
	want := []MessageSize{
		{ID: long, Size: int64(len("Subject: a good deal longer\r\n\r\nBody\r\n"))},
		{ID: short, Size: int64(len("Subject: short\r\n\r\nBody\r\n"))},
	}
	if !slices.Equal(sizes, want) {
		t.Fatalf("Sizes = %v, want %v", sizes, want)
	}

	sizes, err = f.archive.Sizes(context.Background(), []int64{})
	if err != nil || len(sizes) != 0 {
		t.Fatalf("Sizes of none = %v, %v; want none", sizes, err)
	}
}

// Select all on Processing problems takes only messages processed with
// problems or unreadable, in list order, and only the total past the limit.
func TestProblemSizes(t *testing.T) {
	f := newFixture(t)

	messages, total, err := f.archive.ProblemSizes(context.Background(), 3)
	if err != nil || len(messages) != 0 || total != 0 {
		t.Fatalf("an empty archive = %v, %d, %v; want nothing and 0", messages, total, err)
	}

	labels := []string{"waiting", "clean", "partly one", "unreadable", "partly two"}
	ids := make([]int64, len(labels))
	for i, label := range labels {
		ids[i] = f.importNew(t, label)
	}
	size := func(label string) int64 { return int64(len("Subject: " + label + "\r\n\r\nBody\r\n")) }

	f.record(t, ids[1], ProcessingResult{State: Processed, ListDate: time.UnixMilli(9_000).UTC(), Summary: &Summary{}})
	f.record(t, ids[2], readSummary(time.UnixMilli(5_000).UTC()))
	f.record(t, ids[3], ProcessingResult{State: Unreadable, ListDate: time.UnixMilli(9_000).UTC(), Problems: []Problem{{Kind: "malformed_header"}}})
	f.record(t, ids[4], readSummary(time.UnixMilli(5_000).UTC()))
	// The order depends on list_date, then first_archived_at, not IDs.
	f.setDates(t, ids[2], 5_000, 1_000)
	f.setDates(t, ids[3], 9_000, 1_000)
	f.setDates(t, ids[4], 5_000, 2_000)

	messages, total, err = f.archive.ProblemSizes(context.Background(), 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []MessageSize{
		{ID: ids[3], Size: size(labels[3])},
		{ID: ids[4], Size: size(labels[4])},
		{ID: ids[2], Size: size(labels[2])},
	}
	if !slices.Equal(messages, want) || total != 3 {
		t.Fatalf("ProblemSizes(3) = %v, %d; want %v, 3", messages, total, want)
	}

	extra := f.importNew(t, "fourth problem")
	f.record(t, extra, ProcessingResult{State: Unreadable, ListDate: time.UnixMilli(1_000).UTC(), Problems: []Problem{{Kind: "malformed_header"}}})
	messages, total, err = f.archive.ProblemSizes(context.Background(), 3)
	if err != nil || len(messages) != 0 || total != 4 {
		t.Fatalf("ProblemSizes(3) of 4 = %v, %d, %v; want only the total, 4", messages, total, err)
	}
}
