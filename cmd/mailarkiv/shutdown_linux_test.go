package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// SIGTERM ends the search process and the parse workers inside the grace
// period, and the server leaves no child process behind.
func TestShutdownWithSearchRunning(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	importFixture(t, server, token, plainFixture(t, "html-only.eml"))
	server.waitForSearch(token, "quartals")

	children := childProcesses(t, server.cmd.Process.Pid)
	workers, searchProcesses := 0, 0
	for _, child := range children {
		switch {
		case len(child.args) == 2 && filepath.Base(child.args[0]) == "mailarkiv" && child.args[1] == "parse-worker":
			workers++
		case len(child.args) == 1 && filepath.Base(child.args[0]) == "mailarkiv-search":
			searchProcesses++
		}
	}
	// Two parse workers for processing and two for the message view.
	if len(children) != 5 || workers != 4 || searchProcesses != 1 {
		t.Fatalf("the server's children are %+v, want four parse workers and one search process", children)
	}

	started := time.Now()
	code := server.stop(syscall.SIGTERM)
	elapsed := time.Since(started)
	if code != 0 {
		t.Errorf("exit code = %d, want 0:\n%s", code, server.stderr())
	}
	if elapsed > shutdownLimit {
		t.Errorf("the server took %s to exit, want at most %s", elapsed, shutdownLimit)
	}
	for _, child := range children {
		if isAlive(child.pid) {
			t.Errorf("child %d %v still runs after the server exited", child.pid, child.args)
		}
	}
}

// childProcess is a process whose parent was the server.
type childProcess struct {
	pid  int
	args []string
}

// childProcesses lists pid's children from /proc.
func childProcesses(t *testing.T, pid int) []childProcess {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	var children []childProcess
	for _, entry := range entries {
		child, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			continue // It has exited.
		}
		// The name in parentheses can hold spaces, so the fields start after
		// its last ')': state, then the parent's ID.
		fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
		if len(fields) < 2 || fields[1] != strconv.Itoa(pid) {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil {
			continue
		}
		children = append(children, childProcess{pid: child, args: strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")})
	}
	return children
}

// isAlive reports whether pid names a process, a zombie included.
func isAlive(pid int) bool {
	return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}
