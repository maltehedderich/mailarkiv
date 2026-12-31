package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/collect"
	"github.com/maltehedderich/mailarkiv/internal/export"
	"github.com/maltehedderich/mailarkiv/internal/identity"
	"github.com/maltehedderich/mailarkiv/internal/intake"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/processing"
	"github.com/maltehedderich/mailarkiv/internal/search"
)

// access is a route's rule for who may call it. The zero value, undeclared,
// denies everyone, so a route added without a decision stays closed.
type access struct{ name string }

var (
	undeclared = access{}
	public     = access{"public"}
	signedIn   = access{"signed_in"}
)

// route is one entry in the route table.
type route struct {
	// method is empty only for the static files. Their handler answers 405 to
	// anything but GET and HEAD itself, because a "GET /" pattern would
	// conflict with the /api/ catch-all in ServeMux.
	method string
	path   string
	access access
	// record may name an action only on a signedIn route, because a record names
	// the person.
	record  recordRule
	handler func(*server, http.ResponseWriter, *http.Request)
	// noSession replaces a signedIn route's 401 answer for a caller without a
	// valid session. Nil means the 401. It never runs when the lookup failed.
	noSession func(*server, http.ResponseWriter, *http.Request)
}

func (r route) pattern() string {
	if r.method == "" {
		return r.path
	}
	return r.method + " " + r.path
}

