// Package export writes a selection of archived messages, each with its
// history, into one ZIP file that the browser downloads. It owns the export
// records, which live in memory until the server stops, and the run that
// writes each file. It owns no table and only reads the archive.
package export

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/collect"
	"github.com/maltehedderich/mailarkiv/internal/identity"
	"github.com/maltehedderich/mailarkiv/internal/intake"
)

const (
	// MaxMessages is the most messages one export takes.
	MaxMessages = 10_000
	// FileWindow is how long after the start the browser may fetch the file.
	FileWindow = 60 * time.Second
	// NoProgress is how long a write may make no progress before the export
	// stops. It matches web's bound for imports and single downloads.
	NoProgress = 60 * time.Second
	// KeptFinished is how many finished records are kept.
	KeptFinished = 1_000
	// MaxBody bounds the request that starts an export: 10,000 IDs of up to
	// 19 digits, with commas and the field name.
	MaxBody = 256 << 10
)

// ErrNotClaimable is the one answer to every claim that fails, so a caller
// can't tell an unknown export from another session's, a second claim, or a
// late one.
var ErrNotClaimable = errors.New("no export to claim")

// State is where an export is. Sent, Incomplete, Stopped, and NotStarted are
// final.
type State struct{ name string }

var (
	Waiting    = State{"waiting"}
	Sending    = State{"sending"}
	Sent       = State{"sent"}
	Incomplete = State{"incomplete"}
	Stopped    = State{"stopped"}
	NotStarted = State{"not_started"}
)

// String returns the state's name, which the API shares.
func (s State) String() string { return s.name }

// Reason is why an export stopped or didn't start. The zero value means none.
type Reason struct{ name string }

var (
	StopTransferBroke  = Reason{"transfer_broke"}
	StopNoProgress     = Reason{"no_progress"}
	StopSessionEnded   = Reason{"session_ended"}
	StopServerStopped  = Reason{"server_stopped"}
	StopReadFailed     = Reason{"read_failed"}
	BrowserDidNotFetch = Reason{"browser_did_not_fetch"}
)

// String returns the reason's name, which the API shares.
func (r Reason) String() string { return r.name }

// LeftOutReason is why a message isn't in the file.
type LeftOutReason struct{ name string }

var (
	OriginalMissing = LeftOutReason{"stored_original_missing"}
	OriginalDamaged = LeftOutReason{"stored_original_damaged"}
)

// String returns the reason's name, which the API shares.
func (r LeftOutReason) String() string { return r.name }

// LeftOut is a selected message the file doesn't hold.
type LeftOut struct {
	MessageID int64
	Reason    LeftOutReason
}

// UnavailableError lists the selected messages whose originals failed the
// check before the download, in list order. No export starts.
type UnavailableError struct {
	Messages []archive.Unavailable
}

func (e *UnavailableError) Error() string {
	return fmt.Sprintf("%d selected originals are missing or have another size", len(e.Messages))
}

// Config is what the module needs. Now is the clock for the records' times
// and windows, which tests replace.
type Config struct {
	Archive  *archive.Archive
	Collect  *collect.Collector
	Intake   *intake.Intake
	Identity *identity.Identity
	Logger   *slog.Logger
	Now      func() time.Time
}

// Module holds the export records. It is safe for concurrent use.
type Module struct {
	config Config

	snapshot sync.RWMutex
	mu       sync.Mutex
	exports  map[string]*Export
	// finished holds the IDs of finished exports, oldest first. Only the
	// newest KeptFinished stay.
	finished []string
	// stopping is set by Stop. No export starts after it.
	stopping bool
}

// errStopping refuses a start once the server is shutting down.
var errStopping = errors.New("the server is stopping")

func New(config Config) *Module {
	return &Module{config: config, exports: map[string]*Export{}}
}

// Export is one run from a start that passed its checks to its outcome. The
// exported fields don't change after Start. The rest change while the file is
// sent; View reads them.
type Export struct {
	// ID is 16 random bytes in unpadded base64url, and never reused.
	ID        string
	AccountID int64
	// AccountEmail is for the manifest only. It is never logged.
	AccountEmail string
	// SessionKey names the session that may fetch the file.
	SessionKey identity.SessionKey
	// StartedAt is in UTC, cut to the millisecond.
	StartedAt time.Time

	mu sync.Mutex
	// items is the snapshot, in list order, and history[i] is items[i]'s
	// history as the manifest writes it. Both are dropped when the export
	// ends.
	items     []archive.Item
	history   [][]historyEntry
	selected  int
	state     State
	done      int
	exported  int
	leftOut   []LeftOut
	bytesSent int64
	// reason is set only in Stopped and NotStarted.
	reason Reason
	// timer ends the export as NotStarted unless the browser claims it in
	// time.
	timer *time.Timer
	// conn and cancel are the run's, set once Send starts, so Stop can end a
	// run that waits on a write.
	conn   Conn
	cancel context.CancelFunc
}

