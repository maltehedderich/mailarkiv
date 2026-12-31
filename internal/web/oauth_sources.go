package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
	"github.com/maltehedderich/mailarkiv/internal/collect"
)

// oauthReturnPath is the page a browser comes back to from Google. The page
// posts the code, because the browser leaves the session cookie out of the
// request that Google starts.
const oauthReturnPath = "/sources/google"

type oauthClientRequest struct {
	ClientID     json.RawMessage `json:"client_id"`
	ClientSecret json.RawMessage `json:"client_secret"`
}

// oauthStartRequest names the source to connect again, or nothing for a new
// mailbox.
type oauthStartRequest struct {
	SourceID json.RawMessage `json:"source_id"`
}

type oauthFinishRequest struct {
	State json.RawMessage `json:"state"`
	Code  json.RawMessage `json:"code"`
}

type oauthSourceRequest struct {
	SignInID       json.RawMessage `json:"sign_in_id"`
	Name           json.RawMessage `json:"name"`
	Folders        json.RawMessage `json:"folders"`
	JournalMailbox json.RawMessage `json:"journal_mailbox"`
}

// readOAuthClient answers GET /api/sources/google with the client's ID, or
// null when an administrator has to set one up. The secret is never shown.
func readOAuthClient(s *server, w http.ResponseWriter, r *http.Request) {
	id, err := s.collect.OAuthClientID(r.Context())
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	var clientID *string
	if id != "" {
		clientID = &id
	}
	writeJSON(w, http.StatusOK, struct {
		ClientID *string `json:"client_id"`
	}{clientID})
}

// saveOAuthClient answers POST /api/sources/google/client.
func saveOAuthClient(s *server, w http.ResponseWriter, r *http.Request) {
	request, ok := decodeBody[oauthClientRequest](w, r, maxSourceBody)
	if !ok {
		return
	}
	if err := s.collect.SaveOAuthClient(r.Context(), collect.OAuthClientInput{
		ClientID:     decodeField[string](request.ClientID),
		ClientSecret: decodeField[string](request.ClientSecret),
	}); err != nil {
		s.writeIMAPSourceError(w, r, err)
		return
	}
	readOAuthClient(s, w, r)
}

// startOAuthSignIn answers POST /api/sources/google/sign-in with the page at
// Google to open.
func startOAuthSignIn(s *server, w http.ResponseWriter, r *http.Request) {
	request, ok := decodeBody[oauthStartRequest](w, r, maxSourceBody)
	if !ok {
		return
	}
	var sourceID int64
	if id := optional[int64](request.SourceID); id != nil {
		if sourceID = *id; sourceID < 1 {
			writeInvalidFields(w, []string{"source_id"})
			return
		}
	}
	redirect, ok := oauthReturnAddress(r)
	if !ok {
		writeInvalidFields(w, []string{})
		return
	}
	address, err := s.collect.StartOAuth(r.Context(), oauthOwner(r), redirect, sourceID)
	if err != nil {
		s.writeIMAPSourceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		URL string `json:"url"`
	}{address})
}

// oauthReturnAddress is the return page under the address the browser uses,
// which only the browser knows behind a reverse proxy. The browser sets the
// header itself, and Google refuses an address that isn't registered.
func oauthReturnAddress(r *http.Request) (string, bool) {
	origin, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || origin.Scheme != "https" && origin.Scheme != "http" || origin.Host == "" {
		return "", false
	}
	return origin.Scheme + "://" + origin.Host + oauthReturnPath, true
}

// oauthOwner is the session a sign-in at Google belongs to.
func oauthOwner(r *http.Request) string {
	key := signedInSession(r).Key
	return string(key[:])
}

// finishOAuthSignIn answers POST /api/sources/google/finish, with the source
// that was connected again or the new mailbox and its folders.
func finishOAuthSignIn(s *server, w http.ResponseWriter, r *http.Request) {
	request, ok := decodeBody[oauthFinishRequest](w, r, maxSourceBody)
	if !ok {
		return
	}
	state, code := decodeField[string](request.State), decodeField[string](request.Code)
	var broken []string
	if state == "" {
		broken = append(broken, "state")
	}
	if code == "" {
		broken = append(broken, "code")
	}
	if broken != nil {
		writeInvalidFields(w, broken)
		return
	}
	if !s.setWriteDeadline(w, r, signInWriteDeadline) {
		return
	}
	mailbox, err := s.collect.FinishOAuth(r.Context(), oauthOwner(r), state, code)
	if err != nil {
		s.writeIMAPSourceError(w, r, err)
		return
	}
	type mailboxJSON struct {
		SignInID string             `json:"sign_in_id"`
		UserName string             `json:"user_name"`
		Folders  []serverFolderJSON `json:"folders"`
	}
	var answer struct {
		Reconnected *imapSourceJSON `json:"reconnected"`
		Mailbox     *mailboxJSON    `json:"mailbox"`
	}
	if mailbox.Reconnected != nil {
		s.recordResult(r, func(ctx context.Context, record *accesslog.Record) error {
			return record.SetIMAPSource(ctx, mailbox.Reconnected.ID)
		})
		source := newIMAPSourceJSON(*mailbox.Reconnected)
		answer.Reconnected = &source
	} else {
		answer.Mailbox = &mailboxJSON{
			SignInID: mailbox.SignIn, UserName: mailbox.UserName, Folders: newServerFoldersJSON(mailbox.Folders),
		}
	}
	writeJSON(w, http.StatusOK, answer)
}

// addOAuthSource answers POST /api/sources/google.
func addOAuthSource(s *server, w http.ResponseWriter, r *http.Request) {
	request, ok := decodeBody[oauthSourceRequest](w, r, maxSourceBody)
	if !ok {
		return
	}
	journal, ok := decodeJournalSetting(w, "journal_mailbox", request.JournalMailbox)
	if !ok {
		return
	}
	source, err := s.collect.AddOAuth(r.Context(), oauthOwner(r), collect.OAuthSourceInput{
		SignIn:         decodeField[string](request.SignInID),
		Name:           decodeField[string](request.Name),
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
