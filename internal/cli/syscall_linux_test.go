package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// traceCall is one traced syscall: its name, the path it acts on, and for a
// write, the start of the data, or for an open, its flags.
type traceCall struct {
	line int
	name string
	path string
	data string
}

var (
	// "1234 fsync(7</data/tmp/up-1>) = 0", or the same line ending in
	// "<unfinished ...>" when another thread's call interrupts it. The start
	// line is enough, because one goroutine makes every call in capture order.
	fdCall = regexp.MustCompile(`^\d+\s+(fsync|fdatasync|syncfs|write)\(\d+<([^>]*)>(?:, "((?:[^"\\]|\\.)*)")?`)
	// "1234 openat(AT_FDCWD</cwd>, "/path", O_WRONLY|O_CREAT, 0600) = 7</path>"
	// and "1234 unlinkat(AT_FDCWD</cwd>, "/path", 0) = 0".
	pathCall = regexp.MustCompile(`^\d+\s+(openat|unlinkat|unlink)\([^"]*"((?:[^"\\]|\\.)*)"(?:, ([A-Z_|]+))?`)
	// "1234 renameat(AT_FDCWD</cwd>, "/old", AT_FDCWD</cwd>, "/new") = 0"
	renameCall = regexp.MustCompile(`^\d+\s+(rename|renameat|renameat2)\(`)
	quoted     = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)
)

func parseTrace(trace string) []traceCall {
	var calls []traceCall
	for i, line := range strings.Split(trace, "\n") {
		if match := fdCall.FindStringSubmatch(line); match != nil {
			calls = append(calls, traceCall{line: i + 1, name: match[1], path: match[2], data: match[3]})
			continue
		}
		if match := pathCall.FindStringSubmatch(line); match != nil {
			calls = append(calls, traceCall{line: i + 1, name: match[1], path: match[2], data: match[3]})
			continue
		}
		if match := renameCall.FindStringSubmatch(line); match != nil {
			paths := quoted.FindAllStringSubmatch(line, -1)
			if len(paths) >= 2 {
				calls = append(calls, traceCall{line: i + 1, name: match[1], path: paths[1][1]})
			}
		}
	}
	return calls
}

func isSync(c traceCall) bool   { return c.name == "fsync" || c.name == "fdatasync" }
func isRename(c traceCall) bool { return strings.HasPrefix(c.name, "rename") }

// traceStep is one call the trace must hold, in order.
type traceStep struct {
	name string
	is   func(traceCall) bool
	// once is set for calls that only this import makes. The first one in the
	// whole trace must be the one in order, so a stray early call fails.
	once bool
}

// traceImport runs the server under strace and imports content. seed, if any,
// changes the data directory before the server starts. It returns the data
// directory and the calls the import traced, with the server stopped.
func traceImport(t *testing.T, content []byte, seed func(dataDir string)) (string, []traceCall) {
	t.Helper()
	return traceServer(t, seed, nil, func(server *serverProcess, token string) { server.importMail(token, content) })
}

