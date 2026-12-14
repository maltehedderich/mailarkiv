package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/search"
)

// sizeJSON is one message Select all takes.
type sizeJSON struct {
	ID   int64 `json:"id"`
	Size int64 `json:"size"`
}

func encodeSizes(messages []archive.MessageSize) []sizeJSON {
	encoded := make([]sizeJSON, len(messages))
	for i, message := range messages {
		encoded[i] = sizeJSON(message)
	}
	return encoded
}

// listMessageIDs answers GET /api/messages/ids: every message's ID and size,
// for Select all on the full list.
func listMessageIDs(s *server, w http.ResponseWriter, r *http.Request) {
	s.writeSizes(w, r, s.archive.ListSizes)
}

// listProcessingProblemIDs answers GET /api/processing-problems/ids: the ID
// and size of every message processed with problems or that couldn't be read,
// for Select all on Processing problems.
func listProcessingProblemIDs(s *server, w http.ResponseWriter, r *http.Request) {
	s.writeSizes(w, r, s.archive.ProblemSizes)
}

func (s *server) writeSizes(w http.ResponseWriter, r *http.Request, read func(context.Context, int) ([]archive.MessageSize, int, error)) {
	messages, ok := s.readSizes(w, r, read)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Messages []sizeJSON `json:"messages"`
	}{messages})
}

// readSizes reads the ID and size of every message from read, or answers
// too_many_messages when there are more than Select all takes.
func (s *server) readSizes(w http.ResponseWriter, r *http.Request, read func(context.Context, int) ([]archive.MessageSize, int, error)) ([]sizeJSON, bool) {
	messages, total, err := read(r.Context(), s.selectLimit)
	if err != nil {
		s.writeInternalError(w, r, err)
		return nil, false
	}
	if total > s.selectLimit {
		writeTooMany(w, "too_many_messages", total)
		return nil, false
	}
	return encodeSizes(messages), true
}

// selectSearchResults answers POST /api/search/ids: the ID and size of every
// message a search finds, for Select all. The body is POST /api/search's
// without its page. The words and filters travel only in the body, and
// neither they nor the body are logged.
func selectSearchResults(s *server, w http.ResponseWriter, r *http.Request) {
	fields, ok := decodeBody[searchFields](w, r, maxSearchBody)
	if !ok {
		return
	}
	query, invalid := fields.parse()
	if len(invalid) > 0 {
		writeInvalidFields(w, invalid)
		return
	}

	matching, err := s.search.MatchingIDs(r.Context(), query, s.selectLimit)
	if tooMany, ok := errors.AsType[*search.TooManyError](err); ok {
		writeTooMany(w, "too_many_results", tooMany.Total)
		return
	}
	if err != nil {
		s.writeSearchError(w, r, err)
		return
	}
	var messages []sizeJSON
	if matching.FullList {
		if messages, ok = s.readSizes(w, r, s.archive.ListSizes); !ok {
			return
		}
	} else {
		sizes, err := s.archive.Sizes(r.Context(), matching.IDs)
		if err != nil {
			s.writeInternalError(w, r, err)
			return
		}
		messages = encodeSizes(sizes)
	}
	writeJSON(w, http.StatusOK, struct {
		Messages    []sizeJSON `json:"messages"`
		NotIncluded int        `json:"not_included"`
		FullList    bool       `json:"full_list"`
	}{messages, matching.NotIncluded, matching.FullList})
}

func writeTooMany(w http.ResponseWriter, code string, total int) {
	writeJSON(w, http.StatusConflict, struct {
		Error string `json:"error"`
		Total int    `json:"total"`
	}{code, total})
}
