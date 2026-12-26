package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// processTimeout bounds every wait on the real binary, so a hung server fails
// its test instead of holding the whole run.
const processTimeout = 30 * time.Second

// shutdownLimit is the 5 second grace period plus room for a busy machine.
const shutdownLimit = 8 * time.Second

const (
	adminAddress    = "admin@example.test"
	accountPassword = "correct horse battery"
)

// serverBinary is the real binary, built once by TestMain. faultsBinary is the
// same program built with -tags faults, which obeys MAILARKIV_FAULTS. Each
// sits in its own directory beside the matching search program, the way a
// build ships them.
var (
	serverBinary string
	faultsBinary string
)

func TestMain(m *testing.M) {
	if os.Getenv(extendedEnv) != "" {
		Main(extendForTest)
	}
	os.Exit(buildAndRun(m))
}

func buildAndRun(m *testing.M) int {
	// Children inherit this mask. A binary that stopped setting its own would
	// then create world-readable files, and the tests would see them.
	syscall.Umask(0o022)
	// Isolate process tests from a key file set in the caller's environment.
	_ = os.Unsetenv(keyFileEnv)

	root, err := testutil.FindRepoRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "find the repository root: %v\n", err)
		return 1
	}
	dir, err := os.MkdirTemp("", "mailarkiv-binary-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create the binary directory: %v\n", err)
		return 1
	}
	defer os.RemoveAll(dir)

	serverBinary = filepath.Join(dir, "default", "mailarkiv")
	faultsBinary = filepath.Join(dir, "faults", "mailarkiv")
	// The two builds share nothing but Go's build cache, so they run at once.
	builds := []struct {
		output string
		tags   []string
		search string
	}{
		{serverBinary, nil, filepath.Join(root, "bin", "mailarkiv-search")},
		{faultsBinary, []string{"-tags", "faults"}, filepath.Join(root, "bin", "faults", "mailarkiv-search")},
	}
	failures := make([]error, len(builds))
	var built sync.WaitGroup
	for i, build := range builds {
		built.Go(func() {
			if err := os.Mkdir(filepath.Dir(build.output), 0o700); err != nil {
				failures[i] = fmt.Errorf("create the binary directory: %w", err)
				return
			}
			args := append(append([]string{"build"}, build.tags...), "-o", build.output, "../../cmd/mailarkiv")
			cmd := exec.Command("go", args...)
			// The same settings as `mise run server:build`, so tests run what ships.
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
			if output, err := cmd.CombinedOutput(); err != nil {
				failures[i] = fmt.Errorf("go %v: %w\n%s", args, err, output)
				return
			}
			if err := placeBinary(build.search, filepath.Join(filepath.Dir(build.output), "mailarkiv-search")); err != nil {
				failures[i] = fmt.Errorf("%w; mise run server:test builds the search programs first", err)
			}
		})
	}
	built.Wait()
	if err := errors.Join(failures...); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return m.Run()
}

// placeBinary puts the executable at from at to, as a hard link when both are
// on one file system. A copy holds the new file open for writing, and on Linux
// a parallel test that forks meanwhile passes that handle to its child, so
// starting the copy can fail with "text file busy" (golang.org/issue/22315).
func placeBinary(from, to string) error {
	if err := os.Link(from, to); err == nil {
		return nil
	}
	content, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, content, 0o755)
}

// serverOpts configures how startServerWith launches the server binary.
type serverOpts struct {
	dataDir string
	// binary overrides the binary path. Empty selects faultsBinary when
	// faults or searchFaults is set, and serverBinary otherwise.
	binary string
	// withoutSearch copies binary into an isolated directory with no
	// mailarkiv-search beside it.
	withoutSearch bool
	// keyFile passes --key-file when non-empty.
	keyFile string
	// caFile sets SSL_CERT_FILE when non-empty.
	caFile       string
	faults       string
	searchFaults string
	// args are extra flags appended after --data-dir and --listen.
	args []string
	// env are extra KEY=VALUE entries added to the environment.
	env []string
}

