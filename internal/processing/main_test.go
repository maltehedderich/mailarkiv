package processing

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// The test binary is also the worker, as the server binary is in production.
// The modes other than 1 break the worker on purpose.
func TestMain(m *testing.M) {
	switch mode := os.Getenv("MAILARKIV_TEST_PARSE_WORKER"); mode {
	case "":
		if err := markInheritedCloseOnExec(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(m.Run())
	case "1":
		os.Exit(RunWorker(os.Stdin, os.Stdout))
	default:
		os.Exit(runBrokenWorker(mode, os.Getenv("MAILARKIV_TEST_DEATH_MARKER")))
	}
}

// markInheritedCloseOnExec keeps descriptors the tests inherited out of the
// workers they start. Whatever starts the tests can leave descriptors without
// close-on-exec, and every child gets those, so a worker would hold files the
// pool never gave it.
func markInheritedCloseOnExec() error {
	// /dev/fd lists this process's descriptors on Linux and macOS.
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		return fmt.Errorf("list inherited descriptors: %w", err)
	}
	for _, entry := range entries {
		if fd, err := strconv.Atoi(entry.Name()); err == nil && fd > 2 {
			syscall.CloseOnExec(fd)
		}
	}
	return nil
}

// exitDied is how a worker in a dying mode exits.
const exitDied = 7

// runBrokenWorker takes each request, then breaks as mode says: hang never
// answers, die exits, and die-once exits only if no worker has created
// marker yet, and otherwise answers. pause creates marker, then answers once
// marker.go exists, so a test can act while the worker holds a request.
func runBrokenWorker(mode, marker string) int {
	in := bufio.NewReader(os.Stdin)
	for {
		var request workerRequest
		if err := ReadFrame(in, &request); err != nil {
			return workerDone
		}
		original := make([]byte, request.Size)
		if _, err := io.ReadFull(in, original); err != nil {
			return workerBadRequest
		}
		switch mode {
		case "hang":
			for {
				time.Sleep(time.Hour)
			}
		case "die":
			return exitDied
		case "pause":
			if err := os.WriteFile(marker, nil, 0o600); err != nil {
				return workerBadRequest
			}
			for {
				if _, err := os.Stat(marker + ".go"); err == nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
		case "die-once":
			file, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err == nil {
				file.Close()
				return exitDied
			}
			if !errors.Is(err, fs.ErrExist) {
				return workerBadRequest
			}
		default:
			return workerBadRequest
		}
		if err := respond(os.Stdout, request, original); err != nil {
			return workerBadRequest
		}
	}
}

// testWorkerCommand starts this test binary as a worker, with nothing in its
// environment but the switch above.
func testWorkerCommand() *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = []string{"MAILARKIV_TEST_PARSE_WORKER=1"}
	return cmd
}

// modeWorkerCommand starts the nth worker in modes[n], and every worker after
// the last mode in that one. marker is die-once's file.
func modeWorkerCommand(marker string, modes ...string) func() *exec.Cmd {
	var mu sync.Mutex
	started := 0
	return func() *exec.Cmd {
		mu.Lock()
		mode := modes[min(started, len(modes)-1)]
		started++
		mu.Unlock()
		cmd := exec.Command(os.Args[0])
		cmd.Env = []string{"MAILARKIV_TEST_PARSE_WORKER=" + mode, "MAILARKIV_TEST_DEATH_MARKER=" + marker}
		return cmd
	}
}

// testLimit stands in for the 60 s limit, so a hung worker costs 2 s.
const testLimit = 2 * time.Second

func newTestPool(t *testing.T, size int, logger *slog.Logger) *Pool {
	t.Helper()
	return newTestPoolWith(t, size, testWorkerCommand, logger)
}

func newTestPoolWith(t *testing.T, size int, command func() *exec.Cmd, logger *slog.Logger) *Pool {
	t.Helper()
	pool, err := NewPool(size, testLimit, command, logger)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func plainFixture(t *testing.T, name string) []byte {
	t.Helper()
	original, err := os.ReadFile(filepath.Join("..", "mailparse", "testdata", "plain", name))
	if err != nil {
		t.Fatal(err)
	}
	return original
}

type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

// entries decodes the JSON log lines written so far.
func (b *lockedBuffer) entries(t *testing.T) []map[string]any {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	var entries []map[string]any
	for line := range strings.Lines(b.buffer.String()) {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		entries = append(entries, entry)
	}
	return entries
}

func newLogger() (*slog.Logger, *lockedBuffer) {
	log := &lockedBuffer{}
	return slog.New(slog.NewJSONHandler(log, nil)), log
}

func slogDiscard() *slog.Logger { return slog.New(slog.DiscardHandler) }
