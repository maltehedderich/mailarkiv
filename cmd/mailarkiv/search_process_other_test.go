//go:build !linux

package main

// searchProcess skips the test, because the server's children are read from
// /proc, which only Linux has.
func (p *serverProcess) searchProcess() int {
	p.t.Helper()
	p.t.Skip("finds the search process in /proc, which only Linux has")
	return 0
}