// traceServer is traceImport for anything done to the server. args are extra
// flags for serve.
func traceServer(t *testing.T, seed func(dataDir string), args []string, act func(server *serverProcess, token string)) (string, []traceCall) {
	t.Helper()
	stracePath, err := exec.LookPath("strace")
	if err != nil {
		t.Fatalf("this test needs strace: %v", err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(root, "data")
	traceFile := filepath.Join(root, "trace")
	createAdmin(t, dataDir)
	if seed != nil {
		seed(dataDir)
	}

	// -s 256 prints the rename's whole blob path and the response's status line.
	cmd := exec.Command(stracePath, append([]string{"-f", "-y", "-s", "256",
		"-e", "trace=fsync,fdatasync,rename,renameat,renameat2,write",
		"-o", traceFile,
		serverBinary, "serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0"}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	server := startProcess(t, cmd)

	act(server, signInOverHTTP(t, server.baseURL, adminAddress))
	stopServer(t, server)

	read, err := os.ReadFile(traceFile)
	if err != nil {
		t.Fatal(err)
	}
	return dataDir, parseTrace(string(read))
}

// assertTraceOrder checks that the calls hold every step, in the steps' order.
func assertTraceOrder(t *testing.T, calls []traceCall, steps []traceStep) {
	t.Helper()
	after := -1
	for _, step := range steps {
		found := -1
		for i, c := range calls {
			if !step.is(c) {
				continue
			}
			if i <= after {
				if step.once {
					t.Fatalf("%s at trace line %d comes before the step it must follow, at trace line %d", step.name, c.line, calls[after].line)
				}
				continue
			}
			found = i
			break
		}
		if found < 0 {
			t.Fatalf("no %s after trace line %d; traced calls:\n%s", step.name, lineOf(calls, after), describe(calls))
		}
		after = found
	}
}

func syncOf(path string) func(traceCall) bool {
	return func(c traceCall) bool { return isSync(c) && c.path == path }
}

// tempFileSync is the fsync of the upload's temp file.
func tempFileSync(dataDir string) traceStep {
	return traceStep{"fsync of tmp/up-…", func(c traceCall) bool {
		return isSync(c) && strings.HasPrefix(c.path, filepath.Join(dataDir, "tmp", "up-"))
	}, true}
}

// httpCreated is the answer that confirms an import.
var httpCreated = traceStep{"write of HTTP/1.1 201 on the socket", func(c traceCall) bool {
	return isSocketWrite(c) && strings.HasPrefix(c.data, "HTTP/1.1 201 ")
}, true}

// smtpStored is the reply that confirms a delivery. It is encrypted, so only
// its length tells it apart: a TLS 1.3 record of 37 bytes holds the 20 bytes
// of "250 2.0.0 Archived" with CR LF, and no other reply is as long.
var smtpStored = traceStep{"write of 250 2.0.0 Archived on the socket", func(c traceCall) bool {
	return isSocketWrite(c) && strings.HasPrefix(c.data, `\27\3\3\0%`)
}, true}

func isSocketWrite(c traceCall) bool {
	return c.name == "write" && (strings.HasPrefix(c.path, "socket:") || strings.HasPrefix(c.path, "TCP"))
}

// durableAfterBlob is what every path shares once the blob is in place: its
// directories, then the catalog, then the confirmation.
func durableAfterBlob(dataDir, hash string, confirmation traceStep) []traceStep {
	leaf := filepath.Dir(blobPath(dataDir, hash))
	return []traceStep{
		{"fsync of blobs/ab/cd", syncOf(leaf), true},
		{"fsync of blobs/ab", syncOf(filepath.Dir(leaf)), true},
		{"fsync of blobs", syncOf(filepath.Join(dataDir, "blobs")), true},
		{"fsync of the data dir", syncOf(dataDir), false},
		// Sign-in committed a session earlier, so this one isn't the first.
		{"fsync of catalog.db-wal", syncOf(filepath.Join(dataDir, "catalog.db-wal")), false},
		confirmation,
	}
}

// The confirmation of an import and of a delivery leaves only after the bytes,
// their directory entries, and the catalog commit are on disk.
func TestCaptureSyscallOrder(t *testing.T) {
	t.Run("new bytes", func(t *testing.T) {
		content := []byte("From: sender@example.test\r\nTo: admin@example.test\r\nSubject: Traced\r\n\r\nBody.\r\n")
		hash := testutil.SHA256Hex(content)

		dataDir, calls := traceImport(t, content, nil)

		blob := blobPath(dataDir, hash)
		steps := []traceStep{
			tempFileSync(dataDir),
			{"rename to blobs/ab/cd/<hash>", func(c traceCall) bool { return isRename(c) && c.path == blob }, true},
		}
		assertTraceOrder(t, calls, append(steps, durableAfterBlob(dataDir, hash, httpCreated)...))
	})

	t.Run("a delivery", func(t *testing.T) {
		content := []byte("From: sender@example.test\r\nTo: admin@example.test\r\nSubject: Traced delivery\r\n\r\nBody.\r\n")
		hash := testutil.SHA256Hex(content)

		dataDir, calls := traceServer(t, nil, []string{"--smtp-listen", "127.0.0.1:0"}, func(server *serverProcess, token string) {
			source := server.addSMTPSource(token, "Postfix")
			replies := testutil.DeliverSMTP(t, smtpAddress(t, server, "temporary"), "", []string{testutil.SMTPAddress(source.Address)}, content)
			if replies.Message != smtpArchived {
				t.Fatalf("the delivery got %q, want %q", replies.Message, smtpArchived)
			}
		})

		blob := blobPath(dataDir, hash)
		steps := []traceStep{
			tempFileSync(dataDir),
			{"rename to blobs/ab/cd/<hash>", func(c traceCall) bool { return isRename(c) && c.path == blob }, true},
		}
		assertTraceOrder(t, calls, append(steps, durableAfterBlob(dataDir, hash, smtpStored)...))
	})

	// A crash can leave a blob visible but not yet durable. Before the catalog
	// entry that depends on it commits, capture must make it durable.
	t.Run("reused blob", func(t *testing.T) {
		content := []byte("From: sender@example.test\r\nTo: admin@example.test\r\nSubject: Reused\r\n\r\nBody.\r\n")
		hash := testutil.SHA256Hex(content)

		dataDir, calls := traceImport(t, content, func(dataDir string) { seedBlob(t, dataDir, content) })

		blob := blobPath(dataDir, hash)
		steps := []traceStep{
			tempFileSync(dataDir),
			{"fsync of the stored blob", syncOf(blob), true},
		}
		assertTraceOrder(t, calls, append(steps, durableAfterBlob(dataDir, hash, httpCreated)...))
		for _, c := range calls {
			if isRename(c) && c.path == blob {
				t.Errorf("trace line %d renames over a blob that already matched", c.line)
			}
		}
	})
}

func lineOf(calls []traceCall, index int) int {
	if index < 0 {
		return 0
	}
	return calls[index].line
}

func describe(calls []traceCall) string {
	var out strings.Builder
	for _, c := range calls {
		if c.name == "write" && !strings.HasPrefix(c.data, "HTTP/") {
			continue
		}
		fmt.Fprintf(&out, "%5d %s %s %.20q\n", c.line, c.name, c.path, c.data)
	}
	return out.String()
}

// The report reaches stdout only after the original, its directory entries,
// and the catalog commit are on disk.
func TestImportSyscallOrder(t *testing.T) {
	stracePath, err := exec.LookPath("strace")
	if err != nil {
		t.Fatalf("this test needs strace: %v", err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(root, "data")
	createAdmin(t, dataDir)
	content := []byte("From: sender@example.test\r\nTo: admin@example.test\r\nSubject: Traced import\r\n\r\nBody.\r\n")
	archivePath := filepath.Join(root, "traced.tar.gz")
	if err := os.WriteFile(archivePath, testutil.NewTar(t).File("traced.eml", content).GzipBytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	traceFile := filepath.Join(root, "trace")
	stdoutPath := filepath.Join(root, "stdout")
	stdout, err := os.Create(stdoutPath)
	if err != nil {
		t.Fatal(err)
	}
	defer stdout.Close()

	ctx, cancel := context.WithTimeout(context.Background(), processTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, stracePath, "-f", "-y", "-s", "256",
		"-e", "trace=fsync,fdatasync,rename,renameat,renameat2,write",
		"-o", traceFile,
		serverBinary, "import", "--data-dir", dataDir, "--source", importLabel, archivePath)
	cmd.Stdout = stdout
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the traced import: %v\n%s", err, stderr.String())
	}

	read, err := os.ReadFile(traceFile)
	if err != nil {
		t.Fatal(err)
	}
	calls := parseTrace(string(read))
	blob := blobPath(dataDir, testutil.SHA256Hex(content))
	leaf := filepath.Dir(blob)
	assertTraceOrder(t, calls, []traceStep{
		tempFileSync(dataDir),
		{"rename to blobs/ab/cd/<hash>", func(c traceCall) bool { return isRename(c) && c.path == blob }, true},
		{"fsync of blobs/ab/cd", syncOf(leaf), true},
		{"fsync of blobs/ab", syncOf(filepath.Dir(leaf)), true},
		{"fsync of blobs", syncOf(filepath.Join(dataDir, "blobs")), true},
		{"fsync of the data dir", syncOf(dataDir), false},
		{"fsync of catalog.db-wal", syncOf(filepath.Join(dataDir, "catalog.db-wal")), false},
		{"write of the report to stdout", func(c traceCall) bool {
			return c.name == "write" && c.path == stdoutPath && strings.HasPrefix(c.data, "Imported:")
		}, true},
	})
	if report, err := os.ReadFile(stdoutPath); err != nil || string(report) != counts(1, 0, 0) {
		t.Errorf("stdout = %q, %v; want %q", report, err, counts(1, 0, 0))
	}
}

// Parse workers that hang never hold up capture. Imports and a sync still
// store their messages, which wait unprocessed, and SIGTERM ends the server
// and its hung workers inside the grace period.
func TestHungWorkers(t *testing.T) {
	double, caFile := newProcessDouble(t)
	received := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	collected := []byte("From: ben@example.test\r\nSubject: Abgeholt\r\n\r\nAus dem Postfach\r\n")
	if _, err := double.AddMessage("INBOX", collected, received); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(t.TempDir(), "data")
	keyPath := createKey(t, dataDir)
	createAdmin(t, dataDir)
	server := startServerWith(t, serverOpts{
		dataDir: dataDir,
		keyFile: keyPath,
		caFile:  caFile,
		faults:  "parse-worker=hang",
	})
	token := signInOverHTTP(t, server.baseURL, adminAddress)

	imported := server.importMail(token, plainFixture(t, "html-only.eml"))
	source := server.addSource(token, sourceRequest(t, double, "INBOX"))
	if sync := server.waitForSuccessAfter(token, source, ""); sync.LastSuccess.Archived != 1 {
		t.Fatalf("the sync archived %d, want 1", sync.LastSuccess.Archived)
	}

	// A working worker reads either message in milliseconds, so after a
	// second only a hang leaves them waiting.
	time.Sleep(time.Second)
	items, total := server.messages(token)
	if total != 2 {
		t.Fatalf("the list holds %d messages, want 2", total)
	}
	for _, item := range items {
		if item.Processing != "not_processed" {
			t.Errorf("message %d is %s, want not_processed", item.ID, item.Processing)
		}
	}
	if items[0].ID != imported && items[1].ID != imported {
		t.Errorf("the list %+v lacks the imported message %d", items, imported)
	}

	children := childProcesses(t, server.cmd.Process.Pid)
	workers := 0
	for _, child := range children {
		if len(child.args) == 2 && child.args[1] == "parse-worker" {
			workers++
		}
	}
	// Two for processing and two for the message view.
	if workers != 4 {
		t.Fatalf("the server's children are %+v, want four parse workers", children)
	}

	started := time.Now()
	code := server.stop(syscall.SIGTERM)
	elapsed := time.Since(started)
	if code != 0 {
		t.Errorf("exit code = %d, want 0:\n%s", code, server.stderr())
	}
	if elapsed > shutdownLimit {
		t.Errorf("the server took %s to exit, want at most %s", elapsed, shutdownLimit)
	}
	for _, child := range children {
		if isAlive(child.pid) {
			t.Errorf("child %d %v still runs after the server exited", child.pid, child.args)
		}
	}
}

// parse-worker is for the server alone. Started from a terminal, it refuses,
// and the usage text doesn't name it.
func TestParseWorkerRefusesATerminal(t *testing.T) {
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer ptmx.Close()
	if err := unix.IoctlSetPointerInt(int(ptmx.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	number, err := unix.IoctlGetInt(int(ptmx.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	terminal, err := os.OpenFile("/dev/pts/"+strconv.Itoa(number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()

	ctx, cancel := context.WithTimeout(context.Background(), processTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, serverBinary, "parse-worker")
	cmd.Stdin = terminal
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		t.Fatal("parse-worker on a terminal didn't exit")
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != exitBadArgs {
		t.Errorf("parse-worker on a terminal: %v, want exit %d", err, exitBadArgs)
	}
	if stderr.String() != usage {
		t.Errorf("stderr = %q, want the usage text", stderr.String())
	}
	if strings.Contains(usage, "parse-worker") {
		t.Error("the usage text names parse-worker")
	}
}

// The search process talks to the server only through its standard input and
// output, so it holds no socket another host account could connect to. Every
// file it has open is a pipe, /dev/null, or a file in the data directory.
func TestSearchProcessHasNoAddress(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	server.importMail(token, plainFixture(t, "html-only.eml"))
	// A search that finds the message means the index is open and has
	// committed, so the process holds every file it keeps.
	server.waitForSearch(token, "quartals")

	resolved, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	fdDir := filepath.Join("/proc", strconv.Itoa(server.searchProcess()), "fd")
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatalf("%s lists no open files", fdDir)
	}
	for _, entry := range entries {
		target, err := os.Readlink(filepath.Join(fdDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case strings.HasPrefix(target, "pipe:"), target == "/dev/null":
		case target == resolved, strings.HasPrefix(target, resolved+"/"):
		default:
			t.Errorf("descriptor %s is %s, want a pipe, /dev/null, or a file under %s", entry.Name(), target, resolved)
		}
	}
}

// SIGTERM ends the search process and the parse workers inside the grace
// period, and the server leaves no child process behind.
func TestShutdownWithSearchRunning(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	server.importMail(token, plainFixture(t, "html-only.eml"))
	server.waitForSearch(token, "quartals")

	children := childProcesses(t, server.cmd.Process.Pid)
	workers, searchProcesses := 0, 0
	for _, child := range children {
		switch {
		case len(child.args) == 2 && filepath.Base(child.args[0]) == "mailarkiv" && child.args[1] == "parse-worker":
			workers++
		case len(child.args) == 1 && filepath.Base(child.args[0]) == "mailarkiv-search":
			searchProcesses++
		}
	}
	// Two parse workers for processing and two for the message view.
	if len(children) != 5 || workers != 4 || searchProcesses != 1 {
		t.Fatalf("the server's children are %+v, want four parse workers and one search process", children)
	}

	started := time.Now()
	code := server.stop(syscall.SIGTERM)
	elapsed := time.Since(started)
	if code != 0 {
		t.Errorf("exit code = %d, want 0:\n%s", code, server.stderr())
	}
	if elapsed > shutdownLimit {
		t.Errorf("the server took %s to exit, want at most %s", elapsed, shutdownLimit)
	}
	for _, child := range children {
		if isAlive(child.pid) {
			t.Errorf("child %d %v still runs after the server exited", child.pid, child.args)
		}
	}
}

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

// childProcess is a process whose parent was the server.
type childProcess struct {
	pid  int
	args []string
}

// childProcesses lists pid's children from /proc.
func childProcesses(t *testing.T, pid int) []childProcess {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	var children []childProcess
	for _, entry := range entries {
		child, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			continue // It has exited.
		}
		// The name in parentheses can hold spaces, so the fields start after
		// its last ')': state, then the parent's ID.
		fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
		if len(fields) < 2 || fields[1] != strconv.Itoa(pid) {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil {
			continue
		}
		children = append(children, childProcess{pid: child, args: strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")})
	}
	return children
}

// isAlive reports whether pid names a process, a zombie included.
func isAlive(pid int) bool {
	return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

// traceCLI runs the binary under strace with the calls in trace, and returns
// the calls and what it wrote to stdout, which goes to a file so its writes
// show in the trace.
func traceCLI(t *testing.T, root, trace string, stdin []byte, args ...string) ([]traceCall, string) {
	t.Helper()
	stracePath, err := exec.LookPath("strace")
	if err != nil {
		t.Fatalf("this test needs strace: %v", err)
	}
	traceFile := filepath.Join(root, "trace")
	stdoutPath := filepath.Join(root, "stdout")
	stdout, err := os.Create(stdoutPath)
	if err != nil {
		t.Fatal(err)
	}
	defer stdout.Close()
	ctx, cancel := context.WithTimeout(context.Background(), processTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, stracePath, append([]string{"-f", "-y", "-s", "256", "-e", "trace=" + trace, "-o", traceFile, serverBinary}, args...)...)
	cmd.Stdout = stdout
	cmd.Stdin = bytes.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the traced command: %v\n%s", err, stderr.String())
	}
	read, err := os.ReadFile(traceFile)
	if err != nil {
		t.Fatal(err)
	}
	return parseTrace(string(read)), stdoutPath
}

// The report says the backup is done only once the file and its directory
// entry are on disk.
func TestBackupSyscallOrder(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataDir, _ := seedArchive(t, 2, "x")
	outputs := filepath.Join(root, "backups")
	if err := os.Mkdir(outputs, 0o700); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(outputs, "backup.tar")

	calls, stdoutPath := traceCLI(t, root, "fsync,fdatasync,write", nil, "backup", "--data-dir", dataDir, "--output", output)

	assertTraceOrder(t, calls, []traceStep{
		{"fsync of the backup file", syncOf(output), true},
		{"fsync of its directory", syncOf(outputs), true},
		{"write of the report to stdout", func(c traceCall) bool {
			return c.name == "write" && c.path == filepath.Join(root, "stdout") && strings.HasPrefix(c.data, "Messages in catalog:")
		}, true},
	})
	if report, err := os.ReadFile(stdoutPath); err != nil || !strings.HasPrefix(string(report), "Messages in catalog: 2\n") {
		t.Errorf("stdout = %q, %v; want the report", report, err)
	}
}

// The marker is on disk before the first original is written, and it goes
// only once everything restored is on disk.
func TestRestoreSyscallOrder(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataDir, _ := seedArchive(t, 2, "x")
	backup, err := os.ReadFile(backupFile(t, dataDir))
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "restored")
	marker := filepath.Join(target, ".restore-in-progress")

	calls, _ := traceCLI(t, root, "fsync,fdatasync,syncfs,write,openat,unlinkat,unlink", backup, "restore", "--data-dir", target, "--stdin")

	// Without syncfs, the fallback fsyncs each file, the catalog last but
	// one, and the target directory last.
	var flushed traceStep
	if slices.ContainsFunc(calls, func(c traceCall) bool { return c.name == "syncfs" }) {
		flushed = traceStep{"syncfs of the target", func(c traceCall) bool { return c.name == "syncfs" && c.path == target }, true}
	} else {
		flushed = traceStep{"fsync of each blob directory", syncOf(filepath.Join(target, "blobs")), true}
	}
	assertTraceOrder(t, calls, []traceStep{
		{"write of the marker", func(c traceCall) bool { return c.name == "write" && c.path == marker }, true},
		{"fsync of the marker", syncOf(marker), true},
		{"fsync of the target", syncOf(target), true},
		{"open of the first original", func(c traceCall) bool {
			return c.name == "openat" && strings.HasPrefix(c.path, filepath.Join(target, "blobs")+"/") && strings.Contains(c.data, "O_CREAT")
		}, true},
		{"fsync of the catalog", syncOf(filepath.Join(target, "catalog.db")), true},
		flushed,
		{"unlink of the marker", func(c traceCall) bool { return strings.HasPrefix(c.name, "unlink") && c.path == marker }, true},
		{"fsync of the target", syncOf(target), false},
	})
}
