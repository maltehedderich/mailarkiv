package testutil

import (
	"io"
	"os"
	"os/exec"
)

// ParseWorkerEnv selects the parse-worker mode when a test binary re-execs
// itself as a worker.
const ParseWorkerEnv = "MAILARKIV_TEST_PARSE_WORKER"

// ParseWorkerCommand starts the current test binary as a parse worker with an
// otherwise empty environment.
func ParseWorkerCommand() *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = []string{ParseWorkerEnv + "=1"}
	return cmd
}

// MaybeRunParseWorker checks whether this process was started by
// ParseWorkerCommand and, if so, runs worker on stdin/stdout and exits.
func MaybeRunParseWorker(worker func(io.Reader, io.Writer) int) {
	if os.Getenv(ParseWorkerEnv) == "1" {
		os.Exit(worker(os.Stdin, os.Stdout))
	}
}
