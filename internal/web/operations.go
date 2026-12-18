package web

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"net/http"
	"regexp"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/export"
)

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
		start := func() error {
			return s.archive.StartOperation(r.Context(), req.ID, signedInSession(r).Account.ID, action, ids)
		}
		var err error
		if action == archive.Delete {
			err = s.exports.WithoutExport(ids, start)
		} else {
			err = start()
		}
		if stale, ok := errors.AsType[*archive.UnknownMessagesError](err); ok {
			writeJSON(w, http.StatusConflict, struct {
				Error string  `json:"error"`
				IDs   []int64 `json:"removed_ids"`
			}{"stale_selection", stale.IDs})
			return
		}
		if errors.Is(err, archive.ErrBusy) {
			writeError(w, http.StatusConflict, "selection_busy")
			return
		}
		if err != nil {
			s.writeInternalError(w, r, err)
			return
		}
		s.writeOperation(w, r, req.ID, http.StatusAccepted)
	}
}

func readOperation(s *server, w http.ResponseWriter, r *http.Request) {
	s.writeOperation(w, r, r.PathValue("id"), http.StatusOK)
}

func (s *server) writeOperation(w http.ResponseWriter, r *http.Request, id string, status int) {
	op, err := s.archive.Operation(r.Context(), id, signedInSession(r).Account.ID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "unknown_operation")
		return
	}
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	writeJSON(w, status, op)
}
