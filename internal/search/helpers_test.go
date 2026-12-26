package search

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/processing"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// The test binary is also the parse worker and, in a few tests, a search
// program that misbehaves.
func TestMain(m *testing.M) {
	testutil.MaybeRunParseWorker(processing.RunWorker)
	if mode := os.Getenv("MAILARKIV_TEST_SEARCH"); mode != "" {
		os.Exit(fakeSearchProgram(mode))
	}
	os.Exit(m.Run())
}

// fakeSearchProgram plays a search program that breaks the contract or returns
// canned search answers without running Tantivy.
func fakeSearchProgram(mode string) int {
	hello := map[string]any{"type": "hello", "protocol": 2, "tantivy": "0.27.0", "schema_version": 1}
	switch mode {
	case "bad_hello":
		hello["protocol"] = 1
		_ = processing.WriteFrame(os.Stdout, hello)
	case "stderr":
		_ = processing.WriteFrame(os.Stdout, hello)
		for i := range 3 {
			fmt.Fprintf(os.Stderr, "Quartalsbericht line %d\n", i)
		}
		return 0
	case "panic":
		_ = processing.WriteFrame(os.Stdout, hello)
		fmt.Fprintln(os.Stderr, "mailarkiv-search panic at src/query.rs:42")
		_ = syscall.Exec("/bin/sh", []string{"sh", "-c", "kill -ABRT $$"}, nil)
		return 1
	case "log":
		// One log frame as the real program sends it, and one whose level
		// and target hold text.
		_ = processing.WriteFrame(os.Stdout, hello)
		_ = processing.WriteFrame(os.Stdout, map[string]any{
			"type": "log", "level": "warn", "target": "tantivy::postings::postings_writer",
		})
		_ = processing.WriteFrame(os.Stdout, map[string]any{
			"type": "log", "level": "Quartalsbericht", "target": "Quartalsbericht Müller",
		})
	case "ok", "search_hang", "search_timeout":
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
				if mode == "search_timeout" {
					_ = processing.WriteFrame(os.Stdout, map[string]any{"id": req.ID, "error": "timed_out"})
				}
				if mode == "search_hang" {
					continue
				}
			}
			if req.Op != "search" || mode == "ok" {
				_ = processing.WriteFrame(os.Stdout, map[string]any{"id": req.ID, "ok": map[string]any{}})
			}
		}
	default:
		return 1
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

// fakeSearchCommand starts this test binary as a search program in mode.
func fakeSearchCommand(mode string) func() *exec.Cmd {
	return func() *exec.Cmd {
		cmd := exec.Command(os.Args[0])
		cmd.Env = []string{"MAILARKIV_TEST_SEARCH=" + mode}
		return cmd
	}
}

type fixture struct {
	t         *testing.T
	dataDir   string
	db        *sqlitedb.DB
	archive   *archive.Archive
	status    *opstatus.Status
	processor *processing.Processor
	module    *Module
	log       *testutil.LockedBuffer
	clock     *testutil.FakeClock
}

// newFixture prepares a data directory and a module that starts program. Its
// clock starts at a fixed time and moves only when a test moves it.
func newFixture(t *testing.T, program string) *fixture {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	logger, log := testutil.NewLogger()
	f := &fixture{t: t, dataDir: dataDir, db: db, log: log, clock: testutil.NewFakeClock(time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC))}
	f.status = opstatus.New(logger, f.now)
	f.archive, err = archive.Open(dataDir, db, f.status, logger, f.now)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := processing.NewPool(processing.BackgroundWorkers, processing.MessageLimit, testutil.ParseWorkerCommand, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	f.processor = processing.New(f.archive, pool, logger)
	if err := Prepare(context.Background(), dataDir, db); err != nil {
		t.Fatal(err)
	}
	f.module = New(Config{
		DataDir: dataDir, Program: program, DB: db, Archive: f.archive, Processor: f.processor,
		Status: f.status, Logger: logger, Now: f.now,
	})
	return f
}

func (f *fixture) now() time.Time { return f.clock.Now() }

