package collect

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"strings"

	"github.com/emersion/go-imap/v2"

	"github.com/maltehedderich/mailarkiv/internal/oauth"
)

// maxReply is the most characters of a server's reply kept.
const maxReply = 1000

// step is the part of a session an error came from.
type step int

const (
	dialing step = iota
	// securing is the TLS handshake, or for STARTTLS the plain greeting, the
	// upgrade, and the handshake after it.
	securing
	// greeting is the wait for the greeting after an implicit TLS handshake.
	greeting
	signingIn
	// signingInWithToken is signingIn with an access token.
	signingInWithToken
	commanding
)

// classify gives err, from step of a session, its sync category, and keeps
// the server's NO or BAD reply. A failure keeps the category it has.
//
// A passed deadline is timed_out at any step. Otherwise a dial error is
// server_not_reachable, any failure while securing is
// secure_connection_failed, and a refused sign-in is sign_in_rejected.
// Everything else is server_error.
func classify(ctx context.Context, wrapped *conn, at step, err error) error {
	if _, ok := errors.AsType[*failure](err); ok {
		return err
	}
	f := &failure{err: err, reply: serverReply(err)}
	switch {
	case timedOut(ctx, wrapped, err):
		f.category = TimedOut
	case at == dialing:
		f.category = ServerNotReachable
	case at == securing:
		f.category = SecureConnectionFailed
	case at == signingIn && rejected(err), at == signingInWithToken && tokenRejected(err):
		f.category = SignInRejected
	default:
		f.category = ServerError
	}
	return f
}

// classifyOAuth is classify for an error from the OAuth provider, which
// signs in before the mail server does.
func classifyOAuth(ctx context.Context, err error) error {
	f := &failure{err: err, category: ServerError}
	if refused, ok := errors.AsType[*oauth.RefusedError](err); ok {
		f.category = SignInRejected
		f.reply = shorten(strings.ToValidUTF8(refused.Error(), "\uFFFD"), maxReply)
		return f
	}
	_, certificate := errors.AsType[*tls.CertificateVerificationError](err)
	connection, connected := errors.AsType[*net.OpError](err)
	switch {
	case timedOut(ctx, nil, err):
		f.category = TimedOut
	case certificate:
		f.category = SecureConnectionFailed
	case connected && connection.Op == "dial":
		f.category = ServerNotReachable
	}
	return f
}

// timedOut reports whether a deadline ended the step: the wrapper's, the
// check limit's, or the dial's. The library wraps read errors with %v, so
// after the dial only the wrapper's record shows a timeout.
func timedOut(ctx context.Context, wrapped *conn, err error) bool {
	if wrapped != nil {
		return wrapped.timedOut() || errors.Is(ctx.Err(), context.DeadlineExceeded)
	}
	return isTimeout(err) || errors.Is(ctx.Err(), context.DeadlineExceeded)
}

// tokenRejected is rejected for a sign-in with an access token. Google also
// answers NO for limits that pass, such as too many connections, so a NO is
// final only when its code says that the sign-in was refused.
func tokenRejected(err error) bool {
	if _, ok := errors.AsType[*tokenRefusedError](err); ok {
		return true
	}
	imapErr, ok := errors.AsType[*imap.Error](err)
	return ok &&
		imapErr.Type == imap.StatusResponseTypeNo &&
		(imapErr.Code == imap.ResponseCodeAuthenticationFailed || imapErr.Code == imap.ResponseCodeAuthorizationFailed)
}

// rejected reports whether err is a NO to LOGIN that refuses the sign-in. RFC
// 5530 marks only UNAVAILABLE as temporary.
func rejected(err error) bool {
	imapErr, ok := errors.AsType[*imap.Error](err)
	return ok &&
		imapErr.Type == imap.StatusResponseTypeNo &&
		imapErr.Code != imap.ResponseCodeUnavailable
}

// serverReply returns the code and text of a NO or BAD in err, or the
// server's reason for refusing a token, as the server sent them. It returns "" when
// there is none.
func serverReply(err error) string {
	if refused, ok := errors.AsType[*tokenRefusedError](err); ok {
		return shorten(strings.ToValidUTF8(refused.reason, "\uFFFD"), maxReply)
	}
	imapErr, ok := errors.AsType[*imap.Error](err)
	if !ok {
		return ""
	}
	reply := imapErr.Text
	if imapErr.Code != "" {
		reply = "[" + string(imapErr.Code) + "] " + reply
	}
	return shorten(strings.ToValidUTF8(reply, "�"), maxReply)
}

// shorten cuts s to at most max characters, keeping its start and end around
// an ellipsis.
func shorten(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	head := (max - 1) / 2
	tail := max - 1 - head
	return string(runes[:head]) + "…" + string(runes[len(runes)-tail:])
}