// routes returns the route table, newly built on each call so tests can
// extend it.
func routes() []route {
	return []route{
		{method: http.MethodPost, path: "/api/session", access: public, record: recordedByIdentity, handler: signIn},
		{method: http.MethodGet, path: "/api/session", access: signedIn, record: notRecorded, handler: readSession, noSession: answerNoSessionWithOffer},
		{method: http.MethodDelete, path: "/api/session", access: signedIn, record: signOutRecorded, handler: signOut},
		{method: http.MethodPost, path: "/api/setup", access: public, record: recordedByIdentity, handler: setUp},
		{method: http.MethodPost, path: "/api/imports", access: signedIn, record: recorded(accesslog.MessageImport), handler: importFile},
		{method: http.MethodGet, path: "/api/messages", access: signedIn, record: notRecorded, handler: listMessages},
		{method: http.MethodGet, path: "/api/processing-problems", access: signedIn, record: notRecorded, handler: listProcessingProblems},
		{method: http.MethodGet, path: "/api/messages/ids", access: signedIn, record: notRecorded, handler: listMessageIDs},
		{method: http.MethodGet, path: "/api/processing-problems/ids", access: signedIn, record: notRecorded, handler: listProcessingProblemIDs},
		{method: http.MethodPost, path: "/api/processing-problems/retry", access: signedIn, record: recorded(accesslog.ProcessingRetry), handler: startOperation(archive.Retry)},
		{method: http.MethodPost, path: "/api/processing-problems/delete", access: signedIn, record: recorded(accesslog.MessageDelete), handler: startOperation(archive.Delete)},
		{method: http.MethodGet, path: "/api/operations/{id}", access: signedIn, record: notRecorded, handler: readOperation},
		{method: http.MethodGet, path: "/api/messages/{id}", access: signedIn, record: recordedMessage(accesslog.MessageOpen), handler: readHistory},
		{method: http.MethodPost, path: "/api/messages/{id}/delete", access: signedIn, record: recordedMessage(accesslog.MessageDelete), handler: deleteMessage},
		{method: http.MethodPost, path: "/api/search", access: signedIn, record: recorded(accesslog.Search), handler: searchMessages},
		{method: http.MethodPost, path: "/api/search/ids", access: signedIn, record: recorded(accesslog.Search), handler: selectSearchResults},
		{method: http.MethodPost, path: "/api/search/rebuild", access: signedIn, record: recorded(accesslog.SearchRebuildStart), handler: startRebuild},
		{method: http.MethodPost, path: "/api/integrity/check", access: signedIn, record: recorded(accesslog.IntegrityCheckStart), handler: startIntegrityCheck},
		{method: http.MethodGet, path: "/api/messages/{id}/original", access: signedIn, record: recordedMessage(accesslog.OriginalDownload), handler: downloadOriginal, noSession: redirectToSignIn},
		{method: http.MethodGet, path: "/api/messages/{id}/content", access: signedIn, record: recordedMessage(accesslog.MessageOpen), handler: readContent},
		{method: http.MethodGet, path: "/api/messages/{id}/text", access: signedIn, record: recordedMessage(accesslog.MessageOpen), handler: readText},
		{method: http.MethodGet, path: "/api/messages/{id}/html", access: signedIn, record: recordedMessage(accesslog.MessageOpen), handler: readPreview, noSession: previewWithoutSession},
		{method: http.MethodGet, path: "/api/messages/{id}/attachments/{position}", access: signedIn, record: recordedMessage(accesslog.AttachmentDownload), handler: downloadAttachment, noSession: redirectToSignIn},
		{method: http.MethodPost, path: "/api/exports", access: signedIn, record: notRecorded, handler: startExport},
		{method: http.MethodGet, path: "/api/exports/{id}", access: signedIn, record: notRecorded, handler: readExport},
		{method: http.MethodGet, path: "/api/exports/{id}/file", access: signedIn, record: recorded(accesslog.ExportDownload), handler: downloadExport},
		{method: http.MethodGet, path: "/api/status", access: signedIn, record: notRecorded, handler: readStatus},
		{method: http.MethodPost, path: "/api/sources/check", access: signedIn, record: notRecorded, handler: checkMailbox},
		{method: http.MethodPost, path: "/api/sources", access: signedIn, record: recorded(accesslog.IMAPSourceAdd), handler: addIMAPSource},
		{method: http.MethodGet, path: "/api/sources", access: signedIn, record: notRecorded, handler: listSources},
		{method: http.MethodGet, path: "/api/sources/{id}", access: signedIn, record: notRecorded, handler: readIMAPSource},
		{method: http.MethodPatch, path: "/api/sources/{id}", access: signedIn, record: recordedIMAPSource(accesslog.IMAPSourceEdit), handler: editIMAPSource},
		{method: http.MethodPost, path: "/api/sources/{id}/check", access: signedIn, record: notRecorded, handler: checkIMAPSource},
		{method: http.MethodPost, path: "/api/sources/{id}/pause", access: signedIn, record: recordedIMAPSource(accesslog.IMAPSourcePause), handler: pauseIMAPSource},
		{method: http.MethodPost, path: "/api/sources/{id}/resume", access: signedIn, record: recordedIMAPSource(accesslog.IMAPSourceResume), handler: resumeIMAPSource},
		{method: http.MethodPost, path: "/api/sources/{id}/sync", access: signedIn, record: recordedIMAPSource(accesslog.IMAPSourceSync), handler: syncIMAPSource},
		{method: http.MethodDelete, path: "/api/sources/{id}", access: signedIn, record: recordedIMAPSource(accesslog.IMAPSourceRemove), handler: removeIMAPSource},
		{method: http.MethodGet, path: "/api/sources/google", access: signedIn, record: notRecorded, handler: readOAuthClient},
		{method: http.MethodPost, path: "/api/sources/google", access: signedIn, record: recorded(accesslog.IMAPSourceAdd), handler: addOAuthSource},
		{method: http.MethodPost, path: "/api/sources/google/client", access: signedIn, record: recorded(accesslog.OAuthClientSave), handler: saveOAuthClient},
		{method: http.MethodPost, path: "/api/sources/google/sign-in", access: signedIn, record: notRecorded, handler: startOAuthSignIn},
		{method: http.MethodPost, path: "/api/sources/google/finish", access: signedIn, record: recorded(accesslog.IMAPSourceSignIn), handler: finishOAuthSignIn},
		{method: http.MethodPost, path: "/api/sources/smtp", access: signedIn, record: recorded(accesslog.SMTPSourceAdd), handler: addSMTPSource},
		{method: http.MethodGet, path: "/api/sources/smtp/{id}", access: signedIn, record: notRecorded, handler: readSMTPSource},
		{method: http.MethodPatch, path: "/api/sources/smtp/{id}", access: signedIn, record: recordedSMTPSource(accesslog.SMTPSourceEdit), handler: editSMTPSource},
		{method: http.MethodPost, path: "/api/sources/smtp/{id}/replace-address", access: signedIn, record: recordedSMTPSource(accesslog.SMTPSourceReplaceAddress), handler: replaceSMTPAddress},
		{method: http.MethodDelete, path: "/api/sources/smtp/{id}", access: signedIn, record: recordedSMTPSource(accesslog.SMTPSourceRemove), handler: removeSMTPSource},
		{method: http.MethodGet, path: "/api/access-log", access: signedIn, record: recorded(accesslog.LogOpen), handler: listAccessRecords},
		{method: http.MethodGet, path: "/api/access-log/csv", access: signedIn, record: recorded(accesslog.LogDownload), handler: downloadAccessRecords, noSession: redirectToSignIn},
		{path: "/", access: public, record: notRecorded, handler: serveStatic},
	}
}