// background runs fn until the test ends.
func (f *fixture) background(fn func(context.Context)) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(ctx)
	}()
	f.t.Cleanup(func() {
		cancel()
		<-done
	})
}

func (f *fixture) runProcessing() { f.background(f.processor.Run) }
func (f *fixture) runSearch()     { f.background(f.module.Run) }

// startSearch runs the module and returns a stop that waits for Run to
// return. The test's end stops it too.
func (f *fixture) startSearch() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.module.Run(ctx)
	}()
	stop = func() {
		cancel()
		<-done
	}
	f.t.Cleanup(stop)
	return stop
}

// newModule replaces the module with a new one on the same catalog and data
// directory, as a server restart does. The old one must be stopped.
func (f *fixture) newModule() {
	old := f.module
	f.module = New(old.config)
	f.module.restartAfter = old.restartAfter
	f.module.command = old.command
}

// advance moves the fixture's clock.
func (f *fixture) advance(d time.Duration) { f.clock.Advance(d) }

// fastRestarts starts the search process again 10 ms after it stops.
func (f *fixture) fastRestarts() {
	f.module.restartAfter = func(time.Duration) <-chan time.Time { return time.After(10 * time.Millisecond) }
}

// fastRetries sends a failed batch again 10 ms after it failed.
func (f *fixture) fastRetries() {
	f.module.retryAfter = func(time.Duration) <-chan time.Time { return time.After(10 * time.Millisecond) }
}

const searchFaultsEnv = "MAILARKIV_SEARCH_FAULTS"

// switchableFaults starts program with the fault list setFaults last set,
// read anew at each start.
func (f *fixture) switchableFaults(program string) (setFaults func(string)) {
	var faults atomic.Pointer[string]
	setFaults = func(list string) { faults.Store(&list) }
	setFaults("")
	f.module.command = func() *exec.Cmd {
		cmd := exec.Command(program)
		cmd.Env = []string{}
		if list := *faults.Load(); list != "" {
			cmd.Env = append(cmd.Env, searchFaultsEnv+"="+list)
		}
		return cmd
	}
	return setFaults
}

// killSearch waits for a running search process, kills it, and waits until
// the module has recorded the stop.
func (f *fixture) killSearch() {
	f.t.Helper()
	f.waitFor("a running search process", func() bool { return f.module.pid() != 0 })
	before := f.failureCount(opstatus.SearchProcessStopped)
	if err := syscall.Kill(f.module.pid(), syscall.SIGKILL); err != nil {
		f.t.Fatal(err)
	}
	f.waitFor("the recorded stop", func() bool { return f.failureCount(opstatus.SearchProcessStopped) == before+1 })
}

// importNote imports a short synthetic message whose subject is "Notiz" and
// whose text holds "notiz<n>".
func (f *fixture) importNote(n int) int64 {
	f.t.Helper()
	return f.importBytes(fmt.Appendf(nil, "From: anna@example.test\r\nTo: bernd@example.test\r\n"+
		"Subject: Notiz\r\nDate: Mon, 02 Nov 2026 08:00:00 +0000\r\nMessage-ID: <notiz%d@example.test>\r\n\r\nnotiz%d\r\n", n, n))
}

