package search

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// The search process gets no arguments, no environment, and the data
// directory. Linux shows these in /proc, and only Linux has Pdeathsig.
func TestProcessStartsWithNothingButTheDataDirectory(t *testing.T) {
	program := testutil.SearchBinary(t)
	f := newFixture(t, program)
	f.runSearch()
	f.waitFor("the search process", func() bool { return f.module.pid() != 0 })
	pid := f.module.pid()

	proc := filepath.Join("/proc", strconv.Itoa(pid))
	if cmdline, err := os.ReadFile(filepath.Join(proc, "cmdline")); err != nil || string(cmdline) != program+"\x00" {
		t.Errorf("command line %q, %v; want only %s", cmdline, err, program)
	}
	if environ, err := os.ReadFile(filepath.Join(proc, "environ")); err != nil || len(environ) != 0 {
		t.Errorf("environment %q, %v; want it empty", environ, err)
	}
	cwd, err := os.Readlink(filepath.Join(proc, "cwd"))
	want, _ := filepath.EvalSymlinks(f.dataDir)
	if err != nil || cwd != want {
		t.Errorf("working directory %q, %v; want %s", cwd, err, want)
	}
	// The kernel doesn't show the parent-death signal, so read it where the
	// command is made.
	cmd := f.module.processCommand()
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.Pdeathsig != syscall.SIGKILL {
		t.Errorf("SysProcAttr %+v, want Pdeathsig SIGKILL", cmd.SysProcAttr)
	}

	started := f.logged("search process started")
	if len(started) != 1 || started[0]["restarts"] != float64(0) || started[0]["level"] != "INFO" {
		t.Errorf("start log %v, want one entry with restarts 0", started)
	}
	if got := f.module.State().Search; got != SearchAvailable {
		t.Errorf("search is %s, want available", got)
	}
}
