package web

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
	"github.com/maltehedderich/mailarkiv/internal/identity"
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
	// action is the zero value for a route whose guard leaves no record.
	action accesslog.Action
	// about is what the path's {id} names. A handler adds what only the body or
	// the result names.
	about subject
	// always runs the handler even if the record can't be saved.
	always bool
}

type subject int

const (
	aboutNothing subject = iota
	aboutMessage
	aboutIMAPSource
	aboutSMTPSource
)

var (
	undecided   = recordRule{}
	notRecorded = recordRule{decided: true}
	// recordedByIdentity is for a route that nobody is signed in to yet.
	// identity saves the record together with the session.
	recordedByIdentity = notRecorded
	// signOutRecorded never keeps someone signed in against their will.
	signOutRecorded = recordRule{decided: true, action: accesslog.SignOut, always: true}
)

func recorded(action accesslog.Action) recordRule {
	return recordRule{decided: true, action: action}
}

func recordedMessage(action accesslog.Action) recordRule {
	return recordRule{decided: true, action: action, about: aboutMessage}
}

func recordedIMAPSource(action accesslog.Action) recordRule {
	return recordRule{decided: true, action: action, about: aboutIMAPSource}
}

func recordedSMTPSource(action accesslog.Action) recordRule {
	return recordRule{decided: true, action: action, about: aboutSMTPSource}
}

type recordKey struct{}

// requestRecord is the request's record, or nil on a server that keeps none.
func requestRecord(r *http.Request) *accesslog.Record {
	record, _ := r.Context().Value(recordKey{}).(*accesslog.Record)
	return record
}

// serveRecorded saves what a signed-in caller asks for, runs the handler, and
// saves how it ended. Without the first save the handler never runs, so nothing
// leaves the archive unrecorded.
func (s *server) serveRecorded(rt route, w http.ResponseWriter, r *http.Request) {
	session := signedInSession(r)
	request := accesslog.Request{Session: session.Key, AccountID: session.Account.ID, Action: rt.record.action}
	if rt.record.about != aboutNothing {
		id, ok := pathID(r)
		if !ok {
			// It names nothing, so there is nothing to record. The handler
			// reads the ID the same way and answers 404.
			rt.handler(s, w, r)
			return
		}
		switch rt.record.about {
		case aboutMessage:
			request.MessageID = id
		case aboutIMAPSource:
			request.IMAPSourceID = id
		case aboutSMTPSource:
			request.SMTPSourceID = id
		}
	}
	record, err := s.accessLog.Records.Begin(r.Context(), request)
	if err != nil {
		if rt.record.always {
			s.logUnrecorded(r, err)
			rt.handler(s, w, r)
			return
		}
		s.refuseUnrecorded(w, r, err)
		return
	}

	answer := &answerWriter{ResponseWriter: w}
	// Deferred, because a handler ends a broken transfer with a panic, which
	// has to go on.
	defer func() {
		panicked := recover()
		outcome := answer.outcome(panicked, r.Context().Err() != nil)
		if err := record.Finish(r.Context(), outcome); err != nil {
			s.logUnrecorded(r, err)
		}
		if panicked != nil {
			panic(panicked)
		}
	}()
	rt.handler(s, answer, r.WithContext(context.WithValue(r.Context(), recordKey{}, record)))
}

// refuseUnrecorded answers a request that has no record of what it's about.
func (s *server) refuseUnrecorded(w http.ResponseWriter, r *http.Request, err error) {
	s.logFailure(r, err)
	writeError(w, http.StatusServiceUnavailable, "access_not_recorded")
}

// recordMessages adds the messages that a body or an export names to the
// request's record. When it returns false, it has answered, and the handler
// must not act on them.
func (s *server) recordMessages(w http.ResponseWriter, r *http.Request, ids []int64) bool {
	record := requestRecord(r)
	if record == nil {
		return true
	}
	if err := record.AddMessages(r.Context(), ids); err != nil {
		s.refuseUnrecorded(w, r, err)
		return false
	}
	return true
}

// logUnrecorded logs that a request went ahead and its record is missing or
// incomplete.
func (s *server) logUnrecorded(r *http.Request, err error) {
	s.logger.LogAttrs(r.Context(), slog.LevelError, "access record not saved",
		slog.String("route", r.Pattern),
		slog.String("error", err.Error()),
	)
}

