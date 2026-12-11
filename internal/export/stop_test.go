package export

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// stallingConn is a reader that stopped reading. Each write blocks until the
// write deadline passes and then fails as a net.Conn's does. A deadline moved
// while a write waits takes effect at once. The first accept writes go
// through, each after acceptAfter.
type stallingConn struct {
	mu        sync.Mutex
	deadline  time.Time
	changed   chan struct{}
	deadlines []time.Time
	accept    int
	written   int
}

// acceptAfter is how long an accepted write takes: inside NoProgress, so it
// counts as progress.
const acceptAfter = 59 * time.Second

func newStallingConn(accept int) *stallingConn {
	return &stallingConn{changed: make(chan struct{}), accept: accept}
}

func (c *stallingConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	if c.accept > 0 {
		c.accept--
		c.mu.Unlock()
		time.Sleep(acceptAfter)
		c.mu.Lock()
		c.written += len(p)
		c.mu.Unlock()
		return len(p), nil
	}
	c.mu.Unlock()
	for {
		c.mu.Lock()
		deadline, changed := c.deadline, c.changed
		c.mu.Unlock()
		wait := time.Until(deadline)
		if wait <= 0 {
			return 0, os.ErrDeadlineExceeded
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-changed:
			timer.Stop()
		}
	}
}

func (c *stallingConn) Flush() error { return nil }

func (c *stallingConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
	c.deadlines = append(c.deadlines, t)
	close(c.changed)
	c.changed = make(chan struct{})
	return nil
}

func (c *stallingConn) setDeadlines() []time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.deadlines)
}

// assertEnded checks an export's final state and reason.
func assertEnded(t *testing.T, e *Export, state State, reason Reason) {
	t.Helper()
	if view := e.View(); view.State != state || view.Reason != reason {
		t.Errorf("export %s is %v with %v, want %v with %v", e.ID, view.State, view.Reason, state, reason)
	}
}

// endLines returns the export ended lines for an export.
func endLines(t *testing.T, f *fixture, id string) []map[string]any {
	t.Helper()
	var found []map[string]any
	for _, line := range f.log.lines(t, "export ended") {
		if line["export_id"] == id {
			found = append(found, line)
		}
	}
	return found
}

// The browser has 60 seconds to fetch the file. Until then the export
// waits, and a claim in the last millisecond still sends it. After them, it
// didn't start, which is no failure of the archive.
func TestNotStartedAfter60s(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixtureAt(t, time.Now)
		session := f.session(t, "admin@example.test")
		ids := []int64{f.importMail(t, mail("never fetched"))}
		unclaimed := f.start(t, session, ids)
		inTime := f.start(t, session, ids)

		time.Sleep(FileWindow - time.Millisecond)
		synctest.Wait()
		if state := unclaimed.View().State; state != Waiting {
			t.Fatalf("state at 59.999 s = %v, want waiting", state)
		}
		if _, err := f.module.Claim(inTime.ID, session.Key); err != nil {
			t.Fatalf("a claim at 59.999 s: %v, want success", err)
		}

		time.Sleep(time.Millisecond)
		synctest.Wait()

		assertEnded(t, unclaimed, NotStarted, BrowserDidNotFetch)
		if state := inTime.View().State; state != Sending {
			t.Errorf("the claimed export is %v at 60 s, want sending", state)
		}
		f.assertNoFailures(t)
		lines := endLines(t, f, unclaimed.ID)
		if len(lines) != 1 {
			t.Fatalf("%d export ended lines, want 1", len(lines))
		}
		assertEndLine(t, lines[0], endLine{
			accountID: session.Account.ID, selected: 1, outcome: "not_started", reason: "browser_did_not_fetch",
		})
	})
}

// endLine is what an export ended line holds besides its export ID.
type endLine struct {
	accountID                   int64
	selected, exported, leftOut int
	bytesSent                   int64
	outcome, reason             string
	leftOutIDs                  []int64
}

// assertEndLine checks every field of an export ended line. JSON numbers
// decode as float64.
func assertEndLine(t *testing.T, line map[string]any, want endLine) {
	t.Helper()
	var ids []int64
	list, ok := line["left_out_ids"].([]any)
	for _, id := range list {
		number, isNumber := id.(float64)
		ok = ok && isNumber
		ids = append(ids, int64(number))
	}
	if !ok || line["account_id"] != float64(want.accountID) || line["selected"] != float64(want.selected) ||
		line["exported"] != float64(want.exported) || line["left_out"] != float64(want.leftOut) ||
		line["bytes_sent"] != float64(want.bytesSent) || line["outcome"] != want.outcome ||
		line["reason"] != want.reason || !slices.Equal(ids, want.leftOutIDs) || line["time"] == nil {
		t.Errorf("export ended line = %v, want %+v", line, want)
	}
}

// Each write moves the deadline NoProgress ahead, so a slow transfer goes on,
// and one that makes no progress for NoProgress stops. A reader that stops
// reading is no failure of the archive.
func TestExportStalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixtureAt(t, time.Now)
		session := f.session(t, "admin@example.test")
		e := f.start(t, session, []int64{f.importMail(t, mail("stalled"))})
		claimed := f.claim(t, e, session)
		conn := newStallingConn(1)

		began := time.Now()
		err := f.module.Send(context.Background(), claimed, conn)

		if err == nil {
			t.Fatal("Send returned nil, want an error")
		}
		// A deadline fixed at the first write would have passed at 60 s.
		if waited, want := time.Since(began), acceptAfter+NoProgress; waited != want {
			t.Errorf("Send returned after %v, want %v: one write that took %v, then %v without progress",
				waited, want, acceptAfter, NoProgress)
		}
		assertEnded(t, e, Stopped, StopNoProgress)
		f.assertNoFailures(t)
	})
}

