// Package frontend holds the built web interface. Only internal/cli imports it,
// so no other test needs a frontend build.
package frontend

import "embed"

//go:embed all:build
var Build embed.FS
