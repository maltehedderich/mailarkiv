package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
	"github.com/maltehedderich/mailarkiv/internal/collect"
)

// maxSourceBody is the largest source request body read.
const maxSourceBody = 1 << 20

// signInWriteDeadline covers a request that signs in to a mail server, which
// collect lets take up to 120 seconds, plus time to answer.
const signInWriteDeadline = 130 * time.Second

// imapSourceRequest holds each field undecoded, so a field of the wrong type
// breaks only its own rule.
type imapSourceRequest struct {
	Name           json.RawMessage `json:"name"`
	Host           json.RawMessage `json:"host"`
	Port           json.RawMessage `json:"port"`
	Security       json.RawMessage `json:"security"`
	UserName       json.RawMessage `json:"user_name"`
	Password       json.RawMessage `json:"password"`
	Folders        json.RawMessage `json:"folders"`
	JournalMailbox json.RawMessage `json:"journal_mailbox"`
}

// checkRequest is the body of POST /api/sources/check.
type checkRequest struct {
	Host     json.RawMessage `json:"host"`
	Port     json.RawMessage `json:"port"`
	Security json.RawMessage `json:"security"`
	UserName json.RawMessage `json:"user_name"`
	Password json.RawMessage `json:"password"`
}

// changeRequest is the body of POST /api/sources/{id}/check.
type changeRequest struct {
	Port     json.RawMessage `json:"port"`
	Security json.RawMessage `json:"security"`
	Password json.RawMessage `json:"password"`
}

// addIMAPSource answers POST /api/sources. It signs in before saving, so a
// source is saved only if its mailbox accepts the password.
func addIMAPSource(s *server, w http.ResponseWriter, r *http.Request) {
	request, ok := decodeBody[imapSourceRequest](w, r, maxSourceBody)
	if !ok {
		return
	}
	journal, ok := decodeJournalSetting(w, "journal_mailbox", request.JournalMailbox)
	if !ok || !s.setWriteDeadline(w, r, signInWriteDeadline) {
		return
	}
	source, err := s.collect.Add(r.Context(), collect.SourceInput{
		Name:           decodeField[string](request.Name),
		Host:           decodeField[string](request.Host),
		Port:           decodeField[int64](request.Port),
		Security:       decodeField[string](request.Security),
		UserName:       decodeField[string](request.UserName),
		Password:       decodeField[string](request.Password),
		Folders:        decodeField[[]string](request.Folders),
		JournalMailbox: journal != nil && *journal,
	})
	if err != nil {
		s.writeIMAPSourceError(w, r, err)
		return
	}
	s.recordResult(r, func(ctx context.Context, record *accesslog.Record) error {
		return record.SetIMAPSource(ctx, source.ID)
	})
	writeJSON(w, http.StatusCreated, newIMAPSourceJSON(source))
}

// checkMailbox answers POST /api/sources/check: it signs in with new details
// and lists the server's folders.
func checkMailbox(s *server, w http.ResponseWriter, r *http.Request) {
	request, ok := decodeBody[checkRequest](w, r, maxSourceBody)
	if !ok || !s.setWriteDeadline(w, r, signInWriteDeadline) {
		return
	}
	folders, err := s.collect.Check(r.Context(), collect.CheckInput{
		Host:     decodeField[string](request.Host),
		Port:     decodeField[int64](request.Port),
		Security: decodeField[string](request.Security),
		UserName: decodeField[string](request.UserName),
		Password: decodeField[string](request.Password),
	})
	if err != nil {
		s.writeIMAPSourceError(w, r, err)
		return
	}
	writeServerFolders(w, folders)
}

