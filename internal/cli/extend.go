package cli

import (
	"context"
	"errors"
	"log/slog"

	"github.com/maltehedderich/mailarkiv/internal/identity"
	"github.com/maltehedderich/mailarkiv/internal/web"
)

// Extend is how a program built outside this repository adds to serve. It runs
// once, before the server listens. Nil adds nothing. An error stops the start.
// docs/adr/0021-sign-in-routes-from-another-program.md says what belongs
// behind it.
type Extend func(logger *slog.Logger, accounts *identity.Identity) (Additions, error)

// ErrAccessLog is for an Extend error about the access log's settings, so the
// refused start names that cause.
var ErrAccessLog = errors.New("the access log's settings can't be used")

// Additions is what such a program adds. The zero value adds nothing.
type Additions struct {
	// Provider signs people in through an identity provider.
	Provider *web.ProviderSignIn
	// License is asked at each status read and for the problem count of each
	// signed-in page, so it answers from memory. Nil means that the program
	// needs no license, and the status screen then doesn't mention one.
	License func() web.LicenseStatus
	// AccessLog turns on the record of who does what. Nil keeps no records, and
	// the interface then doesn't mention them.
	AccessLog *AccessLog
	// Background runs beside the server from its start until ctx ends.
	Background func(ctx context.Context)
}

// AccessLog is how such a program wants the access log kept.
// docs/adr/0026-access-log-in-the-catalog.md says what it records.
type AccessLog struct {
	// Days is how long a record stays, from accesslog.MinDays to
	// accesslog.MaxDays. The server doesn't start with any other number.
	Days int
	// Open says whether administrators may read the log right now. It's asked at
	// each session read, so it answers from memory. Recording goes on either way.
	Open func() bool
}
