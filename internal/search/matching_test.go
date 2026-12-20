package search

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// importDated imports a message about "Abgleich" whose Date header is date,
// so the list's order is the dates' and not the import order.
func (f *fixture) importDated(n int, date string) int64 {
	f.t.Helper()
	return f.importBytes(fmt.Appendf(nil, "From: anna@example.test\r\nTo: bernd@example.test\r\n"+
		"Subject: Abgleich %d\r\nDate: %s\r\nMessage-ID: <abgleich%d@example.test>\r\n\r\nabgleich\r\n", n, date, n))
}

// matching asks for the messages that match q, up to limit.
func (f *fixture) matching(q Query, limit int) (Matching, error) {
	return f.module.MatchingIDs(context.Background(), q, limit)
}

// Select all on a search takes every match from one answer: up to the limit
// in list order, or only the total past it.
func TestMatchingIDs(t *testing.T) {
	f := newFixture(t, testutil.SearchBinary(t))
	early := f.importDated(1, "Mon, 02 Nov 2026 08:00:00 +0000")
	late := f.importDated(2, "Wed, 04 Nov 2026 08:00:00 +0000")
	middle := f.importDated(3, "Tue, 03 Nov 2026 08:00:00 +0000")
	f.importNote(1)
	f.runProcessing()
	f.waitForProcessed(4)
	f.runSearch()
	f.waitForIndexing(IndexingUpToDate)

	got, err := f.matching(Query{Words: "abgleich"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{late, middle, early}; !slices.Equal(got.IDs, want) || got.Total != 3 ||
		got.NotIncluded != 0 || got.FullList {
		t.Fatalf("matching = %+v, want IDs %v, total 3, none left out, not the full list", got, want)
	}

	// Filters narrow it as they narrow a search.
	before := time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)
	got, err = f.matching(Query{Subject: "abgleich", ListDateBefore: &before}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{middle, early}; !slices.Equal(got.IDs, want) || got.Total != 2 {
		t.Fatalf("matching with filters = %+v, want IDs %v, total 2", got, want)
	}

	// Words with no letters or digits, and no filter, are the whole list,
	// which the archive reads.
	got, err = f.matching(Query{Words: " -- "}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if !got.FullList || len(got.IDs) != 0 {
		t.Fatalf("matching -- = %+v, want the full list and no IDs", got)
	}

	f.importDated(4, "Thu, 05 Nov 2026 08:00:00 +0000")
	f.waitFor("the fourth match in the index", func() bool { return f.search("abgleich").Total == 4 })
	_, err = f.matching(Query{Words: "abgleich"}, 3)
	tooMany, ok := errors.AsType[*TooManyError](err)
	if !ok || tooMany.Total != 4 {
		t.Fatalf("matching 4 with a limit of 3 = %v, want *TooManyError with the total 4", err)
	}
}

// A message archived after the index last caught up isn't in the answer. It
// counts as not included, as it does in a search.
func TestMatchingIDsLeaveOutWhatIsNotIncluded(t *testing.T) {
	f := newFixture(t, testutil.SearchBinary(t))
	first := f.importDated(1, "Mon, 02 Nov 2026 08:00:00 +0000")
	ctx, stopProcessing := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.processor.Run(ctx)
	}()
	f.waitForProcessed(1)
	stopProcessing()
	<-done
	f.runSearch()
	f.waitForIndexing(IndexingUpToDate)

	f.importDated(2, "Tue, 03 Nov 2026 08:00:00 +0000")
	got, err := f.matching(Query{Words: "abgleich"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.IDs, []int64{first}) || got.Total != 1 || got.NotIncluded != 1 {
		t.Fatalf("matching = %+v, want only %d, total 1, 1 not included", got, first)
	}
}

// Without a search process, Select all fails as a search does.
func TestMatchingIDsWithoutSearch(t *testing.T) {
	f := newFixture(t, testutil.SearchBinary(t))

	_, err := f.matching(Query{Words: "abgleich"}, 3)
	unavailable, ok := errors.AsType[*UnavailableError](err)
	if !ok {
		t.Fatalf("matching = %v, want *UnavailableError", err)
	}
	_, searchErr := f.module.Search(context.Background(), Query{Words: "abgleich", Page: 1})
	if want, ok := errors.AsType[*UnavailableError](searchErr); !ok || unavailable.Cause != want.Cause {
		t.Fatalf("matching gave cause %s, search %v; want the same", unavailable.Cause, searchErr)
	}
}

// The search process's deadline stops Select all as it stops a search.
func TestMatchingIDsThatTakeTooLong(t *testing.T) {
	f := searchingWithFake(t, "search_timeout", 0)

	if _, err := f.matching(Query{Words: "wochenplan"}, 3); !errors.Is(err, ErrTookTooLong) {
		t.Fatalf("matching = %v, want ErrTookTooLong", err)
	}
}