// checkIMAPSource answers POST /api/sources/{id}/check: it signs in with
// the stored details, or the ones the request changes, and lists folders.
func checkIMAPSource(s *server, w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	request, ok := decodeBody[changeRequest](w, r, maxSourceBody)
	if !ok || !s.setWriteDeadline(w, r, signInWriteDeadline) {
		return
	}
	folders, err := s.collect.CheckSource(r.Context(), id, collect.MailboxChange{
		Port:     optional[int64](request.Port),
		Security: optional[string](request.Security),
		Password: optionalPassword(request.Password),
	})
	if err != nil {
		s.writeIMAPSourceError(w, r, err)
		return
	}
	writeServerFolders(w, folders)
}

// editIMAPSource answers PATCH /api/sources/{id}. A change of port, security,
// or password signs in first, so it has the sign-in limits.
func editIMAPSource(s *server, w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	request, ok := decodeBody[imapSourceRequest](w, r, maxSourceBody)
	if !ok {
		return
	}
	journal, ok := decodeJournalSetting(w, "journal_mailbox", request.JournalMailbox)
	if !ok || !s.setWriteDeadline(w, r, signInWriteDeadline) {
		return
	}
	source, err := s.collect.Edit(r.Context(), id, collect.EditInput{
		Name:     optional[string](request.Name),
		Host:     optional[string](request.Host),
		UserName: optional[string](request.UserName),
		MailboxChange: collect.MailboxChange{
			Port:     optional[int64](request.Port),
			Security: optional[string](request.Security),
			Password: optionalPassword(request.Password),
		},
		Folders:        optional[[]string](request.Folders),
		JournalMailbox: journal,
	})
	if err != nil {
		s.writeIMAPSourceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newIMAPSourceDetailJSON(source))
}

// pauseIMAPSource, resumeIMAPSource, and syncIMAPSource answer
// POST /api/sources/{id}/pause, /resume, and /sync. They take no body.
func pauseIMAPSource(s *server, w http.ResponseWriter, r *http.Request) {
	s.act(w, r, s.collect.Pause)
}

func resumeIMAPSource(s *server, w http.ResponseWriter, r *http.Request) {
	s.act(w, r, s.collect.Resume)
}

func syncIMAPSource(s *server, w http.ResponseWriter, r *http.Request) {
	s.act(w, r, s.collect.SyncNow)
}

// act runs an action on the source the path names and answers its list
// entry.
func (s *server) act(w http.ResponseWriter, r *http.Request, action func(context.Context, int64) (collect.Source, error)) {
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	source, err := action(r.Context(), id)
	if err != nil {
		s.writeIMAPSourceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newIMAPSourceJSON(source))
}

