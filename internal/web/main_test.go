package web

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/processing"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

const fakeSearchTimeoutName = "fake-search-timeout"

// The processing pools start this test binary as their workers. The modes
// other than 1 break the worker on purpose. A symlink named
// fakeSearchTimeoutName plays a search program whose searches time out.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == fakeSearchTimeoutName {
		os.Exit(fakeTimeoutSearch())
	}
	testutil.MaybeRunParseWorker(processing.RunWorker)
	switch os.Getenv(testutil.ParseWorkerEnv) {
	case "":
		os.Exit(m.Run())
	case "hang":
		os.Exit(hangWorker(os.Getenv("MAILARKIV_TEST_MARKER_DIR")))
	case "cut":
		os.Exit(processing.RunWorker(os.Stdin, &cutWriter{out: os.Stdout}))
	default:
		os.Exit(3)
	}
}

// hangWorker takes one request with its original, creates a file named for
// its process in dir, so a test can tell it holds a request, and never
// answers.
func hangWorker(dir string) int {
	in := bufio.NewReader(os.Stdin)
	var request struct {
		Size int64 `json:"size"`
	}
	if err := processing.ReadFrame(in, &request); err != nil {
		return 0
	}
	if _, err := io.CopyN(io.Discard, in, request.Size); err != nil {
		return 3
	}
	if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(os.Getpid())), nil, 0o600); err != nil {
		return 3
	}
	for {
		time.Sleep(time.Hour)
	}
}

// cutWriter lets a worker's first write through, which is an answer's frame,
// then exits partway through the second, which is an attachment's bytes.
type cutWriter struct {
	out    io.Writer
	writes int
}

func (w *cutWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes == 1 {
		return w.out.Write(p)
	}
	_, _ = w.out.Write(p[:len(p)/2])
	os.Exit(9)
	return 0, nil
}

// workerCommand starts this test binary as a worker in mode. markers is
// hang's directory.
func workerCommand(mode, markers string) *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = []string{testutil.ParseWorkerEnv + "=" + mode, "MAILARKIV_TEST_MARKER_DIR=" + markers}
	return cmd
}

// fakeTimeoutSearch plays a search program that accepts open and index calls
// and answers timed_out to every search.
func fakeTimeoutSearch() int {
	hello := map[string]any{"type": "hello", "protocol": 2, "tantivy": "0.27.0", "schema_version": 1}
	_ = processing.WriteFrame(os.Stdout, hello)
	in := bufio.NewReader(os.Stdin)
	for {
		var req struct {
			ID int64  `json:"id"`
			Op string `json:"op"`
		}
		if err := processing.ReadFrame(in, &req); err != nil {
			return 0
		}
		if req.Op == "search" {
			_ = processing.WriteFrame(os.Stdout, map[string]any{"id": req.ID, "error": "timed_out"})
		} else {
			_ = processing.WriteFrame(os.Stdout, map[string]any{"id": req.ID, "ok": map[string]any{}})
		}
	}
}

// fakeSearchTimeoutProgram links this test binary under fakeSearchTimeoutName
// so search.Module can run it with an empty environment and no arguments.
func fakeSearchTimeoutProgram(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), fakeSearchTimeoutName)
	if err := os.Symlink(exe, path); err != nil {
		t.Fatal(err)
	}
	return path
}

// background runs fn until the test ends.
// It returns a function that stops fn early and waits for it.
func background(t *testing.T, fn func(context.Context)) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(ctx)
	}()
	stop := func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)
	return stop
}
