//go:build !faults

package cli

import "github.com/maltehedderich/mailarkiv/internal/oauth"

// googleProvider is Google itself in a normal build, so what ships can't be
// pointed at another sign-in service.
func googleProvider() oauth.Provider { return oauth.Google }