// serverProcess is a running binary and the stderr it has written so far.
type serverProcess struct {
	t       *testing.T
	cmd     *exec.Cmd
	baseURL string

	mu      sync.Mutex
	lines   []string
	scanned chan struct{} // Closed when stderr ends.
	waited  bool

	// group sends signals to the whole process group. strace needs it: in its
	// -o FILE PROG mode it blocks fatal signals, so only the server gets them.
	group bool
}

// startServer runs the default binary on a free port and returns once it
// listens. Port 0 lets the kernel choose, so no other process can take the
// port between finding it and using it. The server logs the address it got.
func startServer(t *testing.T, dataDir string) *serverProcess {
	t.Helper()
	return startServerWith(t, serverOpts{dataDir: dataDir})
}

// startServerWith starts a server configured by opts and returns once it
// listens.
func startServerWith(t *testing.T, opts serverOpts) *serverProcess {
	t.Helper()
	binary := opts.binary
	if binary == "" {
		if opts.faults != "" || opts.searchFaults != "" {
			binary = faultsBinary
		} else {
			binary = serverBinary
		}
	}
	if opts.withoutSearch {
		alone := filepath.Join(t.TempDir(), "mailarkiv")
		if err := placeBinary(binary, alone); err != nil {
			t.Fatal(err)
		}
		binary = alone
	}
	args := []string{"serve", "--data-dir", opts.dataDir, "--listen", "127.0.0.1:0"}
	if opts.keyFile != "" {
		args = append(args, "--key-file", opts.keyFile)
	}
	args = append(args, opts.args...)

	cmd := exec.Command(binary, args...)
	env := append([]string{}, opts.env...)
	if opts.caFile != "" {
		env = append(env, "SSL_CERT_FILE="+opts.caFile)
	}
	if opts.faults != "" {
		env = append(env, "MAILARKIV_FAULTS="+opts.faults)
	}
	if opts.searchFaults != "" {
		env = append(env, "MAILARKIV_SEARCH_FAULTS="+opts.searchFaults)
	}
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	return startProcess(t, cmd)
}

// startProcess starts cmd, which runs the server, and returns once it listens.
// A cmd that sets Setpgid gets its signals as a process group.
func startProcess(t *testing.T, cmd *exec.Cmd) *serverProcess {
	t.Helper()
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	p := &serverProcess{t: t, cmd: cmd, scanned: make(chan struct{})}
	p.group = cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid
	t.Cleanup(p.cleanUp)

	listening := make(chan string, 1)
	go p.scan(stderr, listening)

	select {
	case address := <-listening:
		p.baseURL = "http://" + address
	case <-p.scanned:
		t.Fatalf("the server exited before listening:\n%s", p.stderr())
	case <-time.After(processTimeout):
		t.Fatalf("the server didn't listen within %s:\n%s", processTimeout, p.stderr())
	}
	return p
}

func (p *serverProcess) scan(stderr io.Reader, listening chan<- string) {
	defer close(p.scanned)
	scanner := bufio.NewScanner(stderr)
	for scanner.Scan() {
		line := scanner.Text()
		p.mu.Lock()
		p.lines = append(p.lines, line)
		p.mu.Unlock()

		var entry struct {
			Msg  string `json:"msg"`
			Addr string `json:"addr"`
		}
		if json.Unmarshal([]byte(line), &entry) == nil && entry.Msg == msgListening {
			listening <- entry.Addr
		}
	}
}

func (p *serverProcess) stderr() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.lines, "\n")
}

// stop sends the signal and returns the exit code.
func (p *serverProcess) stop(signal syscall.Signal) int {
	p.t.Helper()
	if err := p.signal(signal); err != nil {
		p.t.Fatal(err)
	}
	select {
	case <-p.scanned:
	case <-time.After(processTimeout):
		p.t.Fatalf("the server didn't exit within %s:\n%s", processTimeout, p.stderr())
	}
	return p.wait()
}

func (p *serverProcess) wait() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.waited {
		p.waited = true
		// A non-zero exit is an error here, and the exit code below reports it.
		_ = p.cmd.Wait()
	}
	return p.cmd.ProcessState.ExitCode()
}

