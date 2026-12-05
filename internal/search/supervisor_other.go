//go:build !linux

package search

import "syscall"

// searchProcAttr sets nothing, because only Linux has Pdeathsig. MailArkiv
// runs on Linux, and this build is for development on macOS. The search
// process still exits when the server goes and its standard input closes, but
// one that has stopped reading can outlive the server.
func searchProcAttr() *syscall.SysProcAttr {
	return nil
}