// final reports whether the export has reached its outcome.
func (s State) final() bool { return s != Waiting && s != Sending }

// FileName is the name the browser saves the file under.
func (e *Export) FileName() string {
	return "mailarkiv-export-" + e.StartedAt.Format("20060102T150405") + "Z.zip"
}

// View is a copy of an export's record at one moment.
type View struct {
	ID        string
	FileName  string
	StartedAt time.Time
	State     State
	Selected  int
	// Done counts messages written or left out.
	Done      int
	Exported  int
	LeftOut   []LeftOut
	BytesSent int64
	// Reason is zero unless State is Stopped or NotStarted.
	Reason Reason
}

func (e *Export) View() View {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.view()
}

// view needs e.mu held.
func (e *Export) view() View {
	return View{
		ID:        e.ID,
		FileName:  e.FileName(),
		StartedAt: e.StartedAt,
		State:     e.state,
		Selected:  e.selected,
		Done:      e.done,
		Exported:  e.exported,
		LeftOut:   slices.Clone(e.leftOut),
		BytesSent: e.bytesSent,
		Reason:    e.reason,
	}
}

// View returns the record of the export with this ID.
func (m *Module) View(id string) (View, bool) {
	m.mu.Lock()
	e, ok := m.exports[id]
	m.mu.Unlock()
	if !ok {
		return View{}, false
	}
	return e.View(), true
}

