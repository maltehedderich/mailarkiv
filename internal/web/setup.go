package web

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/maltehedderich/mailarkiv/internal/identity"
)

// maxSetupBody fits an address and a password of the longest kind with every
// byte escaped, as maxSignInBody does, and leaves as much again for the code.
const maxSetupBody = 2 * maxSignInBody

// setUp answers POST /api/setup. It creates the archive's first account and
// signs it in. Whether it may, and whether it needs a code, is identity's rule.
func setUp(s *server, w http.ResponseWriter, r *http.Request) {
	request, ok := decodeBody[struct {
		Code     json.RawMessage `json:"code"`
		Email    json.RawMessage `json:"email"`
		Password json.RawMessage `json:"password"`
	}](w, r, maxSetupBody)
	if !ok {
		return
	}
	token, err := s.identity.SetUp(r.Context(), decodeField[string](request.Code),
		decodeField[string](request.Email), decodeField[string](request.Password))
	if err == nil {
		SetSessionCookie(w, token)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if fields := refusedSetupFields(err); len(fields) > 0 {
		writeInvalidFields(w, fields)
		return
	}
	switch {
	case errors.Is(err, identity.ErrSetupClosed):
		writeError(w, http.StatusForbidden, "setup_closed")
	case errors.Is(err, identity.ErrSetupCode):
		writeError(w, http.StatusUnauthorized, "invalid_code")
	case errors.Is(err, identity.ErrSetupBlocked):
		writeError(w, http.StatusTooManyRequests, "setup_blocked")
	case errors.Is(err, identity.ErrSignInUnavailable):
		writeError(w, http.StatusServiceUnavailable, "setup_unavailable")
	default:
		s.writeInternalError(w, r, err)
	}
}

// refusedSetupFields names the fields whose values identity refused.
func refusedSetupFields(err error) []string {
	var fields []string
	if errors.Is(err, identity.ErrInvalidAddress) || errors.Is(err, identity.ErrAddressTooLong) {
		fields = append(fields, "email")
	}
	if errors.Is(err, identity.ErrPasswordTooShort) || errors.Is(err, identity.ErrPasswordTooLong) ||
		errors.Is(err, identity.ErrPasswordEncoding) {
		fields = append(fields, "password")
	}
	return fields
}
