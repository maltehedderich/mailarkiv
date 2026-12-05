package main

import (
	"path/filepath"
	"time"
)

// searchProcess is the server's running search process, found once it runs.
func (p *serverProcess) searchProcess() int {
	p.t.Helper()
	deadline := time.Now().Add(processTimeout)
	for {
		for _, child := range childProcesses(p.t, p.cmd.Process.Pid) {
			if filepath.Base(child.args[0]) == "mailarkiv-search" {
				return child.pid
			}
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("no search process within %s", processTimeout)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
