package web

import (
	"crypto/rand"
	"errors"
	"net/http"
	"regexp"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/export"
)

type operationJSON struct {
	ID        string  `json:"id"`
	Action    string  `json:"action"`
	Total     int     `json:"total"`
	Done      int     `json:"done"`
	Remaining int     `json:"remaining"`
	Original  int     `json:"original"`
	Worker    int     `json:"worker"`
	Removed   []int64 `json:"removed_ids"`
}

var requestKey = regexp.MustCompile("^[a-zA-Z0-9_-]{20,64}$")

func startOperation(action archive.Action) func(*server, http.ResponseWriter, *http.Request) {
	return func(s *server, w http.ResponseWriter, r *http.Request) {
		req, ok := decodeBody[struct {
			exportRequest
			ID string `json:"request_id"`
		}](w, r, export.MaxBody)
		if !ok {
			return
		}
		ids, code := parseMessageIDs(req.MessageIDs)
		if code != "" {
			writeError(w, http.StatusBadRequest, code)
			return
		}
		if req.ID == "" {
			req.ID = rand.Text()
		} else if !requestKey.MatchString(req.ID) {
			writeError(w, http.StatusBadRequest, "bad_request_id")
			return
		}
		if !s.recordMessages(w, r, ids) {
			return
		}
		start := func() error {
			return s.archive.StartOperation(r.Context(), req.ID, signedInSession(r).Account.ID, action, ids)
		}
		var err error
		if action == archive.Delete {
			err = s.exports.WithoutExport(ids, start)
		} else {
			err = start()
		}
		if err != nil {
			if !writeOperationConflict(w, err) {
				s.writeInternalError(w, r, err)
			}
			return
		}
		s.writeOperation(w, r, req.ID, http.StatusAccepted)
	}
}

// deleteBodyLimit fits the request key with room for JSON whitespace.
const deleteBodyLimit = 1 << 10

// deleteMessage answers POST /api/messages/{id}/delete. The path names the
// only target, and the browser's request key is required, so a lost answer
// can be followed by that key.
func deleteMessage(s *server, w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		writeInvalidFields(w, []string{})
		return
	}
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	req, ok := decodeBody[struct {
		ID string `json:"request_id"`
	}](w, r, deleteBodyLimit)
	if !ok {
		return
	}
	if !requestKey.MatchString(req.ID) {
		writeError(w, http.StatusBadRequest, "bad_request_id")
		return
	}
	err := s.exports.WithoutExport([]int64{id}, func() error {
		return s.archive.DeleteMessage(r.Context(), req.ID, signedInSession(r).Account.ID, id)
	})
	if err != nil {
		if writeOperationConflict(w, err) {
			return
		}
		// Only a proven rollback is a refusal. Anything else may have committed,
		// so the browser follows the key.
		if errors.Is(err, archive.ErrRolledBack) {
			s.logFailure(r, err)
			writeError(w, http.StatusInternalServerError, "catalog_write_failed")
			return
		}
		s.writeInternalError(w, r, err)
		return
	}
	s.writeOperation(w, r, req.ID, http.StatusAccepted)
}

func writeOperationConflict(w http.ResponseWriter, err error) bool {
	if stale, ok := errors.AsType[*archive.UnknownMessagesError](err); ok {
		writeStale(w, stale.IDs)
		return true
	}
	if errors.Is(err, archive.ErrBusy) {
		writeError(w, http.StatusConflict, "selection_busy")
		return true
	}
	return false
}

func writeStale(w http.ResponseWriter, ids []int64) {
	writeJSON(w, http.StatusConflict, struct {
		Error string  `json:"error"`
		IDs   []int64 `json:"removed_ids"`
	}{"stale_selection", ids})
}

func readOperation(s *server, w http.ResponseWriter, r *http.Request) {
	s.writeOperation(w, r, r.PathValue("id"), http.StatusOK)
}

func (s *server) writeOperation(w http.ResponseWriter, r *http.Request, id string, status int) {
	op, err := s.archive.Operation(r.Context(), id, signedInSession(r).Account.ID)
	if errors.Is(err, archive.ErrNotFound) {
		writeError(w, http.StatusNotFound, "unknown_operation")
		return
	}
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	writeJSON(w, status, operationJSON{
		ID:        op.ID,
		Action:    string(op.Action),
		Total:     op.Total,
		Done:      op.Done,
		Remaining: op.Remaining,
		Original:  op.Original,
		Worker:    op.Worker,
		Removed:   op.Removed,
	})
}
