package search

import (
	"context"
	"fmt"
)

// Matching is every message a search finds, for Select all.
type Matching struct {
	// IDs are the matches in list order. They are empty when FullList is
	// true.
	IDs   []int64
	Total int
	// NotIncluded counts the messages the index doesn't hold yet.
	NotIncluded int
	// FullList means the query has nothing to search for, so every message
	// matches and the archive, not the index, has the answer.
	FullList bool
}

// TooManyError means a search found more messages than Select all takes.
type TooManyError struct {
	Total int
}

func (e *TooManyError) Error() string {
	return fmt.Sprintf("a search found %d messages, more than Select all takes", e.Total)
}

// MatchingIDs returns up to limit messages that match q, from one answer of
// the search process. It ignores q.Page. Past limit, it returns a
// *TooManyError with the total, which the process counts exactly.
func (m *Module) MatchingIDs(ctx context.Context, q Query, limit int) (Matching, error) {
	run, err := m.runSearch(ctx, q, 0, limit)
	if err != nil {
		return Matching{}, err
	}
	var result Matching
	if run.answer.NoTerms {
		result = Matching{FullList: true}
	} else if run.answer.Total <= limit {
		notIncluded, err := m.notIncluded(ctx, run.generationID)
		if err != nil {
			return Matching{}, err
		}
		result = Matching{IDs: run.answer.IDs, Total: run.answer.Total, NotIncluded: notIncluded}
	}
	if err := m.checkSearchEpoch(ctx, run.epoch); err != nil {
		return Matching{}, err
	}
	if !run.answer.NoTerms && run.answer.Total > limit {
		return Matching{}, &TooManyError{Total: run.answer.Total}
	}
	return result, nil
}
