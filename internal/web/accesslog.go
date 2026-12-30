package web

import (
	"context"
	"net/http"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
)

// AccessLog is where a server records who does what.
type AccessLog struct {
	Records *accesslog.Log
	// Open says whether anyone may read the records right now. It's asked at
	// each session read, so it answers from memory. Recording goes on either way.
	Open func() bool
}

// recordRule is what a route leaves in the access log. The zero value,
// undecided, denies everyone, so a new route can't be forgotten.
type recordRule struct {
	decided bool
	// action is the zero value for a route that leaves no record.
	action accesslog.Action
	// aboutMessage is true when the path's {id} names the message.
	aboutMessage bool
}

var (
	undecided   = recordRule{}
	notRecorded = recordRule{decided: true}
	// notRecordedYet is for an action that docs/adr/0026-access-log-in-the-catalog.md
	// lists as recorded, and that leaves no record so far.
	notRecordedYet = notRecorded
)

func recorded(action accesslog.Action) recordRule {
	return recordRule{decided: true, action: action}
}

func recordedMessage(action accesslog.Action) recordRule {
	return recordRule{decided: true, action: action, aboutMessage: true}
}

type recordKey struct{}

// serveRecorded saves what a signed-in caller asks for, runs the handler, and
// saves how it ended. Without the first save the handler never runs, so nothing
// leaves the archive unrecorded.
func (s *server) serveRecorded(rt route, w http.ResponseWriter, r *http.Request) {
	session := signedInSession(r)
	request := accesslog.Request{Session: session.Key, AccountID: session.Account.ID, Action: rt.record.action}
	if rt.record.aboutMessage {
		id, ok := pathID(r)
		if !ok {
			// It names no message, so there is nothing to record. The handler
			// reads the ID the same way and answers 404.
			rt.handler(s, w, r)
			return
		}
		request.MessageID = id
	}
	record, err := s.accessLog.Records.Begin(r.Context(), request)
	if err != nil {
		s.logFailure(r, err)
		writeError(w, http.StatusServiceUnavailable, "access_not_recorded")
		return
	}

	answer := &answerWriter{ResponseWriter: w}
	returned := false
	// Deferred, because a handler ends a broken transfer with a panic.
	defer func() {
		outcome := answer.outcome(returned, r.Context().Err() != nil)
		if err := record.Finish(r.Context(), outcome); err != nil {
			s.logFailure(r, err)
		}
	}()
	rt.handler(s, answer, r.WithContext(context.WithValue(r.Context(), recordKey{}, record)))
	returned = true
}

// answerWriter remembers the status of the answer.
type answerWriter struct {
	http.ResponseWriter
	// status is 0 until the answer starts.
	status int
}

// Unwrap lets http.ResponseController reach the connection.
func (a *answerWriter) Unwrap() http.ResponseWriter { return a.ResponseWriter }

func (a *answerWriter) WriteHeader(status int) {
	if a.status == 0 {
		a.status = status
	}
	a.ResponseWriter.WriteHeader(status)
}

func (a *answerWriter) Write(p []byte) (int, error) {
	if a.status == 0 {
		a.status = http.StatusOK
	}
	return a.ResponseWriter.Write(p)
}

// outcome says how a request ended. returned is false when the handler
// panicked, and left is true when the client is gone.
func (a *answerWriter) outcome(returned, left bool) accesslog.Outcome {
	switch {
	case !returned && a.status != 0:
		return accesslog.Cut
	case !returned:
		return accesslog.Failed
	case a.status >= 500 && left:
		// The handler gave up because nobody waits for the answer.
		return accesslog.Cut
	case a.status >= 500:
		return accesslog.Failed
	case a.status >= 400:
		return accesslog.Refused
	default:
		return accesslog.Done
	}
}

// accessLogState is what the interface learns about the access log at each
// session read. It's empty on a server without one, and left out there.
func (s *server) accessLogState() string {
	switch {
	case s.accessLog == nil:
		return ""
	case s.accessLog.Open():
		return "open"
	default:
		return "closed"
	}
}

type accessRecordJSON struct {
	ID           int64   `json:"id"`
	RecordedAt   string  `json:"recorded_at"`
	AccountEmail *string `json:"account_email"`
	Action       string  `json:"action"`
	Outcome      string  `json:"outcome"`
	MessageID    *int64  `json:"message_id"`
}

// listAccessRecords answers GET /api/access-log?page=N, newest first. A page
// past the end has no items and the real total.
func listAccessRecords(s *server, w http.ResponseWriter, r *http.Request) {
	switch s.accessLogState() {
	case "":
		writeError(w, http.StatusNotFound, "not_found")
		return
	case "closed":
		writeError(w, http.StatusForbidden, "access_log_closed")
		return
	}
	page, ok := parsePage(w, r)
	if !ok {
		return
	}
	listed, err := s.accessLog.Records.List(r.Context(), page)
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	// The newest record is usually this request's own, whose outcome is saved
	// after this answer. Whoever reads the answer knows that it worked.
	own, _ := r.Context().Value(recordKey{}).(*accesslog.Record)
	items := make([]accessRecordJSON, len(listed.Entries))
	for i, entry := range listed.Entries {
		if own != nil && entry.ID == own.ID() {
			entry.Outcome = accesslog.Done
		}
		items[i] = accessRecordJSON{
			ID:           entry.ID,
			RecordedAt:   formatTime(entry.At),
			AccountEmail: entry.AccountEmail,
			Action:       entry.Action,
			Outcome:      string(entry.Outcome),
			MessageID:    entry.MessageID,
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Items    []accessRecordJSON `json:"items"`
		Page     int                `json:"page"`
		PageSize int                `json:"page_size"`
		Total    int                `json:"total"`
	}{items, page, accesslog.PageSize, listed.Total})
}