func (p *serverProcess) cleanUp() {
	p.mu.Lock()
	waited := p.waited
	p.mu.Unlock()
	if waited {
		return
	}
	_ = p.signal(syscall.SIGKILL)
	<-p.scanned
	p.wait()
}

func (p *serverProcess) signal(signal syscall.Signal) error {
	if p.group {
		return syscall.Kill(-p.cmd.Process.Pid, signal)
	}
	return p.cmd.Process.Signal(signal)
}

func stopServer(t *testing.T, server *serverProcess) {
	t.Helper()
	if code := server.stop(syscall.SIGTERM); code != 0 {
		t.Fatalf("exit = %d, want 0:\n%s", code, server.stderr())
	}
}

// get answers with the response and its body. The client has a timeout, like
// every network call in this project.
func (p *serverProcess) get(path string) (*http.Response, string) {
	p.t.Helper()
	client := &http.Client{Timeout: 10 * time.Second}
	response, err := client.Get(p.baseURL + path)
	if err != nil {
		p.t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		p.t.Fatal(err)
	}
	return response, string(body)
}

// request sends one request with the session token as its cookie, sent by
// hand, because net/http/cookiejar withholds Secure cookies over plain HTTP.
// An empty token sends no cookie.
func (p *serverProcess) request(method, path, body, token string) (*http.Response, string) {
	p.t.Helper()
	request, err := http.NewRequest(method, p.baseURL+path, strings.NewReader(body))
	if err != nil {
		p.t.Fatal(err)
	}
	if token != "" {
		request.Header.Set("Cookie", "__Host-mailarkiv_session="+token)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		p.t.Fatal(err)
	}
	defer response.Body.Close()
	read, err := io.ReadAll(response.Body)
	if err != nil {
		p.t.Fatal(err)
	}
	return response, string(read)
}

// cliOpts configures a short-lived invocation of the mailarkiv binary.
type cliOpts struct {
	// binary overrides the binary path. Empty selects faultsBinary when
	// faults is set, and serverBinary otherwise.
	binary string
	args   []string
	stdin  string
	env    []string
	faults string
}

// cliResult holds the outcome of one runCLI call.
type cliResult struct {
	code   int
	stdout string
	stderr string
	state  *os.ProcessState
}

// runCLI runs the mailarkiv binary until it exits by itself and returns its
// exit code, outputs, and process state.
func runCLI(t *testing.T, opts cliOpts) cliResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), processTimeout)
	defer cancel()

	binary := opts.binary
	if binary == "" {
		if opts.faults != "" {
			binary = faultsBinary
		} else {
			binary = serverBinary
		}
	}
	cmd := exec.CommandContext(ctx, binary, opts.args...)
	cmd.Stdin = strings.NewReader(opts.stdin)
	env := append([]string{}, opts.env...)
	if opts.faults != "" {
		env = append(env, "MAILARKIV_FAULTS="+opts.faults)
	}
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("mailarkiv %v didn't exit within %s:\n%s", opts.args, processTimeout, stderr.String())
	}
	if _, ok := errors.AsType[*exec.ExitError](err); err != nil && !ok {
		t.Fatalf("mailarkiv %v: %v", opts.args, err)
	}
	return cliResult{
		code:   cmd.ProcessState.ExitCode(),
		stdout: stdout.String(),
		stderr: stderr.String(),
		state:  cmd.ProcessState,
	}
}

// logEntries parses stderr as JSON lines, and any other line fails the test.
func logEntries(t *testing.T, stderr string) []map[string]any {
	t.Helper()
	var entries []map[string]any
	for line := range strings.Lines(stderr) {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("stderr line isn't JSON: %q: %v", line, err)
		}
		entries = append(entries, entry)
	}
	return entries
}

// logLines returns the log lines with msg, parsed.
func (p *serverProcess) logLines(msg string) []map[string]any {
	var found []map[string]any
	for line := range strings.Lines(p.stderr()) {
		var entry map[string]any
		if json.Unmarshal([]byte(line), &entry) == nil && entry["msg"] == msg {
			found = append(found, entry)
		}
	}
	return found
}