// Shutdown ends every running export at once: a write that waits on a
// reader fails, and an export the browser hasn't fetched yet ends too. Each
// gets one end line, written by Stop, because a run held in a write might
// never get to write it.
func TestStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixtureAt(t, time.Now)
		session := f.session(t, "admin@example.test")
		ids := []int64{f.importMail(t, mail("stopped"))}
		waiting := f.start(t, session, ids)
		sending := f.start(t, session, ids)
		claimed := f.claim(t, sending, session)
		conn := newStallingConn(0)
		sent := make(chan error, 1)
		go func() { sent <- f.module.Send(context.Background(), claimed, conn) }()
		time.Sleep(time.Second)
		synctest.Wait()

		stoppedAt := time.Now()
		f.module.Stop()
		err := <-sent

		if err == nil {
			t.Error("Send returned nil, want an error")
		}
		if waited := time.Since(stoppedAt); waited != 0 {
			t.Errorf("the blocked write returned %v after Stop, want at once", waited)
		}
		assertEnded(t, waiting, Stopped, StopServerStopped)
		assertEnded(t, sending, Stopped, StopServerStopped)
		if deadlines := conn.setDeadlines(); len(deadlines) == 0 || !deadlines[len(deadlines)-1].Equal(stoppedAt) {
			t.Errorf("deadlines set = %v, want the last at Stop's %v", deadlines, stoppedAt)
		}
		for _, e := range []*Export{waiting, sending} {
			if lines := endLines(t, f, e.ID); len(lines) != 1 {
				t.Errorf("export %s has %d end lines, want 1", e.ID, len(lines))
			} else {
				assertEndLine(t, lines[0], endLine{
					accountID: session.Account.ID, selected: 1, outcome: "stopped", reason: "server_stopped",
					bytesSent: e.View().BytesSent,
				})
			}
		}
		if _, err := f.module.Claim(waiting.ID, session.Key); !errors.Is(err, ErrNotClaimable) {
			t.Errorf("a claim after Stop: %v, want ErrNotClaimable", err)
		}
		f.assertNoFailures(t)
	})
}

// A run between two writes when Stop comes can't move the deadline back
// with its next write: that write fails before it reaches the connection.
func TestStopBetweenWrites(t *testing.T) {
	f := newFixture(t)
	session := f.session(t, "admin@example.test")
	e := f.start(t, session, []int64{f.importMail(t, mail("one")), f.importMail(t, mail("two"))})
	claimed := f.claim(t, e, session)
	conn := &deadlineConn{}
	conn.onWrite = func() {
		if conn.writes == 1 {
			f.module.Stop()
		}
	}

	err := f.module.Send(context.Background(), claimed, conn)

	if err == nil {
		t.Fatal("Send returned nil, want an error")
	}
	if conn.writes != 1 {
		t.Errorf("the connection got %d writes, want only the one during which Stop came", conn.writes)
	}
	if last := conn.deadlines[len(conn.deadlines)-1]; time.Until(last) > 0 {
		t.Errorf("the last deadline set is %v ahead, want Stop's, which has passed", time.Until(last))
	}
	assertEnded(t, e, Stopped, StopServerStopped)
	if lines := endLines(t, f, e.ID); len(lines) != 1 {
		t.Errorf("%d end lines, want 1", len(lines))
	}
}

// deadlineConn keeps the bytes and every deadline set, and calls onWrite
// during each write.
type deadlineConn struct {
	writes    int
	deadlines []time.Time
	onWrite   func()
}

func (c *deadlineConn) Write(p []byte) (int, error) {
	c.writes++
	if c.onWrite != nil {
		c.onWrite()
	}
	return len(p), nil
}

func (c *deadlineConn) Flush() error { return nil }

func (c *deadlineConn) SetWriteDeadline(t time.Time) error {
	c.deadlines = append(c.deadlines, t)
	return nil
}

// Once Stop has run, a selection that passed its checks starts nothing, so
// no export is left without an end line when the process exits.
func TestStartAfterStop(t *testing.T) {
	f := newFixture(t)
	session := f.session(t, "admin@example.test")
	ids := []int64{f.importMail(t, mail("late"))}
	f.module.Stop()

	e, err := f.module.Start(context.Background(), session, ids)

	if err == nil || e != nil {
		t.Fatalf("Start after Stop = %v, %v; want an error", e, err)
	}
	if lines := f.log.lines(t, "export started"); len(lines) != 0 {
		t.Errorf("export started lines = %v, want none", lines)
	}
}

// The newest KeptFinished finished records stay, for pages that read an
// outcome late. A finished record holds no snapshot.
func TestKeptRecords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixtureAt(t, time.Now)
		session := f.session(t, "admin@example.test")
		ids := []int64{f.importMail(t, mail("kept"))}
		exports := make([]*Export, KeptFinished+1)
		for i := range exports {
			exports[i] = f.start(t, session, ids)
			// Apart, so they end in the order they started.
			time.Sleep(time.Millisecond)
		}

		time.Sleep(FileWindow)
		synctest.Wait()

		if _, ok := f.module.View(exports[0].ID); ok {
			t.Error("the oldest finished record is still kept")
		}
		for _, e := range exports[1:] {
			if _, ok := f.module.View(e.ID); !ok {
				t.Fatalf("finished record %s is gone, want the newest %d kept", e.ID, KeptFinished)
			}
		}
		e := exports[len(exports)-1]
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.state != NotStarted || e.items != nil || e.history != nil {
			t.Errorf("finished record is %v with %d items and %d histories, want not_started with none",
				e.state, len(e.items), len(e.history))
		}
	})
}
