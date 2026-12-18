// Command imagehost runs an HTTPS image host that stands in for the internet's
// image hosts in the browser tests. It serves a 1×1 PNG at any /img/ path on
// 127.0.0.1, records every request at /__log, prints its address on its first
// line, and runs until SIGTERM or SIGINT. It imports no module.
package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "Usage: imagehost")
		return 2
	}
	// Registered before the address is printed, so a signal sent as soon as
	// the address arrives still stops the host cleanly.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)

	h, err := start()
	if err != nil {
		fmt.Fprintf(stderr, "start the host: %v\n", err)
		return 1
	}
	status := 0
	if _, err := fmt.Fprintln(stdout, h.addr()); err != nil {
		fmt.Fprintf(stderr, "print the address: %v\n", err)
		status = 1
	} else {
		<-stop
	}
	if err := h.close(); err != nil {
		fmt.Fprintf(stderr, "close the host: %v\n", err)
		status = 1
	}
	return status
}