// Start reads the selection and checks that every original is in place. ids
// must not repeat. It returns *archive.UnknownMessagesError when an ID names
// no message, and *UnavailableError when an original is missing or has
// another size. Either way no export starts. The browser has FileWindow to
// claim the export, or it ends as NotStarted.
func (m *Module) Start(ctx context.Context, session identity.Session, ids []int64) (*Export, error) {
	if len(ids) == 0 || len(ids) > MaxMessages {
		return nil, fmt.Errorf("an export takes 1 to %d messages, not %d", MaxMessages, len(ids))
	}
	m.snapshot.RLock()
	defer m.snapshot.RUnlock()
	items, err := m.config.Archive.Snapshot(ctx, ids)
	if err != nil {
		return nil, err
	}
	history, err := m.readHistory(ctx, items)
	if err != nil {
		return nil, err
	}
	unavailable, err := m.config.Archive.CheckStored(ctx, items)
	if err != nil {
		return nil, fmt.Errorf("check the stored originals: %w", err)
	}
	if len(unavailable) > 0 {
		m.logRefused(ctx, session.Account.ID, len(items), unavailable)
		return nil, &UnavailableError{Messages: unavailable}
	}

	e := &Export{
		AccountID:    session.Account.ID,
		AccountEmail: session.Account.Email,
		SessionKey:   session.Key,
		StartedAt:    m.config.Now().UTC().Truncate(time.Millisecond),
		items:        items,
		history:      history,
		selected:     len(items),
		state:        Waiting,
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping {
		return nil, errStopping
	}
	for {
		e.ID = newID()
		if _, taken := m.exports[e.ID]; !taken {
			break
		}
	}
	m.exports[e.ID] = e
	// Logged under m.mu, so Stop can't log this export's end first.
	m.logStarted(ctx, e)
	e.mu.Lock()
	e.timer = time.AfterFunc(FileWindow, func() {
		m.finish(e, Waiting, NotStarted, BrowserDidNotFetch)
	})
	e.mu.Unlock()
	return e, nil
}

// readHistory writes each item's history as the manifest will, with the
// labels of every folder and SMTP source the entries name read in one call
// each. The manifest keeps each label exactly, and JSON would replace bytes
// that aren't UTF-8, so such a label refuses the export. The error names the
// folder or source and the field, never the value, because the server logs it.
func (m *Module) readHistory(ctx context.Context, items []archive.Item) ([][]historyEntry, error) {
	folderIDs, sourceIDs := map[int64]bool{}, map[int64]bool{}
	for _, item := range items {
		for _, entry := range item.History {
			switch entry := entry.(type) {
			case archive.CollectionEntry:
				folderIDs[entry.FolderID] = true
			case archive.DeliveryEntry:
				sourceIDs[entry.SourceID] = true
			}
		}
	}
	var labels historyLabels
	var err error
	if labels.folders, err = m.config.Collect.Labels(ctx, slices.Collect(maps.Keys(folderIDs))); err != nil {
		return nil, err
	}
	if labels.smtpSources, err = m.config.Intake.Labels(ctx, slices.Collect(maps.Keys(sourceIDs))); err != nil {
		return nil, err
	}
	for id, label := range labels.smtpSources {
		if !utf8.ValidString(label.Name) {
			return nil, fmt.Errorf("SMTP source %d has a name that isn't valid UTF-8", id)
		}
	}
	for id, label := range labels.folders {
		for _, field := range []struct{ name, value string }{
			{"folder name", label.Folder},
			{"source name", label.Source.Name},
			{"host", label.Source.Host},
			{"user name", label.Source.UserName},
		} {
			if !utf8.ValidString(field.value) {
				return nil, fmt.Errorf("folder %d has a %s that isn't valid UTF-8", id, field.name)
			}
		}
	}

	history := make([][]historyEntry, len(items))
	for i, item := range items {
		if history[i], err = writeHistory(item.History, labels); err != nil {
			return nil, fmt.Errorf("message %d: %w", item.MessageID, err)
		}
	}
	return history, nil
}

func newID() string {
	var raw [16]byte
	rand.Read(raw[:])
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

// Claim hands the export to the file request that may send it: one that
// carries the starting session's key, comes before FileWindow has passed
// since StartedAt, and comes first. Every other request gets
// ErrNotClaimable.
func (m *Module) Claim(id string, key identity.SessionKey) (*Export, error) {
	var claimed *Export
	err := m.whileClaimable(id, key, func(e *Export) {
		e.state = Sending
		e.timer.Stop()
		claimed = e
	})
	return claimed, err
}

// Selected returns the ID of every message in an export that Claim would hand
// over right now, or ErrNotClaimable. The export stays claimable.
func (m *Module) Selected(id string, key identity.SessionKey) ([]int64, error) {
	var ids []int64
	err := m.whileClaimable(id, key, func(e *Export) {
		for _, item := range e.items {
			ids = append(ids, item.MessageID)
		}
	})
	return ids, err
}

// whileClaimable runs fn on the locked export, or returns ErrNotClaimable by
// Claim's rules.
func (m *Module) whileClaimable(id string, key identity.SessionKey, fn func(*Export)) error {
	m.mu.Lock()
	e, ok := m.exports[id]
	m.mu.Unlock()
	if !ok {
		return ErrNotClaimable
	}
	now := m.config.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state != Waiting || e.SessionKey != key || now.Sub(e.StartedAt) >= FileWindow {
		return ErrNotClaimable
	}
	fn(e)
	return nil
}

// finish moves e from the state from to its outcome, logs the end line, and
// drops the snapshot. It does nothing, and returns false, when e has left
// from, so every export ends and logs once, whichever of the run, the timer,
// and Stop gets there first.
func (m *Module) finish(e *Export, from, state State, reason Reason) bool {
	e.mu.Lock()
	if e.state != from {
		e.mu.Unlock()
		return false
	}
	e.state, e.reason = state, reason
	e.items, e.history = nil, nil
	e.timer.Stop()
	view := e.view()
	e.mu.Unlock()

	m.logEnded(e, view)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.finished = append(m.finished, e.ID)
	if len(m.finished) > KeptFinished {
		delete(m.exports, m.finished[0])
		m.finished = slices.Delete(m.finished, 0, 1)
	}
	return true
}

// Stop ends every export that hasn't reached its outcome as Stopped with
// StopServerStopped, and no export starts after it. A run waiting on a write
// fails at once, because its write deadline moves to now and its next write
// can't move it back. The server calls Stop as it shuts down, because a
// request in progress doesn't see its context end then.
func (m *Module) Stop() {
	m.mu.Lock()
	m.stopping = true
	running := make([]*Export, 0, len(m.exports))
	for _, e := range m.exports {
		running = append(running, e)
	}
	m.mu.Unlock()

	for _, e := range running {
		if m.finish(e, Waiting, Stopped, StopServerStopped) {
			continue
		}
		if m.finish(e, Sending, Stopped, StopServerStopped) {
			e.abort()
		}
	}
}

// abort ends the run of a stopped export: its context ends, and a write it
// waits on fails at once.
func (e *Export) abort() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cancel != nil {
		e.cancel()
	}
	if e.conn != nil {
		// A connection that can't take a deadline is already broken, and the
		// run's next write reports that.
		_ = e.conn.SetWriteDeadline(time.Now())
	}
}

// WithoutExport excludes new snapshots through the deletion transaction.
func (m *Module) WithoutExport(ids []int64, remove func() error) error {
	m.snapshot.Lock()
	defer m.snapshot.Unlock()
	selected := make(map[int64]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.exports {
		e.mu.Lock()
		for _, item := range e.items {
			if selected[item.MessageID] {
				e.mu.Unlock()
				return archive.ErrBusy
			}
		}
		e.mu.Unlock()
	}
	return remove()
}