// account inserts the administrator who starts rebuilds and returns its ID.
func (f *fixture) account() int64 {
	f.t.Helper()
	result, err := f.db.Writer.Exec(
		"INSERT INTO account (email, password_hash, created_at) VALUES ('admin@example.test', 'not a hash', 0)")
	if err != nil {
		f.t.Fatal(err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

// activeID is the active generation's ID.
func (f *fixture) activeID() int64 {
	f.t.Helper()
	for _, row := range f.generations() {
		if row.role == roleActive {
			return row.id
		}
	}
	f.t.Fatalf("no active generation in %+v", f.generations())
	return 0
}

// needsRebuild reads search_needs_rebuild's category, or "" without a row.
func (f *fixture) needsRebuild() string {
	f.t.Helper()
	var category string
	err := f.db.Reader.QueryRow("SELECT category FROM search_needs_rebuild").Scan(&category)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		f.t.Fatal(err)
	}
	return category
}

// indexSize sums the sizes of the files in index/<id>.
func (f *fixture) indexSize(id int64) int64 {
	f.t.Helper()
	size, err := indexSize(filepath.Join(f.dataDir, "index", itoa64(id)))
	if err != nil {
		f.t.Fatal(err)
	}
	return size
}

const gib = int64(1) << 30

// fakeDisk is a free space reader whose answer the test sets.
type fakeDisk struct {
	mu    sync.Mutex
	free  int64
	rule  func() int64
	paths []string
}

// fakeDisk replaces the module's free space reader with one that answers
// free until the test changes it.
func (f *fixture) fakeDisk(free int64) *fakeDisk {
	d := &fakeDisk{free: free}
	f.module.freeSpace = d.read
	return d
}

func (d *fakeDisk) read(path string) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.paths = append(d.paths, path)
	if d.rule != nil {
		return d.rule(), nil
	}
	return d.free, nil
}

// set answers free from now on.
func (d *fakeDisk) set(free int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.free, d.rule = free, nil
}

// setRule answers what rule gives at each reading from now on.
func (d *fakeDisk) setRule(rule func() int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.rule = rule
}

// readings counts the readings so far.
func (d *fakeDisk) readings() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.paths)
}

// waitForReadings waits until the reader has answered n more times.
func (f *fixture) waitForReadings(d *fakeDisk, n int) {
	f.t.Helper()
	target := d.readings() + n
	f.waitFor(fmt.Sprintf("%d free space readings", n), func() bool { return d.readings() >= target })
}

// search runs q's words on the first page.
func (f *fixture) search(words string) Result {
	f.t.Helper()
	result, err := f.module.Search(context.Background(), Query{Words: words, Page: 1})
	if err != nil {
		f.t.Fatalf("search %q: %v", words, err)
	}
	return result
}

// waitFor polls cond every 20 ms for at most 30 s.
func (f *fixture) waitFor(what string, cond func() bool) {
	f.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			f.t.Fatalf("waited 30 s for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (f *fixture) waitForIndexing(state IndexingState) {
	f.t.Helper()
	f.waitFor("indexing "+string(state), func() bool { return f.module.State().Indexing == state })
}

// waitForProcessed waits until count messages have a processing result.
func (f *fixture) waitForProcessed(count int64) {
	f.t.Helper()
	f.waitFor(fmt.Sprintf("%d processed messages", count), func() bool {
		highest, err := f.archive.HighestProcessedSeq(context.Background())
		return err == nil && highest == count
	})
}

func (f *fixture) importBytes(original []byte) int64 {
	f.t.Helper()
	result, err := f.archive.Import(context.Background(), bytes.NewReader(original),
		archive.ImportMeta{AccountEmail: "admin@example.test"})
	if err != nil {
		f.t.Fatal(err)
	}
	stored, ok := result.(archive.Stored)
	if !ok {
		f.t.Fatalf("import gave %#v, want Stored", result)
	}
	return stored.Message.ID
}

func (f *fixture) importFixture(name string) int64 {
	f.t.Helper()
	return f.importBytes(plainFixture(f.t, name))
}

// ids searches for words and returns the IDs of the first page's rows.
func (f *fixture) ids(words string) []int64 {
	f.t.Helper()
	result, err := f.module.Search(context.Background(), Query{Words: words, Page: 1})
	if err != nil {
		f.t.Fatalf("search %q: %v", words, err)
	}
	ids := []int64{}
	for _, row := range result.Rows {
		ids = append(ids, row.ID)
	}
	return ids
}

type generationRow struct {
	id     int64
	role   string
	cursor int64
}

func (f *fixture) generations() []generationRow {
	f.t.Helper()
	rows, err := f.db.Reader.Query("SELECT id, role, cursor FROM search_generation ORDER BY id")
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []generationRow
	for rows.Next() {
		var row generationRow
		if err := rows.Scan(&row.id, &row.role, &row.cursor); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, row)
	}
	return out
}

func (f *fixture) failures(category opstatus.Category) []opstatus.FailureEvent {
	var out []opstatus.FailureEvent
	for _, event := range f.status.Snapshot().Failures {
		if event.Category == category {
			out = append(out, event)
		}
	}
	return out
}