// Deps is what the HTTP adapter needs from the rest of the program.
type Deps struct {
	// Files holds the built interface, with app.html at its root.
	Files    fs.FS
	Logger   *slog.Logger
	Identity *identity.Identity
	Archive  *archive.Archive
	Status   *opstatus.Status
	// Collect is required, including when no password key is configured.
	Collect *collect.Collector
	// Intake is required, including when no SMTP port is open.
	Intake *intake.Intake
	// Search is required, including when the search process can't start.
	Search *search.Module
	// Processing reads originals for the message view.
	Processing *processing.Viewer
	Export     *export.Module
	// Provider is how a program built outside this repository signs people in.
	// Nil in the public program, where passwords are the only way.
	Provider *ProviderSignIn
	// License is asked at each status read and for the problem count of each
	// signed-in page, so it answers from memory. Nil in the public program,
	// which needs no license.
	License func() LicenseStatus
	// AccessLog is nil in the public program, which records nothing.
	AccessLog *AccessLog
	// selectLimit, if set, replaces the export's limit as the most messages
	// Select all takes. Only tests set it.
	selectLimit int
}

type server struct {
	logger     *slog.Logger
	static     http.Handler
	identity   *identity.Identity
	archive    *archive.Archive
	status     *opstatus.Status
	collect    *collect.Collector
	intake     *intake.Intake
	search     *search.Module
	processing *processing.Viewer
	exports    *export.Module
	provider   *ProviderSignIn
	license    func() LicenseStatus
	accessLog  *AccessLog
	// selectLimit is the most messages Select all takes, so a selection
	// never holds more than one export can.
	selectLimit int
}

// PublicRoute is a GET route that needs no session, for signing someone in
// without a password. GET passes the cross-origin check, so the handler itself
// must prove that a request belongs to a sign-in this browser started.
type PublicRoute struct {
	// Path starts with /api/, so no response is cached.
	Path    string
	Handler http.Handler
}

// New returns the server's handler.
func New(deps Deps) http.Handler {
	return newHandler(deps, append(routes(), added(deps.Provider)...))
}

// added returns the table entries for the provider's routes.
func added(provider *ProviderSignIn) []route {
	if provider == nil {
		return nil
	}
	var table []route
	for _, r := range provider.Routes {
		table = append(table, route{
			method: http.MethodGet, path: r.Path, access: public, record: recordedByIdentity,
			handler: func(_ *server, w http.ResponseWriter, req *http.Request) { r.Handler.ServeHTTP(w, req) },
		})
	}
	return table
}

func newHandler(deps Deps, table []route) http.Handler {
	s := newServer(deps)
	mux := http.NewServeMux()
	for _, r := range table {
		mux.Handle(r.pattern(), s.guard(r))
	}
	// Any method on an /api/ path with no route lands here, including a known
	// path with an unknown method.
	mux.HandleFunc(apiPrefix, s.unknownAPI)

	return withHeaders(withCrossOriginCheck(mux))
}

func newServer(deps Deps) *server {
	return &server{
		logger:      deps.Logger,
		static:      staticHandler(deps.Files),
		identity:    deps.Identity,
		archive:     deps.Archive,
		status:      deps.Status,
		collect:     deps.Collect,
		intake:      deps.Intake,
		search:      deps.Search,
		processing:  deps.Processing,
		exports:     deps.Export,
		provider:    deps.Provider,
		license:     deps.License,
		accessLog:   deps.AccessLog,
		selectLimit: cmp.Or(deps.selectLimit, export.MaxMessages),
	}
}

// guard applies the route's access rule before its handler runs, and then its
// record rule. A handler that reads a body therefore never reads one from a
// caller without a session.
func (s *server) guard(rt route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case rt.record == undecided && rt.access != undeclared:
			writeError(w, http.StatusForbidden, "no_record_rule")
			return
		case rt.access == public:
		case rt.access == signedIn:
			noSession := rt.noSession
			if noSession == nil {
				noSession = answerNoSession
			}
			session, ok := s.checkSession(w, r, noSession)
			if !ok {
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), sessionKey{}, session))
		default:
			writeError(w, http.StatusForbidden, "no_access_rule")
			return
		}
		if s.accessLog != nil && rt.record.action != (accesslog.Action{}) {
			s.serveRecorded(rt, w, r)
			return
		}
		rt.handler(s, w, r)
	})
}

