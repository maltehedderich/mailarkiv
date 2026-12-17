package search

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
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
	epoch, err := m.config.Archive.SearchEpoch(ctx)
	if err != nil {
		return Matching{}, err
	}
	if epoch < 0 {
		return Matching{}, ErrDeleting
	}
	s, err := m.openSession(ctx)
	if err != nil {
		return Matching{}, err
	}
	s.searching.RLock()
	written := sync.OnceFunc(s.searching.RUnlock)
	defer written()
	generationID := s.search()
	if generationID == 0 {
		return Matching{}, &UnavailableError{Cause: opstatus.IndexNeedsRebuild}
	}
	var answer searchAnswer
	err = s.client.callSent(ctx, opstatus.OperationSearch, func(id int64) any {
		return searchRequest{
			ID: id, Op: "search", Generation: generationID,
			Words: q.Words, From: q.From, To: q.To, Subject: q.Subject, Attachment: q.Attachment,
			ListDateFrom: unixMilli(q.ListDateFrom), ListDateBefore: unixMilli(q.ListDateBefore),
			HasAttachments: q.HasAttachments,
			Offset:         0, Limit: limit,
			DeadlineMS: searchDeadline.Milliseconds(),
		}
	}, &answer, written)
	switch {
	case err == nil:
	case isAnswer(err, "timed_out"):
		return Matching{}, ErrTookTooLong
	case errors.Is(err, errStopped):
		return Matching{}, &UnavailableError{Cause: opstatus.SearchProcessStopped}
	default:
		return Matching{}, fmt.Errorf("search for every match: %w", err)
	}

	current, err := m.config.Archive.SearchEpoch(ctx)
	if err != nil {
		return Matching{}, err
	}
	if current != epoch {
		return Matching{}, ErrDeleting
	}
	if answer.NoTerms {
		return Matching{FullList: true}, nil
	}
	if answer.Total > limit {
		return Matching{}, &TooManyError{Total: answer.Total}
	}
	notIncluded, err := m.notIncluded(ctx, generationID)
	if err != nil {
		return Matching{}, err
	}
	return Matching{IDs: answer.IDs, Total: answer.Total, NotIncluded: notIncluded}, nil
}
