// Package buildinfo names the MailArkiv build that runs.
package buildinfo

import "runtime/debug"

// release is a release version, such as 2026.12.0, set at link time:
//
//	go build -ldflags "-X github.com/maltehedderich/mailarkiv/internal/buildinfo.release=2026.12.0"
//
// Go stamps no version from a tag without a leading v, and an image build has
// no .git to stamp from, so releases need this.
var release string

// Version returns the release version when the build set one. Otherwise it
// returns the main module's version as Go recorded it, a tag or a
// pseudo-version with the commit, or (devel) when Go recorded none, as for a
// binary built from a list of files or without module support.
func Version() string {
	if release != "" {
		return release
	}
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" {
		return "(devel)"
	}
	return info.Main.Version
}
