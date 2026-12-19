package export

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/collect"
	"github.com/maltehedderich/mailarkiv/internal/identity"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/exporttest"
)

const password = "correct horse battery"

// lowCostHash is password's Argon2id hash at the lowest cost. A stored hash
// names its own cost, so sign-in checks this one in well under a millisecond.
// A hash at the cost accounts get takes half a second under the race detector
// on arm64.
var lowCostHash = func() string {
	salt := []byte("0123456789abcdef")
	key := argon2.IDKey([]byte(password), salt, 1, 8, 1, 32)
	return fmt.Sprintf("$argon2id$v=%d$m=8,t=1,p=1$%s$%s", argon2.Version,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}()

// clockStart is off the millisecond and outside UTC, so StartedAt shows both
// the cut and the conversion.
var clockStart = time.Date(2026, 12, 6, 15, 3, 22, 418_765_432, time.FixedZone("CET", 3600))

// clock is the injected clock. Tests move it by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Set(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

type fixture struct {
	module   *Module
	archive  *archive.Archive
	identity *identity.Identity
	status   *opstatus.Status
	db       *sqlitedb.DB
	// clock is nil when the fixture runs on time.Now, as in a synctest
	// bubble.
	clock   *clock
	dataDir string
	log     *lockedBuffer
}

// newFixture runs on a clock the test moves by hand.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	c := &clock{now: clockStart}
	f := newFixtureAt(t, c.Now)
	f.clock = c
	return f
}

// newFixtureAt runs on now. Inside a synctest bubble, time.Now is the
// bubble's clock, which the module's timers share.
func newFixtureAt(t *testing.T, now func() time.Time) *fixture {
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

	log := &lockedBuffer{}
	logger := slog.New(slog.NewJSONHandler(log, nil))
	status := opstatus.New(logger, now)
	a, err := archive.Open(dataDir, db, status, logger, now)
	if err != nil {
		t.Fatal(err)
	}
	id := identity.New(db, now)
	module := New(Config{Archive: a, Labels: collect.NewLabeler(db), Identity: id, Logger: logger, Now: now})
	return &fixture{module: module, archive: a, identity: id, status: status, db: db, dataDir: dataDir, log: log}
}

// lockedBuffer collects the log, which several goroutines write.
type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

// lines returns the log lines with this message, decoded.
func (b *lockedBuffer) lines(t *testing.T, msg string) []map[string]any {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	var found []map[string]any
	for line := range strings.Lines(b.buffer.String()) {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line isn't JSON: %q: %v", line, err)
		}
		if entry["msg"] == msg {
			found = append(found, entry)
		}
	}
	return found
}

// session stores the account with lowCostHash if needed and signs in once
// more.
func (f *fixture) session(t *testing.T, address string) identity.Session {
	t.Helper()
	session, _ := f.signIn(t, address)
	return session
}

