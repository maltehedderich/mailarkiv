package buildinfo

import (
	"runtime/debug"
	"testing"
)

func withRelease(t *testing.T, value string) {
	t.Helper()
	saved := release
	release = value
	t.Cleanup(func() { release = saved })
}

func TestReleaseVersionWins(t *testing.T) {
	withRelease(t, "2026.12.0")
	if got := Version(); got != "2026.12.0" {
		t.Errorf("Version() = %q, want 2026.12.0", got)
	}
}

func TestVersionWithoutReleaseIsGos(t *testing.T) {
	withRelease(t, "")
	info, ok := debug.ReadBuildInfo()
	if !ok {
		t.Skip("the test binary has no build information")
	}
	want := info.Main.Version
	if want == "" {
		want = "(devel)"
	}
	if got := Version(); got != want {
		t.Errorf("Version() = %q, want %q, the version Go recorded", got, want)
	}
}