// sessionCookieName has the __Host- prefix, so the browser accepts the cookie
// only with Secure, Path=/, and no Domain.
const sessionCookieName = "__Host-mailarkiv_session"

// answerNoSession is the answer to a caller without a valid session.
func answerNoSession(_ *server, w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusUnauthorized, "no_session")
}

// checkSession finds the request's session. When it returns false, it has
// already answered: through noSession for no valid session, or 500 when the
// lookup failed, because the session may still be valid.
func (s *server) checkSession(w http.ResponseWriter, r *http.Request, noSession func(*server, http.ResponseWriter, *http.Request)) (identity.Session, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		noSession(s, w, r)
		return identity.Session{}, false
	}
	session, err := s.identity.LookupSession(r.Context(), cookie.Value)
	if errors.Is(err, identity.ErrNoSession) {
		noSession(s, w, r)
		return identity.Session{}, false
	}
	if err != nil {
		s.writeInternalError(w, r, err)
		return identity.Session{}, false
	}
	return session, true
}

type sessionKey struct{}

// signedInSession returns the session the guard found. Only a SignedIn route's
// handler may call it.
func signedInSession(r *http.Request) identity.Session {
	session, ok := r.Context().Value(sessionKey{}).(identity.Session)
	if !ok {
		panic("signedInSession called outside a SignedIn route")
	}
	return session
}

// unknownAPI answers 404 only to a caller with a session, so a caller without
// one learns nothing about which paths exist.
func (s *server) unknownAPI(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.checkSession(w, r, answerNoSession); !ok {
		return
	}
	writeError(w, http.StatusNotFound, "not_found")
}

func serveStatic(s *server, w http.ResponseWriter, r *http.Request) {
	s.static.ServeHTTP(w, r)
}

// writeError writes the API error body, { "error": "<code>" }.
func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, struct {
		Error string `json:"error"`
	}{code})
}

// writeJSON writes v as the response body. v holds only strings, numbers, and
// structs of them, so it always marshals.
func writeJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	w.Header().Set("Content-Type", "application/json")
	// Without a length, a flush before the handler returns would send the answer
	// chunked, and a client couldn't tell it was complete until the handler ended.
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	// A failed write means the client left. There's no one to tell.
	_, _ = w.Write(body)
}

// writeInternalError logs the failure, then answers 500 internal_error.
func (s *server) writeInternalError(w http.ResponseWriter, r *http.Request, err error) {
	s.logFailure(r, err)
	writeError(w, http.StatusInternalServerError, "internal_error")
}

// logFailure logs the route pattern and the error, and nothing the request
// supplied.
func (s *server) logFailure(r *http.Request, err error) {
	s.logger.LogAttrs(r.Context(), slog.LevelError, "request failed",
		slog.String("route", r.Pattern),
		slog.String("error", err.Error()),
	)
}

// positiveInt is a positive whole number with no sign, fraction, exponent, or
// leading zero.
var positiveInt = regexp.MustCompile(`^[1-9][0-9]*$`)

// pathID reads a positive integer {id} from the path.
func pathID(r *http.Request) (int64, bool) { return positiveID(r.PathValue("id")) }

func positiveID(raw string) (int64, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	return id, err == nil && positiveInt.MatchString(raw)
}

// parseID is pathID, and answers 404 when there is none.
func parseID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
	}
	return id, ok
}

// parsePage reads the query's page, which is 1 when there is none, or answers
// 400.
func parsePage(w http.ResponseWriter, r *http.Request) (int, bool) {
	values, given := r.URL.Query()["page"]
	if !given {
		return 1, true
	}
	if len(values) == 1 && positiveInt.MatchString(values[0]) {
		// Only a number too large for an int fails here.
		if page, err := strconv.Atoi(values[0]); err == nil {
			return page, true
		}
	}
	writeError(w, http.StatusBadRequest, "bad_page")
	return 0, false
}

// setWriteDeadline moves the response's write deadline d ahead, or answers 500
// and returns false when it can't.
func (s *server) setWriteDeadline(w http.ResponseWriter, r *http.Request, d time.Duration) bool {
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d)); err != nil {
		s.writeInternalError(w, r, fmt.Errorf("set the write deadline: %w", err))
		return false
	}
	return true
}

// formatTime writes a time the way the API contract does: RFC 3339 in UTC with
// milliseconds.
func formatTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}

func optionalTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	formatted := formatTime(*t)
	return &formatted
}
