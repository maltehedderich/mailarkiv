package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/collect"
	"github.com/maltehedderich/mailarkiv/internal/export"
	"github.com/maltehedderich/mailarkiv/internal/identity"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/processing"
	"github.com/maltehedderich/mailarkiv/internal/search"
)

// Access is a route's rule for who may call it. The zero value, Undeclared,
// denies everyone, so a route added without a decision stays closed. Its
// field is private, so no other package can make a fourth rule.
type Access struct{ name string }

var (
	Undeclared = Access{}
	Public     = Access{"public"}
	SignedIn   = Access{"signed_in"}
)

// Route is one entry in the route table.
type Route struct {
	// Method is empty only for the static files. Their handler answers 405 to
	// anything but GET and HEAD itself, because a "GET /" pattern would
	// conflict with the /api/ catch-all in ServeMux.
	Method  string
	Path    string
	Access  Access
	Handler func(*server, http.ResponseWriter, *http.Request)
	// NoSession replaces a SignedIn route's 401 answer for a caller without a
	// valid session. Nil means the 401. It never runs when the lookup failed.
	NoSession func(http.ResponseWriter, *http.Request)
}

func (r Route) pattern() string {
	if r.Method == "" {
		return r.Path
	}
	return r.Method + " " + r.Path
}

// Routes returns the route table, newly built on each call so a caller can
// extend it.
func Routes() []Route {
	return []Route{
		{Method: http.MethodPost, Path: "/api/session", Access: Public, Handler: signIn},
		{Method: http.MethodGet, Path: "/api/session", Access: SignedIn, Handler: readSession},
		{Method: http.MethodDelete, Path: "/api/session", Access: SignedIn, Handler: signOut},
		{Method: http.MethodPost, Path: "/api/imports", Access: SignedIn, Handler: importFile},
		{Method: http.MethodGet, Path: "/api/messages", Access: SignedIn, Handler: listMessages},
		{Method: http.MethodGet, Path: "/api/processing-problems", Access: SignedIn, Handler: listProcessingProblems},
		{Method: http.MethodGet, Path: "/api/messages/ids", Access: SignedIn, Handler: listMessageIDs},
		{Method: http.MethodGet, Path: "/api/processing-problems/ids", Access: SignedIn, Handler: listProcessingProblemIDs},
		{Method: http.MethodPost, Path: "/api/processing-problems/retry", Access: SignedIn, Handler: startOperation(archive.Retry)},
		{Method: http.MethodPost, Path: "/api/processing-problems/delete", Access: SignedIn, Handler: startOperation(archive.Delete)},
		{Method: http.MethodGet, Path: "/api/operations/{id}", Access: SignedIn, Handler: readOperation},
		{Method: http.MethodGet, Path: "/api/messages/{id}", Access: SignedIn, Handler: readHistory},
		{Method: http.MethodPost, Path: "/api/messages/{id}/delete", Access: SignedIn, Handler: deleteMessage},
		{Method: http.MethodPost, Path: "/api/search", Access: SignedIn, Handler: searchMessages},
		{Method: http.MethodPost, Path: "/api/search/ids", Access: SignedIn, Handler: selectSearchResults},
		{Method: http.MethodPost, Path: "/api/search/rebuild", Access: SignedIn, Handler: startRebuild},
		{Method: http.MethodGet, Path: "/api/messages/{id}/original", Access: SignedIn, Handler: downloadOriginal, NoSession: redirectToSignIn},
		{Method: http.MethodGet, Path: "/api/messages/{id}/content", Access: SignedIn, Handler: readContent},
		{Method: http.MethodGet, Path: "/api/messages/{id}/text", Access: SignedIn, Handler: readText},
		{Method: http.MethodGet, Path: "/api/messages/{id}/html", Access: SignedIn, Handler: readPreview, NoSession: previewWithoutSession},
		{Method: http.MethodGet, Path: "/api/messages/{id}/attachments/{position}", Access: SignedIn, Handler: downloadAttachment, NoSession: redirectToSignIn},
		{Method: http.MethodPost, Path: "/api/exports", Access: SignedIn, Handler: startExport},
		{Method: http.MethodGet, Path: "/api/exports/{id}", Access: SignedIn, Handler: readExport},
		{Method: http.MethodGet, Path: "/api/exports/{id}/file", Access: SignedIn, Handler: downloadExport},
		{Method: http.MethodGet, Path: "/api/status", Access: SignedIn, Handler: readStatus},
		{Method: http.MethodPost, Path: "/api/sources/check", Access: SignedIn, Handler: checkMailbox},
		{Method: http.MethodPost, Path: "/api/sources", Access: SignedIn, Handler: addSource},
		{Method: http.MethodGet, Path: "/api/sources", Access: SignedIn, Handler: listSources},
		{Method: http.MethodGet, Path: "/api/sources/{id}", Access: SignedIn, Handler: readSource},
		{Method: http.MethodPatch, Path: "/api/sources/{id}", Access: SignedIn, Handler: editSource},
		{Method: http.MethodPost, Path: "/api/sources/{id}/check", Access: SignedIn, Handler: checkStoredSource},
		{Method: http.MethodPost, Path: "/api/sources/{id}/pause", Access: SignedIn, Handler: pauseSource},
		{Method: http.MethodPost, Path: "/api/sources/{id}/resume", Access: SignedIn, Handler: resumeSource},
		{Method: http.MethodPost, Path: "/api/sources/{id}/sync", Access: SignedIn, Handler: syncSource},
		{Method: http.MethodDelete, Path: "/api/sources/{id}", Access: SignedIn, Handler: removeSource},
		{Path: "/", Access: Public, Handler: serveStatic},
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
	// Labels names the folders of collection entries.
	Labels *collect.Labeler
	// Collect is required, including when no password key is configured.
	Collect *collect.Collector
	// Search is required, including when the search process can't start.
	Search *search.Module
	// Processing reads originals for the message view.
	Processing *processing.Viewer
	Export     *export.Module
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
	labels     *collect.Labeler
	collect    *collect.Collector
	search     *search.Module
	processing *processing.Viewer
	exports    *export.Module
	// selectLimit is the most messages Select all takes, so a selection
	// never holds more than one export can.
	selectLimit int
}

// New returns the server's handler.
func New(deps Deps) http.Handler {
	return newHandler(deps, Routes())
}

func newHandler(deps Deps, routes []Route) http.Handler {
	s := newServer(deps)
	mux := http.NewServeMux()
	for _, route := range routes {
		mux.Handle(route.pattern(), s.guard(route))
	}
	// Any method on an /api/ path with no route lands here, including a known
	// path with an unknown method.
	mux.HandleFunc(apiPrefix, s.unknownAPI)

	return withHeaders(withCrossOriginCheck(mux))
}

func newServer(deps Deps) *server {
	return &server{
		logger:      deps.Logger,
		static:      Static(deps.Files),
		identity:    deps.Identity,
		archive:     deps.Archive,
		status:      deps.Status,
		labels:      deps.Labels,
		collect:     deps.Collect,
		search:      deps.Search,
		processing:  deps.Processing,
		exports:     deps.Export,
		selectLimit: cmp.Or(deps.selectLimit, export.MaxMessages),
	}
}

// guard applies the route's access rule before its handler runs. A handler that
// reads a body therefore never reads one from a caller without a session.
func (s *server) guard(route Route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch route.Access {
		case Public:
		case SignedIn:
			noSession := route.NoSession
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
		route.Handler(s, w, r)
	})
}

// sessionCookieName has the __Host- prefix, so the browser accepts the cookie
// only with Secure, Path=/, and no Domain.
const sessionCookieName = "__Host-mailarkiv_session"

// answerNoSession is the answer to a caller without a valid session.
func answerNoSession(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusUnauthorized, "no_session")
}

// checkSession finds the request's session. When it returns false, it has
// already answered: through noSession for no valid session, or 500 when the
// lookup failed, because the session may still be valid.
func (s *server) checkSession(w http.ResponseWriter, r *http.Request, noSession func(http.ResponseWriter, *http.Request)) (identity.Session, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		noSession(w, r)
		return identity.Session{}, false
	}
	session, err := s.identity.LookupSession(r.Context(), cookie.Value)
	if errors.Is(err, identity.ErrNoSession) {
		noSession(w, r)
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

// formatTime writes a time the way the API contract does: RFC 3339 in UTC with
// milliseconds.
func formatTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}