// recordResult lets add name what the request has just stored. That stands
// whether or not it can be named, so a failure is only logged. The record
// already says who stored something, and when.
func (s *server) recordResult(r *http.Request, add func(context.Context, *accesslog.Record) error) {
	record := requestRecord(r)
	if record == nil {
		return
	}
	if err := add(r.Context(), record); err != nil {
		s.logUnrecorded(r, err)
	}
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

// outcome says how a request ended. panicked is what the handler panicked
// with, or nil, and left is true when the client is gone.
func (a *answerWriter) outcome(panicked any, left bool) accesslog.Outcome {
	switch {
	case panicked == http.ErrAbortHandler, panicked != nil && a.status != 0:
		return accesslog.Cut
	case panicked != nil:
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
	ID         int64  `json:"id"`
	RecordedAt string `json:"recorded_at"`
	Actor      string `json:"actor"`
	// AccountEmail is null unless a person acted.
	AccountEmail *string `json:"account_email"`
	Action       string  `json:"action"`
	Outcome      string  `json:"outcome"`
	// MessageID is null unless the action was about one message.
	MessageID         *int64  `json:"message_id"`
	Messages          int     `json:"messages"`
	AboutAccountEmail *string `json:"about_account_email"`
	// Source is null for an action that was about none.
	Source *recordedSourceJSON `json:"source"`
}

type recordedSourceJSON struct {
	Type string `json:"type"`
	ID   int64  `json:"id"`
	// Name is null when the request named a source that never existed.
	Name    *string `json:"name"`
	Removed bool    `json:"removed"`
}

// accessLogReadable reports whether the caller may read the log right now, or
// answers why not and returns false.
func (s *server) accessLogReadable(w http.ResponseWriter) bool {
	switch s.accessLogState() {
	case "":
		writeError(w, http.StatusNotFound, "not_found")
		return false
	case "closed":
		writeError(w, http.StatusForbidden, "access_log_closed")
		return false
	}
	return true
}

// parseAccessFilter reads which records the query asks for, or answers 400 and
// returns false.
func parseAccessFilter(w http.ResponseWriter, r *http.Request) (accesslog.Filter, bool) {
	var filter accesslog.Filter
	query, valid := r.URL.Query(), true
	read := func(name string, parse func(string) bool) {
		if values, given := query[name]; given && (len(values) != 1 || !parse(values[0])) {
			valid = false
		}
	}
	id := func(into *int64) func(string) bool {
		return func(raw string) (ok bool) {
			*into, ok = positiveID(raw)
			return ok
		}
	}
	instant := func(into *time.Time) func(string) bool {
		return func(raw string) bool {
			var err error
			*into, err = time.Parse(time.RFC3339Nano, raw)
			return err == nil
		}
	}
	read("account_id", id(&filter.AccountID))
	read("message_id", id(&filter.MessageID))
	read("action", func(raw string) bool {
		filter.Action = raw
		return raw != ""
	})
	read("from", instant(&filter.From))
	read("before", instant(&filter.Before))
	if !valid {
		writeError(w, http.StatusBadRequest, "bad_filter")
	}
	return filter, valid
}

// listAccessRecords answers GET /api/access-log?page=N, newest first, with
// account_id, message_id, action, from, and before as optional filters. A page
// past the end has no items and the real total.
func listAccessRecords(s *server, w http.ResponseWriter, r *http.Request) {
	if !s.accessLogReadable(w) {
		return
	}
	page, ok := parsePage(w, r)
	if !ok {
		return
	}
	filter, ok := parseAccessFilter(w, r)
	if !ok {
		return
	}
	listed, err := s.accessLog.Records.List(r.Context(), filter, page)
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	// The newest record is usually this request's own, whose outcome is saved
	// after this answer. Whoever reads the answer knows that it worked.
	if own := requestRecord(r); own != nil {
		for i := range listed.Entries {
			if listed.Entries[i].ID == own.ID() {
				listed.Entries[i].Outcome = accesslog.Done
			}
		}
	}
	accounts, err := s.identity.Accounts(r.Context())
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	items, err := s.encodeAccessRecords(r.Context(), listed.Entries, accounts)
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	people := make([]accountJSON, len(accounts))
	for i, account := range accounts {
		people[i] = accountJSON{ID: account.ID, Email: account.Email}
	}
	writeJSON(w, http.StatusOK, struct {
		Items    []accessRecordJSON `json:"items"`
		Page     int                `json:"page"`
		PageSize int                `json:"page_size"`
		Total    int                `json:"total"`
		// Accounts are all there are, for choosing whose records to show.
		Accounts []accountJSON `json:"accounts"`
	}{items, page, accesslog.PageSize, listed.Total, people})
}

type accountJSON struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
}

// encodeAccessRecords adds the names of the accounts and sources, which the
// records hold only as IDs.
func (s *server) encodeAccessRecords(ctx context.Context, entries []accesslog.Entry, accounts []identity.Account) ([]accessRecordJSON, error) {
	var imapIDs, smtpIDs []int64
	collectID := func(ids *[]int64, id *int64) {
		if id != nil && !slices.Contains(*ids, *id) {
			*ids = append(*ids, *id)
		}
	}
	for _, entry := range entries {
		collectID(&imapIDs, entry.IMAPSourceID)
		collectID(&smtpIDs, entry.SMTPSourceID)
	}
	mailboxes, err := s.collect.SourceLabels(ctx, imapIDs)
	if err != nil {
		return nil, err
	}
	mailServers, err := s.intake.Labels(ctx, smtpIDs)
	if err != nil {
		return nil, err
	}

	address := func(id *int64) *string {
		if id == nil {
			return nil
		}
		var email string
		if i := slices.IndexFunc(accounts, func(a identity.Account) bool { return a.ID == *id }); i >= 0 {
			email = accounts[i].Email
		}
		return &email
	}
	items := make([]accessRecordJSON, len(entries))
	for i, entry := range entries {
		item := accessRecordJSON{
			ID:                entry.ID,
			RecordedAt:        formatTime(entry.At),
			Actor:             string(entry.Actor),
			AccountEmail:      address(entry.AccountID),
			Action:            entry.Action,
			Outcome:           string(entry.Outcome),
			MessageID:         entry.MessageID,
			Messages:          entry.Messages,
			AboutAccountEmail: address(entry.AboutAccountID),
		}
		if id := entry.IMAPSourceID; id != nil {
			item.Source = &recordedSourceJSON{Type: "imap", ID: *id}
			if label, ok := mailboxes[*id]; ok {
				item.Source.Name, item.Source.Removed = &label.Name, label.Removed
			}
		}
		if id := entry.SMTPSourceID; id != nil {
			item.Source = &recordedSourceJSON{Type: "smtp", ID: *id}
			if label, ok := mailServers[*id]; ok {
				item.Source.Name, item.Source.Removed = &label.Name, label.Removed
			}
		}
		items[i] = item
	}
	return items, nil
}
