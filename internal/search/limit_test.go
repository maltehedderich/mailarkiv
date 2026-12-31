package search

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
)

func TestSearchCallLimit(t *testing.T) {
	t.Run("a search that hangs passes the call limit", func(t *testing.T) {
		// TestCallLimitValues holds the 12 s a search call gets.
		const limit = 200 * time.Millisecond
		f := searchingWithFake(t, "search_hang", limit)
		started := time.Now()
		// The program never answers, so this returns only once the limit passes.
		_, err := f.module.Search(context.Background(), Query{Words: "wochenplan", Page: 1})
		took := time.Since(started)
		if !errors.Is(err, ErrDidNotAnswer) {
			t.Fatalf("search gave %v, want ErrDidNotAnswer", err)
		}
		if took < limit {
			t.Errorf("search gave up after %s, before the %s limit", took, limit)
		}
		events := f.failures(opstatus.SearchProcessDidNotAnswer)
		if len(events) != 1 || events[0].Detail == nil || events[0].Detail.Operation != opstatus.OperationSearch {
			t.Errorf("events %+v, want one with operation search", events)
		}
	})

	t.Run("a search stopped at its deadline took too long", func(t *testing.T) {
		f := searchingWithFake(t, "search_timeout", 0)
		_, err := f.module.Search(context.Background(), Query{Words: "wochenplan", Page: 1})
		if !errors.Is(err, ErrTookTooLong) {
			t.Fatalf("search gave %v, want ErrTookTooLong", err)
		}
		if _, err := f.matching(Query{Words: "wochenplan"}, 3); !errors.Is(err, ErrTookTooLong) {
			t.Fatalf("matching gave %v, want ErrTookTooLong", err)
		}
		if events := f.failures(opstatus.SearchProcessDidNotAnswer); len(events) != 0 {
			t.Errorf("events %+v, want none", events)
		}
	})
}

// searchingWithFake runs the fake search program in mode with one message
// indexed. A searchLimit above zero replaces the time a search call waits for
// its answer.
func searchingWithFake(t *testing.T, mode string, searchLimit time.Duration) *fixture {
	t.Helper()
	f := newFixture(t, "")
	f.module.command = fakeSearchCommand(mode)
	if searchLimit > 0 {
		f.module.callLimit = func(op opstatus.Operation) time.Duration {
			if op == opstatus.OperationSearch {
				return searchLimit
			}
			return callLimit(op)
		}
	}
	f.importFixture("plain-text.eml")
	f.runProcessing()
	f.waitForProcessed(1)
	f.runSearch()
	f.waitForIndexing(IndexingUpToDate)
	return f
}
