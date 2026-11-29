package search

import "syscall"

// searchProcAttr has the kernel kill the search process when the server goes,
// even one that has stopped reading its standard input.
func searchProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