// failureCount counts the failures of category, with every repeat.
func (f *fixture) failureCount(category opstatus.Category) int {
	count := 0
	for _, event := range f.failures(category) {
		count += event.Repeats
	}
	return count
}

// maintenanceRun is one maintenance answer the module got.
type maintenanceRun struct {
	generation int64
	answer     maintainAnswer
}

// maintenanceRuns records each maintenance answer and returns a reader of
// them. Call it before runSearch.
func (f *fixture) maintenanceRuns() func() []maintenanceRun {
	var mu sync.Mutex
	var runs []maintenanceRun
	f.module.maintained = func(generation int64, answer maintainAnswer) {
		mu.Lock()
		defer mu.Unlock()
		runs = append(runs, maintenanceRun{generation, answer})
	}
	return func() []maintenanceRun {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(runs)
	}
}

// logged returns the log entries with this msg.
func (f *fixture) logged(msg string) []map[string]any {
	return f.log.Lines(f.t, msg)
}

func plainFixture(t *testing.T, name string) []byte {
	t.Helper()
	original, err := os.ReadFile(filepath.Join("..", "mailparse", "testdata", "plain", name))
	if err != nil {
		t.Fatal(err)
	}
	return original
}

// unreadableMessage doesn't start with a header line, so processing can't
// read its header. An import refuses it, and collection keeps it.
func unreadableMessage() []byte {
	return []byte("Kein Kopf vor Teilwort\r\nFrom: anna@example.test\r\nSubject: Zerlegt\r\n\r\nTeilwort\r\n")
}

// collectBytes stores original as a source's folder returned it.
func (f *fixture) collectBytes(original []byte) int64 {
	f.t.Helper()
	statements := []string{
		`INSERT OR IGNORE INTO imap_source (id, name, host, port, security, user_name, user_key, sealed_password, created_at)
		 VALUES (1, 'Anna', 'imap.example.test', 993, 'tls', 'anna@example.test', 'anna@example.test', x'00', 0)`,
		`INSERT OR IGNORE INTO imap_folder (id, source_id, name, chosen) VALUES (1, 1, 'INBOX', 1)`,
	}
	for _, statement := range statements {
		if _, err := f.db.Writer.Exec(statement); err != nil {
			f.t.Fatal(err)
		}
	}
	result, err := f.archive.StoreCollected(context.Background(), bytes.NewReader(original),
		archive.CollectedMeta{SourceID: 1, FolderID: 1})
	if err != nil {
		f.t.Fatal(err)
	}
	stored, ok := result.(archive.Stored)
	if !ok {
		f.t.Fatalf("collection gave %#v, want Stored", result)
	}
	return stored.Message.ID
}

// deliverBytes stores original as a mail server marked as sending journal
// reports delivered it.
func (f *fixture) deliverBytes(original []byte) int64 {
	f.t.Helper()
	for _, statement := range []string{
		"INSERT OR IGNORE INTO smtp_source (id, name, address_key, created_at) VALUES (1, 'Exchange', 'key', 0)",
		"INSERT OR IGNORE INTO smtp_journal_source (smtp_source_id) VALUES (1)",
	} {
		if _, err := f.db.Writer.Exec(statement); err != nil {
			f.t.Fatal(err)
		}
	}
	result, err := f.archive.StoreDelivered(context.Background(), bytes.NewReader(original), archive.DeliveredMeta{SourceIDs: []int64{1}})
	if err != nil {
		f.t.Fatal(err)
	}
	stored, ok := result.(archive.Stored)
	if !ok {
		f.t.Fatalf("the delivery gave %#v, want Stored", result)
	}
	return stored.Message.ID
}

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

// archiveHash reads a message's content hash.
func (f *fixture) archiveHash(id int64) string {
	f.t.Helper()
	var hash string
	if err := f.db.Reader.QueryRow("SELECT content_hash FROM message WHERE id = ?", id).Scan(&hash); err != nil {
		f.t.Fatal(err)
	}
	return hash
}
