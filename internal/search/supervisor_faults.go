//go:build faults

package search

import (
	"os"
	"os/exec"
	"sync/atomic"
)

// faultsVariable holds the fault list that the search program's test build
// reads. Only builds with -tags faults forward it.
const faultsVariable = "MAILARKIV_SEARCH_FAULTS"

// searchFaults passes MAILARKIV_SEARCH_FAULTS to the first search process
// only, so a fault that ends the process fires once and the next one recovers.
type searchFaults struct {
	given atomic.Bool
}

func (f *searchFaults) attach(cmd *exec.Cmd) {
	if faults, set := os.LookupEnv(faultsVariable); set && f.given.CompareAndSwap(false, true) {
		cmd.Env = append(cmd.Env, faultsVariable+"="+faults)
	}
}
