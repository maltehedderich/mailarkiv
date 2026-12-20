//go:build !faults

package search

import "os/exec"

type searchFaults struct{}

func (f *searchFaults) attach(*exec.Cmd) {}
