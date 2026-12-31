package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/identity"
)

const (
	// Even six-byte JSON escapes for every credential byte fit, including
	// the email/password keys, quotes, and punctuation (at most 30,746 bytes).
	maxSignInBody = 32 << 10

	// sessionMaxAge matches the session's 12 hours in the catalog.
	sessionMaxAge = 12 * 60 * 60
)

// signIn answers POST /api/session. A body that can't be read as credentials
// answers like wrong credentials, because no address was read to count the
// failure against.
func signIn(s *server, w http.ResponseWriter, r *http.Request) {
	// Before the body is read, so the answer is the same for every address and
	// password, and no failure is counted.
	if s.provider != nil && !s.provider.Passwords {
		writeError(w, http.StatusForbidden, "password_sign_in_off")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSignInBody))
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	var credentials struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := json.Unmarshal(body, &credentials); err != nil {
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}

	token, err := s.identity.SignIn(r.Context(), credentials.Email, credentials.Password)
	if errors.Is(err, identity.ErrInvalidCredentials) {
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	if errors.Is(err, identity.ErrSignInBlocked) {
		writeError(w, http.StatusTooManyRequests, "sign_in_blocked")
		return
	}
	if errors.Is(err, identity.ErrSignInUnavailable) {
		writeError(w, http.StatusServiceUnavailable, "sign_in_unavailable")
		return
	}
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}

	SetSessionCookie(w, token)
	w.WriteHeader(http.StatusNoContent)
}

// signOut answers DELETE /api/session. The guard has already checked the
// session, so this ends it and clears the cookie.
func signOut(s *server, w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		s.writeInternalError(w, r, fmt.Errorf("read the session cookie: %w", err))
		return
	}
	if err := s.identity.SignOut(r.Context(), cookie.Value); err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	// A negative MaxAge sends Max-Age=0, which removes the cookie at once.
	http.SetCookie(w, newSessionCookie("", -1))
	w.WriteHeader(http.StatusNoContent)
}

// SetSessionCookie gives the browser a session that identity started.
func SetSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, newSessionCookie(token, sessionMaxAge))
}

func newSessionCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	}
}

// readSession answers GET /api/session. The guard has already checked the
// session, so this reports the problem count, the whole seconds the session has
// left, what the sign-in page offers, and whether there is an access log to
// open. The seconds are rounded up: a page that opened sign-in while the session
// is still open would be led straight back to where it was.
func readSession(s *server, w http.ResponseWriter, r *http.Request) {
	count, err := s.problemCount(r.Context())
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		ProblemCount int         `json:"problem_count"`
		ExpiresIn    int64       `json:"expires_in"`
		SignIn       *signInJSON `json:"sign_in,omitempty"`
		AccessLog    string      `json:"access_log,omitempty"`
	}{
		ProblemCount: count,
		ExpiresIn:    int64((signedInSession(r).ExpiresIn + time.Second - 1) / time.Second),
		SignIn:       s.signInOffer(),
		AccessLog:    s.accessLogState(),
	})
}