// waitForLogLine waits until a log line has msg and returns it.
func (p *serverProcess) waitForLogLine(msg string) map[string]any {
	p.t.Helper()
	deadline := time.Now().Add(2 * processTimeout)
	for {
		if lines := p.logLines(msg); len(lines) > 0 {
			return lines[0]
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("no %q line within %s:\n%s", msg, 2*processTimeout, p.stderr())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// waitForState waits until the latest search state line has these states.
func (p *serverProcess) waitForState(search, indexing string) {
	p.t.Helper()
	deadline := time.Now().Add(2 * processTimeout)
	for {
		if lines := p.logLines("search state"); len(lines) > 0 {
			last := lines[len(lines)-1]
			if last["state"] == search && last["indexing"] == indexing {
				return
			}
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("search and indexing weren't %s and %s within %s:\n%s", search, indexing, 2*processTimeout, p.stderr())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// waitForKill waits for a fault to stop the process and fails the test unless
// SIGKILL is what ended it.
func (p *serverProcess) waitForKill() {
	p.t.Helper()
	select {
	case <-p.scanned:
	case <-time.After(processTimeout):
		p.t.Fatalf("the server didn't die within %s:\n%s", processTimeout, p.stderr())
	}
	p.wait()
	assertKilled(p.t, p.cmd.ProcessState, p.stderr())
}

// runFaultsUntilKilled runs the faults binary for a fault that fires before the
// server listens, and returns once SIGKILL has ended it.
func runFaultsUntilKilled(t *testing.T, dataDir, faults string) {
	t.Helper()
	res := runCLI(t, cliOpts{
		faults: faults,
		args:   []string{"serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0"},
	})
	assertKilled(t, res.state, res.stderr)
}

func assertKilled(t *testing.T, state *os.ProcessState, stderr string) {
	t.Helper()
	status, ok := state.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatalf("the process ended with %s, want SIGKILL:\n%s", state, stderr)
	}
}

// createAdmin creates the account these tests sign in with, through the CLI.
func createAdmin(t *testing.T, dataDir string) {
	t.Helper()
	res := runCLI(t, cliOpts{
		stdin: accountPassword + "\n",
		args:  []string{"account", "create", "--data-dir", dataDir, adminAddress},
	})
	if res.code != 0 {
		t.Fatalf("account create = %d: %s", res.code, res.stderr)
	}
}

// faultMail is a small synthetic message.
func faultMail(subject string) []byte {
	return []byte("From: sender@example.test\r\nTo: admin@example.test\r\nSubject: " + subject + "\r\n\r\nBody.\r\n")
}

// plainFixture reads one of the synthetic messages processing is tested with.
func plainFixture(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", "internal", "mailparse", "testdata", "plain", name))
	if err != nil {
		t.Fatal(err)
	}
	return content
}

// blobPath locates an original using only its content hash.
func blobPath(dataDir, hash string) string {
	return filepath.Join(dataDir, "blobs", hash[0:2], hash[2:4], hash)
}

// seedBlob writes a stored original directly, the way one is left by a crash
// after the rename, and returns its hash.
func seedBlob(t *testing.T, dataDir string, content []byte) string {
	t.Helper()
	hash := testutil.SHA256Hex(content)
	path := blobPath(dataDir, hash)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return hash
}

// seedTempFile leaves a file in tmp/, the way a crash during an upload does.
func seedTempFile(t *testing.T, dataDir string) {
	t.Helper()
	tmp := filepath.Join(dataDir, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "up-leftover"), []byte("Subject: part of a"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// tempFiles names the entries in tmp/.
func tempFiles(t *testing.T, dataDir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dataDir, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func assertNoTempFiles(t *testing.T, dataDir string) {
	t.Helper()
	if names := tempFiles(t, dataDir); len(names) != 0 {
		t.Errorf("tmp/ holds %v, want nothing", names)
	}
}

// waitForTempFile returns the name of the file in tmp/ once one appears.
func waitForTempFile(t *testing.T, dataDir string) string {
	t.Helper()
	deadline := time.Now().Add(processTimeout)
	for time.Now().Before(deadline) {
		if names := tempFiles(t, dataDir); len(names) == 1 {
			return names[0]
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no temp file appeared within %s", processTimeout)
	return ""
}

// blobFiles lists every file under blobs/, relative to it, in a fixed order.
func blobFiles(t *testing.T, dataDir string) []string {
	t.Helper()
	blobs := filepath.Join(dataDir, "blobs")
	found := []string{}
	err := filepath.WalkDir(blobs, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			relative, err := filepath.Rel(blobs, path)
			if err != nil {
				return err
			}
			found = append(found, relative)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// assertOneBlob checks that blobs/ holds this one file with exactly these bytes.
func assertOneBlob(t *testing.T, dataDir string, content []byte) {
	t.Helper()
	if blobs := blobFiles(t, dataDir); len(blobs) != 1 {
		t.Errorf("blobs/ holds %v, want one file", blobs)
	}
	stored, err := os.ReadFile(blobPath(dataDir, testutil.SHA256Hex(content)))
	if err != nil {
		t.Fatalf("the stored original: %v", err)
	}
	if !bytes.Equal(stored, content) {
		t.Errorf("the stored original differs from the imported bytes (%d bytes, want %d)", len(stored), len(content))
	}
}

// importAttempt is what a client saw for one import. A non-nil err means it got
// no complete answer.
type importAttempt struct {
	status int
	body   string
	err    error
}

// tryImport imports content, optionally with a MailArkiv-File-Name header, and
// returns whatever happens, for cases where the server may die or refuse it.
func (p *serverProcess) tryImport(token string, content []byte, fileName ...string) importAttempt {
	name := ""
	if len(fileName) > 0 {
		name = fileName[0]
	}
	return sendImport(p.baseURL, token, bytes.NewReader(content), name)
}

// importMail imports content, fails unless the server answers 201 Created, and
// returns the new message's ID.
func (p *serverProcess) importMail(token string, content []byte, fileName ...string) int64 {
	p.t.Helper()
	attempt := p.tryImport(token, content, fileName...)
	if attempt.err != nil || attempt.status != http.StatusCreated {
		p.t.Fatalf("import = %d %s, %v; want 201", attempt.status, attempt.body, attempt.err)
	}
	answer := parseImportAnswer(p.t, attempt.body)
	if answer.Message == nil {
		p.t.Fatalf("the import answer holds no message: %s", attempt.body)
	}
	return answer.Message.ID
}

func sendImport(baseURL, token string, body io.Reader, fileName string) importAttempt {
	request, err := http.NewRequest(http.MethodPost, baseURL+"/api/imports", body)
	if err != nil {
		return importAttempt{err: err}
	}
	// Sent by hand: net/http/cookiejar withholds Secure cookies over plain HTTP.
	request.Header.Set("Cookie", "__Host-mailarkiv_session="+token)
	if fileName != "" {
		request.Header.Set("MailArkiv-File-Name", url.PathEscape(fileName))
	}
	response, err := processClient.Do(request)
	if err != nil {
		return importAttempt{err: err}
	}
	defer response.Body.Close()
	read, err := io.ReadAll(response.Body)
	return importAttempt{status: response.StatusCode, body: string(read), err: err}
}

// stalledUpload is a chunked import that has stopped sending, so the server is
// in the middle of reading it.
type stalledUpload struct {
	t      *testing.T
	writer *io.PipeWriter
	result chan importAttempt
}

// startStalledUpload begins a chunked import and sends first. It must be longer
// than the 4 KiB file check, or the server creates no temp file.
func startStalledUpload(t *testing.T, baseURL, token string, first []byte) *stalledUpload {
	t.Helper()
	reader, writer := io.Pipe()
	upload := &stalledUpload{t: t, writer: writer, result: make(chan importAttempt, 1)}
	t.Cleanup(func() { writer.CloseWithError(errors.New("the test ended")) })
	go func() { upload.result <- sendImport(baseURL, token, reader, "") }()
	upload.send(first)
	return upload
}

func (u *stalledUpload) send(p []byte) {
	u.t.Helper()
	if _, err := u.writer.Write(p); err != nil {
		u.t.Fatalf("send the upload's bytes: %v", err)
	}
}

// finish sends the end of the body and returns what the client saw.
func (u *stalledUpload) finish() importAttempt {
	u.t.Helper()
	if err := u.writer.Close(); err != nil {
		u.t.Fatal(err)
	}
	return u.wait()
}

// abandon stops sending and returns what the client saw. The transport reports a
// lost connection only once its request body has ended, so this ends it first.
func (u *stalledUpload) abandon() importAttempt {
	u.t.Helper()
	u.writer.CloseWithError(errors.New("the test stopped sending"))
	return u.wait()
}

func (u *stalledUpload) wait() importAttempt {
	u.t.Helper()
	select {
	case attempt := <-u.result:
		return attempt
	case <-time.After(processTimeout):
		u.t.Fatalf("the upload got no result within %s", processTimeout)
		return importAttempt{}
	}
}

// listedMessage is a message as the API contract writes it.
type listedMessage struct {
	ID               int64  `json:"id"`
	ContentHash      string `json:"content_hash"`
	Size             int64  `json:"size"`
	ObservationCount int    `json:"observation_count"`
	Processing       string `json:"processing"`
}

// importAnswer is the body of an import's answer in the API contract.
type importAnswer struct {
	Outcome string         `json:"outcome"`
	Reason  string         `json:"reason"`
	Message *listedMessage `json:"message"`
}

func parseImportAnswer(t *testing.T, body string) importAnswer {
	t.Helper()
	var answer importAnswer
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatalf("the import's answer isn't JSON: %q: %v", body, err)
	}
	return answer
}

// messages reads the first page of the list.
func (p *serverProcess) messages(token string) (items []listedMessage, total int) {
	p.t.Helper()
	response, body := p.request(http.MethodGet, "/api/messages", "", token)
	if response.StatusCode != http.StatusOK {
		p.t.Fatalf("GET /api/messages = %d %s, want 200", response.StatusCode, body)
	}
	var page struct {
		Items []listedMessage `json:"items"`
		Total int             `json:"total"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		p.t.Fatalf("the list isn't JSON: %q: %v", body, err)
	}
	return page.Items, page.Total
}

func (p *serverProcess) assertNothingListed(token string) {
	p.t.Helper()
	if items, total := p.messages(token); total != 0 || len(items) != 0 {
		p.t.Errorf("the list holds %+v with total %d, want nothing", items, total)
	}
}

// assertListedOnce checks that the list holds only this content, with this many
// imports in its history.
func (p *serverProcess) assertListedOnce(token string, content []byte, importCount int) listedMessage {
	p.t.Helper()
	items, total := p.messages(token)
	if total != 1 || len(items) != 1 {
		p.t.Fatalf("the list holds %+v with total %d, want one message", items, total)
	}
	message := items[0]
	if message.ContentHash != testutil.SHA256Hex(content) || message.Size != int64(len(content)) || message.ObservationCount != importCount {
		p.t.Errorf("listed %+v, want hash %s, size %d, and %d imports", message, testutil.SHA256Hex(content), len(content), importCount)
	}
	return message
}

// listedHashes returns the listed messages' hashes, sorted, and fails the
// test unless each has one entry.
func (p *serverProcess) listedHashes(token string) []string {
	p.t.Helper()
	items, total := p.messages(token)
	if total != len(items) {
		p.t.Fatalf("the list holds %d messages on its first page of %d", len(items), total)
	}
	var hashes []string
	for _, item := range items {
		if item.ObservationCount != 1 {
			p.t.Errorf("message %d has %d entries, want 1", item.ID, item.ObservationCount)
		}
		hashes = append(hashes, item.ContentHash)
	}
	slices.Sort(hashes)
	return hashes
}

// unreferencedEntry and the types below are GET /api/status in the API contract.
type unreferencedEntry struct {
	ContentHash string `json:"content_hash"`
	Size        int64  `json:"size"`
}

type failureEntry struct {
	At          string         `json:"at"`
	Category    string         `json:"category"`
	MessageID   *int64         `json:"message_id"`
	ContentHash *string        `json:"content_hash"`
	Restored    bool           `json:"restored"`
	Repeats     int            `json:"repeats"`
	LastAt      string         `json:"last_at"`
	Detail      map[string]any `json:"detail"`
}

type searchEntry struct {
	State        string `json:"state"`
	NeedsRebuild *struct {
		Cause string `json:"cause"`
		Since string `json:"since"`
	} `json:"needs_rebuild"`
	Indexing struct {
		State string `json:"state"`
	} `json:"indexing"`
	Rebuild *struct {
		ID int64 `json:"id"`
	} `json:"rebuild"`
}

type recoveryEntry struct {
	FinishedAt          string `json:"finished_at"`
	TempFilesRemoved    int    `json:"temp_files_removed"`
	TempFilesNotRemoved int    `json:"temp_files_not_removed"`
	UnreferencedFound   int    `json:"unreferenced_found"`
}

type processingEntry struct {
	NotProcessed          int `json:"not_processed"`
	Rereads               int `json:"rereads"`
	ProcessedWithProblems int `json:"processed_with_problems"`
}

type statusAnswer struct {
	StartedAt            string                `json:"started_at"`
	Processing           processingEntry       `json:"processing"`
	Search               searchEntry           `json:"search"`
	Integrity            integrityEntry        `json:"integrity"`
	Recovery             recoveryEntry         `json:"recovery"`
	Sources              []problemSourceAnswer `json:"sources"`
	SMTP                 smtpStatusEntry       `json:"smtp"`
	UnreferencedTotal    int                   `json:"unreferenced_total"`
	Unreferenced         []unreferencedEntry   `json:"unreferenced"`
	MissingOriginalTotal int                   `json:"missing_original_total"`
	DamagedOriginalTotal int                   `json:"damaged_original_total"`
	Failures             []failureEntry        `json:"failures"`
}

type smtpStatusEntry struct {
	Quiet              []json.RawMessage `json:"quiet"`
	Refused            []refusedEntry    `json:"refused"`
	CertificateProblem *json.RawMessage  `json:"certificate_problem"`
	CertificateExpiry  *json.RawMessage  `json:"certificate_expiry"`
}

type refusedEntry struct {
	Reason   string `json:"reason"`
	SourceID *int64 `json:"source_id"`
	Count    int    `json:"count"`
}

type integrityEntry struct {
	State  string          `json:"state"`
	Counts integrityCounts `json:"counts"`
}

type integrityCounts struct {
	MissingOriginal      int `json:"missing_original"`
	DamagedOriginal      int `json:"damaged_original"`
	UnreferencedOriginal int `json:"unreferenced_original"`
	CatalogDamaged       int `json:"catalog_damaged"`
}

// problems is the problem count the status implies: each missing, damaged,
// and unreferenced original once, every other failure with its repeats, the
// problem sources, each quiet SMTP source, and each entry of refused
// deliveries once, plus one for a certificate that can't be used, one for a
// certificate whose renewal is overdue, one while search is Unavailable or
// Needs rebuild, and one while indexing is Paused.
func (s statusAnswer) problems() int {
	n := s.MissingOriginalTotal + s.DamagedOriginalTotal + s.UnreferencedTotal + len(s.Sources)
	for _, failure := range s.Failures {
		original := failure.Category == "stored_original_missing" || failure.Category == "stored_original_damaged"
		if !original || failure.Restored {
			n += failure.Repeats
		}
	}
	n += len(s.SMTP.Quiet) + len(s.SMTP.Refused)
	if s.SMTP.CertificateProblem != nil {
		n++
	}
	if s.SMTP.CertificateExpiry != nil {
		n++
	}
	if s.Search.State != "available" {
		n++
	}
	if s.Search.Indexing.State == "paused" {
		n++
	}
	return n
}

// status reads GET /api/status.
func (p *serverProcess) status(token string) statusAnswer {
	p.t.Helper()
	response, body := p.request(http.MethodGet, "/api/status", "", token)
	if response.StatusCode != http.StatusOK {
		p.t.Fatalf("GET /api/status = %d %s, want 200", response.StatusCode, body)
	}
	var answer statusAnswer
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		p.t.Fatalf("the status isn't JSON: %q: %v", body, err)
	}
	return answer
}

// checkIntegrity runs an integrity check and returns the status after it.
func (p *serverProcess) checkIntegrity(token string) statusAnswer {
	p.t.Helper()
	response, body := p.request(http.MethodPost, "/api/integrity/check", "", token)
	if response.StatusCode != http.StatusAccepted {
		p.t.Fatalf("POST /api/integrity/check = %d %s, want 202", response.StatusCode, body)
	}
	deadline := time.Now().Add(2 * processTimeout)
	for {
		status := p.status(token)
		if status.Integrity.State == "finished" {
			return status
		}
		if status.Integrity.State != "running" || time.Now().After(deadline) {
			p.t.Fatalf("the integrity check is %s, want finished within %s:\n%s", status.Integrity.State, 2*processTimeout, p.stderr())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// problemCount reads GET /api/session. The server runs on the real clock, so
// the time left is only checked to lie within a fresh session's 12 hours.
func (p *serverProcess) problemCount(token string) int {
	p.t.Helper()
	response, body := p.request(http.MethodGet, "/api/session", "", token)
	if response.StatusCode != http.StatusOK {
		p.t.Fatalf("GET /api/session = %d %s, want 200", response.StatusCode, body)
	}
	var answer struct {
		ProblemCount *int `json:"problem_count"`
		ExpiresIn    *int `json:"expires_in"`
	}
	decoder := json.NewDecoder(strings.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&answer); err != nil || answer.ProblemCount == nil || answer.ExpiresIn == nil {
		p.t.Fatalf("GET /api/session = %s, want problem_count and expires_in alone: %v", body, err)
	}
	if *answer.ExpiresIn <= 0 || *answer.ExpiresIn > 12*60*60 {
		p.t.Errorf("expires_in = %d, want 1 to 43200 seconds", *answer.ExpiresIn)
	}
	return *answer.ProblemCount
}

// assertProblemCount checks the problem count against the count status
// implies. Search can start or fail again between the reads, so the status
// is read once more after the count, and the count must lie between the two.
func (p *serverProcess) assertProblemCount(token string, status statusAnswer) {
	p.t.Helper()
	got := p.problemCount(token)
	before, after := status.problems(), p.status(token).problems()
	if got < min(before, after) || got > max(before, after) {
		p.t.Errorf("problem count = %d, want %d from the status before it and %d after", got, before, after)
	}
}

// assertLogged stops the server, which guarantees all of its stderr has been
// read, and checks that a log line has this category and the time.
func (p *serverProcess) assertLogged(category string) {
	p.t.Helper()
	stopServer(p.t, p)
	for _, entry := range logEntries(p.t, p.stderr()) {
		if entry["category"] == category && entry["time"] != nil {
			return
		}
	}
	p.t.Errorf("no log line has category %s:\n%s", category, p.stderr())
}

var processClient = &http.Client{Timeout: processTimeout}

// signInOverHTTP signs in and returns the session cookie's token.
func signInOverHTTP(t *testing.T, baseURL, address string) string {
	t.Helper()
	body := fmt.Sprintf(`{"email":%q,"password":%q}`, address, accountPassword)
	response, err := processClient.Post(baseURL+"/api/session", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("sign in = %d, want 204", response.StatusCode)
	}
	for _, cookie := range response.Cookies() {
		if cookie.Name == "__Host-mailarkiv_session" {
			return cookie.Value
		}
	}
	t.Fatal("sign-in set no session cookie")
	return ""
}

// attemptSignIn returns the answer's status and, on success, the token.
func attemptSignIn(server *serverProcess, address, password string) (status int, token string) {
	server.t.Helper()
	body := fmt.Sprintf(`{"email":%q,"password":%q}`, address, password)
	response, _ := server.request(http.MethodPost, "/api/session", body, "")
	for _, cookie := range response.Cookies() {
		if cookie.Name == "__Host-mailarkiv_session" {
			token = cookie.Value
		}
	}
	return response.StatusCode, token
}