// signIn is session with the token, which signing out needs.
func (f *fixture) signIn(t *testing.T, address string) (identity.Session, string) {
	t.Helper()
	ctx := context.Background()
	email, err := identity.ParseAddress(address)
	if err != nil {
		t.Fatalf("create %s: %v", address, err)
	}
	if _, err := f.db.Writer.ExecContext(ctx,
		`INSERT INTO account (email, password_hash, created_at) VALUES (?, ?, ?)
		 ON CONFLICT (email) DO NOTHING`,
		email, lowCostHash, clockStart.UnixMilli()); err != nil {
		t.Fatalf("create %s: %v", address, err)
	}
	token, err := f.identity.SignIn(ctx, address, password)
	if err != nil {
		t.Fatalf("sign in as %s: %v", address, err)
	}
	session, err := f.identity.LookupSession(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	return session, token
}

// claim claims a started export for the session that started it.
func (f *fixture) claim(t *testing.T, e *Export, session identity.Session) *Export {
	t.Helper()
	claimed, err := f.module.Claim(e.ID, session.Key)
	if err != nil {
		t.Fatalf("Claim(%s): %v", e.ID, err)
	}
	return claimed
}

// assertNoFailures fails the test if any failure event was recorded.
func (f *fixture) assertNoFailures(t *testing.T) {
	t.Helper()
	if failures := f.status.Snapshot().Failures; len(failures) != 0 {
		t.Errorf("failures = %+v, want none", failures)
	}
}

func (f *fixture) importMail(t *testing.T, body []byte) int64 {
	t.Helper()
	result, err := f.archive.Import(context.Background(), bytes.NewReader(body), archive.ImportMeta{AccountEmail: "admin@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := result.(archive.Stored)
	if !ok {
		t.Fatalf("import = %#v, want Stored", result)
	}
	return stored.Message.ID
}

func (f *fixture) setListDate(t *testing.T, id, listDate int64) {
	t.Helper()
	if _, err := f.db.Writer.Exec("UPDATE message SET list_date = ? WHERE id = ?", listDate, id); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) start(t *testing.T, session identity.Session, ids []int64) *Export {
	t.Helper()
	e, err := f.module.Start(context.Background(), session, ids)
	if err != nil {
		t.Fatalf("Start(%v): %v", ids, err)
	}
	return e
}

func mail(subject string) []byte {
	return fmt.Appendf(nil, "From: sender@example.test\r\nTo: admin@example.test\r\nSubject: %s\r\n\r\nBody of %s.\r\n", subject, subject)
}

func hashOf(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// recordingConn stands in for the network. It keeps every byte, and notes
// each write that came without a fresh deadline before it.
type recordingConn struct {
	mu        sync.Mutex
	file      bytes.Buffer
	deadline  time.Time
	badWrites int
	flushed   int
	onWrite   func()
}

func (c *recordingConn) Write(p []byte) (int, error) {
	if c.onWrite != nil {
		c.onWrite()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// The deadline comes from the real clock, because it governs the network.
	ahead := time.Until(c.deadline)
	if c.deadline.IsZero() || ahead > NoProgress || ahead < NoProgress-5*time.Second {
		c.badWrites++
	}
	c.deadline = time.Time{}
	return c.file.Write(p)
}

func (c *recordingConn) Flush() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.flushed = c.file.Len()
	return nil
}

func (c *recordingConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
	return nil
}

func TestBounds(t *testing.T) {
	checks := []struct {
		name      string
		got, want int64
	}{
		{"MaxMessages", MaxMessages, 10_000},
		{"FileWindow", int64(FileWindow), int64(60 * time.Second)},
		{"NoProgress", int64(NoProgress), int64(60 * time.Second)},
		{"KeptFinished", KeptFinished, 1_000},
		{"MaxBody", MaxBody, 256 * 1024},
	}
	for _, check := range checks {
		if check.got != check.want {
			t.Errorf("%s = %d, want %d", check.name, check.got, check.want)
		}
	}
}

var exportID = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)

func TestStart(t *testing.T) {
	f := newFixture(t)
	session := f.session(t, "admin@example.test")
	ids := []int64{f.importMail(t, mail("one")), f.importMail(t, mail("two"))}

	e := f.start(t, session, ids)
	view := e.View()

	if !exportID.MatchString(view.ID) {
		t.Fatalf("ID = %q, want 22 characters of unpadded base64url", view.ID)
	}
	if raw, err := base64.RawURLEncoding.DecodeString(view.ID); err != nil || len(raw) != 16 {
		t.Fatalf("ID %q decodes to %d bytes, %v; want 16", view.ID, len(raw), err)
	}
	wantStart := time.Date(2026, 12, 6, 14, 3, 22, 418_000_000, time.UTC)
	if !view.StartedAt.Equal(wantStart) || view.StartedAt.Location() != time.UTC {
		t.Errorf("StartedAt = %v, want %v in UTC", view.StartedAt, wantStart)
	}
	if want := "mailarkiv-export-20261206T140322Z.zip"; view.FileName != want {
		t.Errorf("FileName = %q, want %q", view.FileName, want)
	}
	if view.State != Waiting || view.Selected != 2 || view.Done != 0 || view.Exported != 0 ||
		len(view.LeftOut) != 0 || view.BytesSent != 0 || view.Reason != nil {
		t.Errorf("view = %+v, want waiting with 2 selected and nothing else", view)
	}
	if e.AccountID != session.Account.ID || e.AccountEmail != "admin@example.test" || e.SessionKey != session.Key {
		t.Errorf("the export names account %d, %q, and another key; want the starting session's", e.AccountID, e.AccountEmail)
	}
	if got, ok := f.module.View(view.ID); !ok || got.ID != view.ID || got.State != Waiting {
		t.Errorf("Module.View(%q) = %+v, %v; want the same export", view.ID, got, ok)
	}

	seen := map[string]bool{view.ID: true}
	for range 999 {
		id := f.start(t, session, ids).ID
		if seen[id] {
			t.Fatalf("ID %q came twice", id)
		}
		seen[id] = true
	}
}

func TestStartRefuses(t *testing.T) {
	f := newFixture(t)
	session := f.session(t, "admin@example.test")
	body := mail("gone")
	known := f.importMail(t, body)

	_, err := f.module.Start(context.Background(), session, []int64{known, known + 1})
	if unknown, ok := errors.AsType[*archive.UnknownMessagesError](err); !ok || !slices.Equal(unknown.IDs, []int64{known + 1}) {
		t.Errorf("Start with an unknown ID: %v, want *archive.UnknownMessagesError naming %d", err, known+1)
	}

	items, err := f.archive.Snapshot(context.Background(), []int64{known})
	if err != nil {
		t.Fatal(err)
	}
	f.removeOriginal(t, items[0].ContentHash)
	_, err = f.module.Start(context.Background(), session, []int64{known})
	want := []archive.Unavailable{{MessageID: known, Category: opstatus.StoredOriginalMissing}}
	if unavailable, ok := errors.AsType[*UnavailableError](err); !ok || !slices.Equal(unavailable.Messages, want) {
		t.Errorf("Start with a missing original: %v, want *UnavailableError with %+v", err, want)
	}

	if n := len(f.module.exports); n != 0 {
		t.Errorf("the module holds %d exports after two refusals, want 0", n)
	}
}

// A label that isn't UTF-8 would reach the manifest changed, so Start refuses
// the export. Its error, which the server logs, names the field and not the
// value.
func TestStartRefusesALabelThatIsntUTF8(t *testing.T) {
	const marker = "MARKER-EXP-4c1a"
	for _, field := range []struct{ table, column string }{
		{"imap_folder", "name"},
		{"imap_source", "name"},
		{"imap_source", "host"},
		{"imap_source", "user_name"},
	} {
		t.Run(field.table+"."+field.column, func(t *testing.T) {
			f := newFixture(t)
			session := f.session(t, "admin@example.test")
			id := f.collectMail(t, mail("collected"))
			if _, err := f.db.Writer.Exec("UPDATE "+field.table+" SET "+field.column+" = CAST(? AS TEXT)",
				[]byte(marker+"\xff")); err != nil {
				t.Fatal(err)
			}

			e, err := f.module.Start(context.Background(), session, []int64{id})

			_, unknown := errors.AsType[*archive.UnknownMessagesError](err)
			_, unavailable := errors.AsType[*UnavailableError](err)
			if err == nil || unknown || unavailable {
				t.Fatalf("Start = %v, %v; want an internal error", e, err)
			}
			if message := err.Error(); strings.Contains(message, marker) || strings.ContainsRune(message, utf8.RuneError) {
				t.Errorf("error %q holds the value", message)
			}
			if n := len(f.module.exports); n != 0 {
				t.Errorf("the module holds %d exports, want 0", n)
			}
		})
	}
}

// collectMail stores body as collected from a source's INBOX, adding the
// source the first time.
func (f *fixture) collectMail(t *testing.T, body []byte) int64 {
	t.Helper()
	for _, statement := range []string{
		`INSERT OR IGNORE INTO imap_source (id, name, host, port, security, user_name, user_key, sealed_password, created_at)
		 VALUES (1, 'Anna', 'imap.example.test', 993, 'tls', 'anna@example.test', 'anna@example.test', x'00', 0)`,
		`INSERT OR IGNORE INTO imap_folder (id, source_id, name, chosen) VALUES (1, 1, 'INBOX', 1)`,
	} {
		if _, err := f.db.Writer.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	result, err := f.archive.StoreCollected(context.Background(), bytes.NewReader(body), archive.CollectedMeta{SourceID: 1, FolderID: 1})
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := result.(archive.Stored)
	if !ok {
		t.Fatalf("collect = %#v, want Stored", result)
	}
	return stored.Message.ID
}

// removeOriginal deletes a stored original by its content hash.
func (f *fixture) removeOriginal(t *testing.T, hash string) {
	t.Helper()
	if err := os.Remove(filepath.Join(f.dataDir, "blobs", hash[0:2], hash[2:4], hash)); err != nil {
		t.Fatal(err)
	}
}

// Every failed claim gets the same error, so the file route can't tell a
// caller which rule it broke.
func TestClaim(t *testing.T) {
	f := newFixture(t)
	session := f.session(t, "admin@example.test")
	sameAccount := f.session(t, "admin@example.test")
	otherAccount := f.session(t, "other@example.test")
	ids := []int64{f.importMail(t, mail("one"))}

	e := f.start(t, session, ids)
	refusals := []struct {
		name string
		id   string
		key  identity.SessionKey
	}{
		{"an unknown ID", "AAAAAAAAAAAAAAAAAAAAAA", session.Key},
		{"another session of the same account", e.ID, sameAccount.Key},
		{"another account's session", e.ID, otherAccount.Key},
	}
	for _, refusal := range refusals {
		if claimed, err := f.module.Claim(refusal.id, refusal.key); claimed != nil || err != ErrNotClaimable {
			t.Errorf("Claim with %s = %v, %v; want nil, ErrNotClaimable", refusal.name, claimed, err)
		}
	}

	claimed, err := f.module.Claim(e.ID, session.Key)
	if err != nil || claimed != e {
		t.Fatalf("Claim by the starting session = %v, %v; want the export", claimed, err)
	}
	if state := e.View().State; state != Sending {
		t.Errorf("state after the claim = %v, want sending", state)
	}
	if claimed, err := f.module.Claim(e.ID, session.Key); claimed != nil || err != ErrNotClaimable {
		t.Errorf("a second claim = %v, %v; want nil, ErrNotClaimable", claimed, err)
	}
}

// The window is 60 seconds from StartedAt: a claim 1 ms before its end
// succeeds, and one at its end fails.
func TestClaimWindow(t *testing.T) {
	f := newFixture(t)
	session := f.session(t, "admin@example.test")
	ids := []int64{f.importMail(t, mail("one"))}

	late := f.start(t, session, ids)
	f.clock.Set(late.StartedAt.Add(FileWindow))
	if claimed, err := f.module.Claim(late.ID, session.Key); claimed != nil || err != ErrNotClaimable {
		t.Errorf("a claim at 60 s = %v, %v; want nil, ErrNotClaimable", claimed, err)
	}

	f.clock.Set(clockStart)
	inTime := f.start(t, session, ids)
	f.clock.Set(inTime.StartedAt.Add(FileWindow - time.Millisecond))
	if _, err := f.module.Claim(inTime.ID, session.Key); err != nil {
		t.Errorf("a claim at 59.999 s: %v, want success", err)
	}
}

func TestSend(t *testing.T) {
	f := newFixture(t)
	session := f.session(t, "admin@example.test")
	bodies := [][]byte{mail("one"), mail("two"), mail("three"), mail("four")}
	ids := make([]int64, len(bodies))
	for i, body := range bodies {
		ids[i] = f.importMail(t, body)
	}
	for i, listDate := range []int64{3_000, 9_000, 1_000, 5_000} {
		f.setListDate(t, ids[i], listDate)
	}
	order := []int{1, 3, 0, 2}

	e := f.start(t, session, []int64{ids[2], ids[0], ids[3], ids[1]})
	claimed, err := f.module.Claim(e.ID, session.Key)
	if err != nil {
		t.Fatal(err)
	}
	conn := &recordingConn{}
	var states []State
	conn.onWrite = func() { states = append(states, claimed.View().State) }

	if err := f.module.Send(context.Background(), claimed, conn); err != nil {
		t.Fatalf("Send: %v", err)
	}

	file := conn.file.Bytes()
	result := exporttest.Check(t, file)
	if len(result.Messages) != len(bodies) {
		t.Fatalf("the file holds %d messages, want %d", len(result.Messages), len(bodies))
	}
	for i, k := range order {
		if !bytes.Equal(result.Messages[i], bodies[k]) {
			t.Errorf(".eml %d holds %q, want message %d's original", i, result.Messages[i], ids[k])
		}
	}

	m := result.Manifest
	firstArchived := clockStart.Truncate(time.Millisecond)
	switch {
	case m.Format != "mailarkiv-export" || m.FormatVersion != 1:
		t.Errorf("format = %q version %d, want mailarkiv-export version 1", m.Format, m.FormatVersion)
	case m.MailarkivVersion == "":
		t.Error("mailarkiv_version is empty")
	case m.ExportID != e.ID:
		t.Errorf("export_id = %q, want %q", m.ExportID, e.ID)
	case !m.StartedAt.Equal(e.StartedAt):
		t.Errorf("started_at = %v, want %v", m.StartedAt, e.StartedAt)
	case m.ExportedBy != "admin@example.test":
		t.Errorf("exported_by = %q, want admin@example.test", m.ExportedBy)
	case m.Result != "complete" || m.Counts != (exporttest.Counts{Selected: 4, Exported: 4, LeftOut: 0}):
		t.Errorf("result = %q with counts %+v, want complete with 4 of 4", m.Result, m.Counts)
	}
	for i, k := range order {
		message := m.Messages[i]
		path := "messages/" + hashOf(bodies[k]) + ".eml"
		if message.MessageID != ids[k] || message.SHA256 != hashOf(bodies[k]) || message.Size != int64(len(bodies[k])) ||
			message.Path == nil || *message.Path != path || message.Status != "exported" ||
			!message.FirstArchivedAt.Equal(firstArchived) {
			t.Errorf("manifest message %d = %+v, want message %d at %s, exported, first archived at %v", i, message, ids[k], path, firstArchived)
		}
		// importMail imports once, without a file name.
		if history := message.History; len(history) != 1 || history[0].Kind != "import" ||
			!history[0].RecordedAt.Equal(firstArchived) || history[0].AccountEmail != "admin@example.test" ||
			history[0].FileName != nil || history[0].Source != nil {
			t.Errorf("manifest message %d's history = %+v, want one import by admin@example.test at %v without a file name",
				i, history, firstArchived)
		}
	}

	if conn.badWrites != 0 {
		t.Errorf("%d writes came without moving the deadline %v ahead", conn.badWrites, NoProgress)
	}
	if conn.flushed != len(file) {
		t.Errorf("the last flush came after %d of %d bytes", conn.flushed, len(file))
	}
	if len(states) == 0 || slices.ContainsFunc(states, func(s State) bool { return s != Sending }) {
		t.Errorf("states during the writes = %v, want sending throughout", states)
	}
	view := e.View()
	if view.State != Sent || view.Selected != 4 || view.Done != 4 || view.Exported != 4 ||
		len(view.LeftOut) != 0 || view.BytesSent != int64(len(file)) || view.Reason != nil {
		t.Errorf("view = %+v, want sent with 4 of 4 and %d bytes", view, len(file))
	}
}

// An export holds its snapshot's messages from its start until it ends, so a
// deletion of any of them is refused while it waits for the browser or sends.
func TestWithoutExport(t *testing.T) {
	f := newFixture(t)
	session := f.session(t, "admin@example.test")
	held, free := f.importMail(t, mail("held")), f.importMail(t, mail("free"))
	removed := 0
	remove := func() error {
		removed++
		return nil
	}

	e := f.start(t, session, []int64{held})
	refuse := func(state State) {
		t.Helper()
		if got := e.View().State; got != state {
			t.Fatalf("state = %v, want %v", got, state)
		}
		before := removed
		if err := f.module.WithoutExport([]int64{free, held}, remove); !errors.Is(err, archive.ErrBusy) || removed != before {
			t.Errorf("deletion while %v = %v, removal ran %t; want ErrBusy without it", state, err, removed != before)
		}
	}
	refuse(Waiting)
	if err := f.module.WithoutExport([]int64{free}, remove); err != nil || removed != 1 {
		t.Errorf("deletion of a message outside the export = %v after %d removals, want one", err, removed)
	}
	claimed := f.claim(t, e, session)
	refuse(Sending)

	if err := f.module.Send(context.Background(), claimed, &recordingConn{}); err != nil {
		t.Fatal(err)
	}
	if err := f.module.WithoutExport([]int64{held}, remove); err != nil || removed != 2 {
		t.Errorf("deletion after the export = %v after %d removals, want a second", err, removed)
	}
}

// A deletion before the snapshot leaves its ID unknown to the export, which
// names every missing ID in the order given and doesn't start.
func TestDeletionBeforeSnapshot(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	session := f.session(t, "admin@example.test")
	kept, deleted := f.importMail(t, mail("kept")), f.importMail(t, mail("deleted"))
	err := f.module.WithoutExport([]int64{deleted}, func() error {
		return f.archive.DeleteMessage(ctx, "sheet-deletion-key-0001", session.Account.ID, deleted)
	})
	if err != nil {
		t.Fatal(err)
	}

	e, err := f.module.Start(ctx, session, []int64{9_223_372_036_854_775_807, kept, deleted})
	unknown, ok := errors.AsType[*archive.UnknownMessagesError](err)
	if e != nil || !ok || !slices.Equal(unknown.IDs, []int64{9_223_372_036_854_775_807, deleted}) {
		t.Errorf("Start = %v, %v; want unknown messages 2^63-1 and %d", e, err, deleted)
	}
	if lines := f.log.lines(t, "export started"); len(lines) != 0 {
		t.Errorf("%d exports started, want none", len(lines))
	}
}