// removeIMAPSource answers DELETE /api/sources/{id}.
func removeIMAPSource(s *server, w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	if err := s.collect.Remove(r.Context(), id); err != nil {
		s.writeIMAPSourceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeIMAPSourceError answers an error from an action on a mailbox.
func (s *server) writeIMAPSourceError(w http.ResponseWriter, r *http.Request, err error) {
	if invalid, ok := errors.AsType[*collect.InvalidFieldsError](err); ok {
		writeInvalidFields(w, invalid.Fields)
		return
	}
	if checkFailed, ok := errors.AsType[*collect.CheckFailedError](err); ok {
		writeCheckFailed(w, checkFailed)
		return
	}
	if exists, ok := errors.AsType[*collect.SourceExistsError](err); ok {
		writeJSON(w, http.StatusConflict, struct {
			Error    string `json:"error"`
			SourceID int64  `json:"source_id"`
		}{"source_exists", exists.ID})
		return
	}
	if other, ok := errors.AsType[*collect.OtherAccountError](err); ok {
		writeJSON(w, http.StatusUnprocessableEntity, struct {
			Error    string `json:"error"`
			UserName string `json:"user_name"`
		}{"other_account", other.UserName})
		return
	}
	switch {
	case errors.Is(err, collect.ErrNoOAuthClient):
		writeError(w, http.StatusConflict, "no_oauth_client")
	case errors.Is(err, collect.ErrOAuthSignInOver):
		writeError(w, http.StatusConflict, "sign_in_over")
	case errors.Is(err, collect.ErrNoMailAccess):
		writeError(w, http.StatusUnprocessableEntity, "no_mail_access")
	case errors.Is(err, collect.ErrNoKey):
		writeError(w, http.StatusConflict, "no_key")
	case errors.Is(err, collect.ErrAlreadySyncing):
		writeError(w, http.StatusConflict, "already_syncing")
	case errors.Is(err, collect.ErrPaused):
		writeError(w, http.StatusConflict, "paused")
	case errors.Is(err, collect.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	default:
		s.writeInternalError(w, r, err)
	}
}

// serverFolderJSON is a folder the mail server lists.
type serverFolderJSON struct {
	Name     string `json:"name"`
	Messages *int   `json:"messages"`
	AllMail  bool   `json:"all_mail,omitempty"`
	Trash    bool   `json:"trash,omitempty"`
	Spam     bool   `json:"spam,omitempty"`
	Shared   bool   `json:"shared,omitempty"`
}

func newServerFoldersJSON(folders []collect.ServerFolder) []serverFolderJSON {
	entries := make([]serverFolderJSON, len(folders))
	for i, folder := range folders {
		entries[i] = serverFolderJSON(folder)
	}
	return entries
}

func writeServerFolders(w http.ResponseWriter, folders []collect.ServerFolder) {
	writeJSON(w, http.StatusOK, struct {
		Folders []serverFolderJSON `json:"folders"`
	}{newServerFoldersJSON(folders)})
}

// decodeBody reads one JSON object of known fields, at most limit bytes
// long. Otherwise it answers 400 naming no field.
func decodeBody[T any](w http.ResponseWriter, r *http.Request, limit int64) (T, bool) {
	// Past the limit, MaxBytesReader closes the connection, which only the
	// server's own writer can do. The answer still goes to w.
	own := w
	if answer, ok := w.(*answerWriter); ok {
		own = answer.ResponseWriter
	}
	decoder := json.NewDecoder(http.MaxBytesReader(own, r.Body, limit))
	decoder.DisallowUnknownFields()
	var request, zero T
	if err := decoder.Decode(&request); err != nil {
		writeInvalidFields(w, []string{})
		return zero, false
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		writeInvalidFields(w, []string{})
		return zero, false
	}
	return request, true
}

// decodeField decodes one field, or returns the zero value, which breaks
// every input rule, when the field is missing, of the wrong type, or not
// UTF-8. The JSON decoder would replace bytes that aren't UTF-8, so they are
// checked first.
func decodeField[T any](raw json.RawMessage) T {
	var value T
	if raw == nil || !utf8.Valid(raw) || json.Unmarshal(raw, &value) != nil {
		var zero T
		return zero
	}
	return value
}

// optional decodes a field the request may leave out, which is nil then. A
// field of the wrong type, or that isn't UTF-8, becomes the zero value,
// which breaks every input rule.
func optional[T any](raw json.RawMessage) *T {
	if raw == nil {
		return nil
	}
	value := decodeField[T](raw)
	return &value
}

// optionalPassword is optional for a password, where an empty string keeps
// the stored one. A value that isn't a UTF-8 string becomes one that isn't
// valid UTF-8, so it still breaks the password rule.
func optionalPassword(raw json.RawMessage) *string {
	if raw == nil {
		return nil
	}
	var password string
	if !utf8.Valid(raw) || json.Unmarshal(raw, &password) != nil {
		broken := "\xff"
		return &broken
	}
	return &password
}

// decodeJournalSetting decodes whether a source gets journal reports, which
// is nil when the request leaves it out. false, the zero value, is a real
// choice, so the input rules can't refuse a value of the wrong type. Anything
// but true or false therefore answers 400 here, naming only this field.
func decodeJournalSetting(w http.ResponseWriter, field string, raw json.RawMessage) (*bool, bool) {
	var journal bool
	switch string(raw) {
	case "":
		return nil, true
	case "true":
		journal = true
	case "false":
	default:
		writeInvalidFields(w, []string{field})
		return nil, false
	}
	return &journal, true
}

func writeInvalidFields(w http.ResponseWriter, fields []string) {
	writeJSON(w, http.StatusBadRequest, struct {
		Error  string   `json:"error"`
		Fields []string `json:"fields"`
	}{"invalid_fields", fields})
}

// writeCheckFailed answers a sign-in that failed. The reply is what the
// server sent, so the administrator can tell why.
func writeCheckFailed(w http.ResponseWriter, failed *collect.CheckFailedError) {
	writeJSON(w, http.StatusUnprocessableEntity, struct {
		Error    string `json:"error"`
		Category string `json:"category"`
		Reply    string `json:"reply,omitempty"`
	}{"check_failed", failed.Category.String(), failed.Reply})
}

// listSources answers GET /api/sources with both kinds, by name, then type,
// then ID. The two kinds have separate IDs.
func listSources(s *server, w http.ResponseWriter, r *http.Request) {
	sources, err := s.collect.List(r.Context())
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	smtpSources, err := s.intake.Sources(r.Context())
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	collection := "available"
	if !s.collect.HasKey() {
		collection = "no_key"
	}
	// Each module returns its sources by name, then ID. The sort is stable,
	// and imap comes before smtp.
	type listed struct {
		name  string
		entry any
	}
	all := make([]listed, 0, len(sources)+len(smtpSources))
	for _, source := range sources {
		all = append(all, listed{source.Name, newIMAPSourceJSON(source)})
	}
	for _, source := range smtpSources {
		all = append(all, listed{source.Name, newSMTPSourceJSON(source)})
	}
	slices.SortStableFunc(all, func(a, b listed) int { return strings.Compare(a.name, b.name) })
	entries := make([]any, len(all))
	for i, source := range all {
		entries[i] = source.entry
	}
	writeJSON(w, http.StatusOK, struct {
		Collection string `json:"collection"`
		Intake     string `json:"intake"`
		Sources    []any  `json:"sources"`
	}{collection, s.intakeState(), entries})
}

// intakeState says whether mail servers can deliver over SMTP.
func (s *server) intakeState() string {
	if s.intake.Listening() {
		return "listening"
	}
	return "off"
}

// readIMAPSource answers GET /api/sources/{id}, with each folder's state and
// the messages that need attention.
func readIMAPSource(s *server, w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	source, err := s.collect.Detail(r.Context(), id)
	if err != nil {
		s.writeIMAPSourceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newIMAPSourceDetailJSON(source))
}

// newIMAPSourceDetailJSON writes a mailbox's page.
func newIMAPSourceDetailJSON(source collect.SourceDetail) imapSourceDetailJSON {
	folders := make([]folderJSON, len(source.Folders))
	for i, folder := range source.Folders {
		folders[i] = folderJSON{
			Name:             folder.Name,
			UnavailableSince: optionalTime(folder.UnavailableSince),
			RenumberedAt:     optionalTime(folder.RenumberedAt),
		}
	}
	entry := newIMAPSourceJSON(source.Source)
	entry.Folders = folders
	return imapSourceDetailJSON{
		imapSourceJSON: entry,
		Messages: messagesJSON{
			WaitingForRetry: newProblemListJSON(source.Messages.WaitingForRetry),
			NotArchived:     newProblemListJSON(source.Messages.NotArchived),
		},
	}
}

func newProblemListJSON(list collect.ProblemList) problemListJSON {
	items := make([]problemMessageJSON, len(list.Items))
	for i, item := range list.Items {
		items[i] = problemMessageJSON{
			Folder:     item.Folder,
			Size:       item.Size,
			ReceivedAt: optionalTime(item.ReceivedAt),
			RecordedAt: formatTime(item.RecordedAt),
			Category:   item.Category.String(),
		}
	}
	return problemListJSON{Total: list.Total, Items: items}
}

// imapSourceJSON is a mailbox's list entry.
type imapSourceJSON struct {
	Type           string           `json:"type"`
	ID             int64            `json:"id"`
	Name           string           `json:"name"`
	Host           string           `json:"host"`
	Port           int              `json:"port"`
	Security       string           `json:"security"`
	UserName       string           `json:"user_name"`
	SignIn         string           `json:"sign_in"`
	State          string           `json:"state"`
	Folders        any              `json:"folders"`
	JournalMailbox bool             `json:"journal_mailbox"`
	Progress       *progressJSON    `json:"progress"`
	LastSuccess    *successJSON     `json:"last_success"`
	Collected      int              `json:"collected"`
	NextSyncAt     *string          `json:"next_sync_at"`
	PausedAt       *string          `json:"paused_at"`
	Failure        *syncFailureJSON `json:"failure"`
	Problems       problemsJSON     `json:"problems"`
}

type imapSourceDetailJSON struct {
	imapSourceJSON
	Messages messagesJSON `json:"messages"`
}

type syncFailureJSON struct {
	Category       string  `json:"category"`
	Since          string  `json:"since"`
	FailedAttempts *int    `json:"failed_attempts"`
	LastAt         *string `json:"last_at"`
	Reply          *string `json:"reply"`
}

type progressJSON struct {
	Archived int `json:"archived"`
	Found    int `json:"found"`
}

type successJSON struct {
	At       string `json:"at"`
	Archived int    `json:"archived"`
}

type folderJSON struct {
	Name             string  `json:"name"`
	UnavailableSince *string `json:"unavailable_since"`
	RenumberedAt     *string `json:"renumbered_at"`
}

type problemsJSON struct {
	UnavailableFolders int `json:"unavailable_folders"`
	WaitingForRetry    int `json:"waiting_for_retry"`
	NotArchived        int `json:"not_archived"`
}

type messagesJSON struct {
	WaitingForRetry problemListJSON `json:"waiting_for_retry"`
	NotArchived     problemListJSON `json:"not_archived"`
}

type problemListJSON struct {
	Total int                  `json:"total"`
	Items []problemMessageJSON `json:"items"`
}

type problemMessageJSON struct {
	Folder     string  `json:"folder"`
	Size       *int64  `json:"size"`
	ReceivedAt *string `json:"received_at"`
	RecordedAt string  `json:"recorded_at"`
	Category   string  `json:"category"`
}

// newIMAPSourceJSON writes a mailbox's list entry.
func newIMAPSourceJSON(source collect.Source) imapSourceJSON {
	names := make([]string, len(source.Folders))
	for i, folder := range source.Folders {
		names[i] = folder.Name
	}
	entry := imapSourceJSON{
		Type:           "imap",
		ID:             source.ID,
		Name:           source.Name,
		Host:           source.Host,
		Port:           source.Port,
		Security:       source.Security.String(),
		UserName:       source.UserName,
		SignIn:         source.SignIn.String(),
		State:          source.State.String(),
		Folders:        names,
		JournalMailbox: source.JournalMailbox,
		Collected:      source.Collected,
		Problems: problemsJSON{
			UnavailableFolders: source.Problems.UnavailableFolders,
			WaitingForRetry:    source.Problems.WaitingForRetry,
			NotArchived:        source.Problems.NotArchived,
		},
	}
	if source.Progress != nil {
		entry.Progress = &progressJSON{Archived: source.Progress.Archived, Found: source.Progress.Found}
	}
	if source.LastSuccess != nil {
		entry.LastSuccess = &successJSON{At: formatTime(source.LastSuccess.At), Archived: source.LastSuccess.Archived}
	}
	entry.NextSyncAt = optionalTime(source.NextSyncAt)
	entry.PausedAt = optionalTime(source.PausedAt)
	if failure := source.Failure; failure != nil {
		entry.Failure = &syncFailureJSON{
			Category:       failure.Category.String(),
			Since:          formatTime(failure.Since),
			FailedAttempts: failure.FailedAttempts,
			LastAt:         optionalTime(failure.LastAt),
			Reply:          failure.Reply,
		}
	}
	return entry
}
