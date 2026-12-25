package cli

import (
	"log/slog"

	"github.com/maltehedderich/mailarkiv/internal/identity"
	"github.com/maltehedderich/mailarkiv/internal/web"
)

// Extend is how a program built outside this repository adds to serve. It runs
// once, before the server listens. Nil adds nothing. An error stops the start.
// docs/adr/0021-sign-in-routes-from-another-program.md says what belongs
// behind it.
type Extend func(logger *slog.Logger, accounts *identity.Identity) (Additions, error)

// Additions is what such a program adds. The zero value adds nothing.
type Additions struct {
	// Provider signs people in through an identity provider.
	Provider *web.ProviderSignIn
}
