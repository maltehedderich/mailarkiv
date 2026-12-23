package cli

import (
	"log/slog"

	"github.com/maltehedderich/mailarkiv/internal/identity"
	"github.com/maltehedderich/mailarkiv/internal/web"
)

// Extend is how a program built outside this repository adds to serve. It runs
// once, before the server listens, and returns the routes to add. The public
// program has none. docs/adr/0021-enterprise-edition-from-a-private-repository.md
// says what belongs behind it.
type Extend func(logger *slog.Logger, accounts *identity.Identity) []web.PublicRoute
