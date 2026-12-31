// Package accesslog owns the record of who did what in the archive: the
// access_log_state, access_record, and access_record_message tables.
// docs/adr/0026-access-log-in-the-catalog.md says what is recorded and why.
package accesslog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"sync"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

const (
	// PageSize is how many records List returns at most.
	PageSize = 50

	// saveLimit is how long a request waits for its record to be saved.
	saveLimit = 5 * time.Second

	// sharedFor is how long repeated requests share a record.
	sharedFor = time.Minute
)

// Action is what someone did. Only this package can make one, so the catalog
// holds no name that isn't listed here. The zero value is no action.
type Action struct{ name string }

var (
	MessageOpen        = Action{"message_open"}
	OriginalDownload   = Action{"original_download"}
	AttachmentDownload = Action{"attachment_download"}
	LogOpen            = Action{"access_log_open"}
	recordingOn        = Action{"recording_on"}
	recordingOff       = Action{"recording_off"}
)

// isShared reports whether repeated requests count once. The interface reads a
// message in several requests, and the log a page at a time.
func (a Action) isShared() bool { return a == MessageOpen || a == LogOpen }

// Outcome is how a request ended.
type Outcome string

const (
	// Unknown is the outcome until Finish, and stays if the server stops first.
	Unknown Outcome = "unknown"
	Done    Outcome = "done"
	Refused Outcome = "refused"
	Failed  Outcome = "failed"
	// Cut means that the answer broke off, or that nobody waited for it.
	Cut Outcome = "cut"
)

// Request is something a signed-in person asks for.
type Request struct {
	// Session names the session. Only requests of one session share a record.
	Session   [sha256.Size]byte
	AccountID int64
	Action    Action
	// MessageID is the message as the request named it, which may not exist, or
	// 0 for an action that is about none.
	MessageID int64
}

// Log is safe for concurrent use.
type Log struct {
	db  *sqlitedb.DB
	now func() time.Time

	mu     sync.Mutex
	shared map[Request]*Record
}

// New returns the module over an open catalog. now is the clock, which tests
// replace.
func New(db *sqlitedb.DB, now func() time.Time) *Log {
	return &Log{db: db, now: now, shared: map[Request]*Record{}}
}

// SetRecording turns recording on or off for everyone who writes to the
// catalog. A change leaves a record, so a reader can tell a quiet week from one
// that wasn't recorded.
func (l *Log) SetRecording(ctx context.Context, on bool) error {
	err := sqlitedb.InTx(ctx, l.db.Writer, func(tx *sql.Tx) error {
		var was bool
		if err := tx.QueryRowContext(ctx, "SELECT recording FROM access_log_state").Scan(&was); err != nil {
			return err
		}
		if was == on {
			return nil
		}
		if _, err := tx.ExecContext(ctx, "UPDATE access_log_state SET recording = ?", on); err != nil {
			return err
		}
		action := recordingOff
		if on {
			action = recordingOn
		}
		_, err := tx.ExecContext(ctx,
			"INSERT INTO access_record (recorded_at, actor, action, outcome) VALUES (?, 'server', ?, ?)",
			l.now().UnixMilli(), action.name, string(Done))
		return err
	})
	if err != nil {
		return fmt.Errorf("set whether access is recorded: %w", err)
	}
	return nil
}

// Record is the saved record of a request, or of several that share it.
type Record struct {
	log *Log
	at  time.Time
	// saved is closed once id or err is set.
	saved chan struct{}
	id    int64
	err   error

	mu   sync.Mutex
	done bool
}

// ID returns the record's ID.
func (r *Record) ID() int64 { return r.id }

// Begin saves a record of the request, or finds the one it shares. On an error
// there is no record, and the caller must not do what was asked. The caller's
// leaving doesn't stop the save, because others may wait for the same record.
func (l *Log) Begin(ctx context.Context, request Request) (*Record, error) {
	record, isNew := l.claim(request)
	if isNew {
		record.id, record.err = l.save(context.WithoutCancel(ctx), request, record.at)
		if record.err != nil {
			l.forget(request, record)
		}
		close(record.saved)
	}
	<-record.saved
	if record.err != nil {
		return nil, fmt.Errorf("record the access: %w", record.err)
	}
	return record, nil
}

// claim returns the record the request shares, or a new one that the caller
// has to save.
func (l *Log) claim(request Request) (record *Record, isNew bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	maps.DeleteFunc(l.shared, func(_ Request, r *Record) bool { return now.Sub(r.at) >= sharedFor })
	if record, ok := l.shared[request]; ok {
		return record, false
	}
	record = &Record{log: l, at: now, saved: make(chan struct{})}
	if request.Action.isShared() {
		l.shared[request] = record
	}
	return record, true
}

// forget lets the next request try again after a save that failed.
func (l *Log) forget(request Request, record *Record) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.shared[request] == record {
		delete(l.shared, request)
	}
}

func (l *Log) save(ctx context.Context, request Request, at time.Time) (int64, error) {
	if request.Action == (Action{}) {
		return 0, errors.New("the request names no action")
	}
	ctx, cancel := context.WithTimeout(ctx, saveLimit)
	defer cancel()
	var id int64
	err := sqlitedb.InTx(ctx, l.db.Writer, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx,
			`INSERT INTO access_record (recorded_at, actor, account_id, action, outcome)
			 SELECT ?, 'person', ?, ?, ? FROM access_log_state WHERE recording = 1
			 RETURNING id`,
			at.UnixMilli(), request.AccountID, request.Action.name, string(Unknown)).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("the catalog says that recording is off")
		}
		if err != nil || request.MessageID == 0 {
			return err
		}
		_, err = tx.ExecContext(ctx,
			"INSERT INTO access_record_message (message_id, record_id) VALUES (?, ?)", request.MessageID, id)
		return err
	})
	return id, err
}

// Finish saves how a request ended. A shared record keeps Done once one of its
// requests succeeded.
func (r *Record) Finish(ctx context.Context, outcome Outcome) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveLimit)
	defer cancel()
	if _, err := r.log.db.Writer.ExecContext(ctx,
		"UPDATE access_record SET outcome = ? WHERE id = ?", string(outcome), r.id); err != nil {
		return fmt.Errorf("save the outcome of access record %d: %w", r.id, err)
	}
	r.done = outcome == Done
	return nil
}

// Entry is a record as the screen shows it.
type Entry struct {
	ID int64
	At time.Time
	// AccountEmail is nil when the server itself acted.
	AccountEmail *string
	Action       string
	Outcome      Outcome
	// MessageID is nil when the action was about no message.
	MessageID *int64
}

// Page is one page of the log, newest first, and how many records there are.
type Page struct {
	Entries []Entry
	Total   int
}

// List returns a page of the log, counted from 1. A page past the end is empty.
func (l *Log) List(ctx context.Context, page int) (Page, error) {
	if page < 1 {
		return Page{}, fmt.Errorf("list access records: page %d: pages count from 1", page)
	}
	// A page so far past the end that its offset overflows still lists nothing.
	offset := math.MaxInt
	if page-1 <= math.MaxInt/PageSize {
		offset = (page - 1) * PageSize
	}
	result := Page{Entries: []Entry{}}
	// One read transaction, so the entries and the total come from one snapshot.
	err := sqlitedb.InTx(ctx, l.db.Reader, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			`SELECT r.id, r.recorded_at, account.email, r.action, r.outcome,
			        (SELECT MIN(m.message_id) FROM access_record_message m WHERE m.record_id = r.id)
			 FROM access_record r LEFT JOIN account ON account.id = r.account_id
			 ORDER BY r.id DESC LIMIT ? OFFSET ?`, PageSize, offset)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var entry Entry
			var at int64
			if err := rows.Scan(&entry.ID, &at, &entry.AccountEmail, &entry.Action, &entry.Outcome, &entry.MessageID); err != nil {
				return err
			}
			entry.At = time.UnixMilli(at).UTC()
			result.Entries = append(result.Entries, entry)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM access_record").Scan(&result.Total)
	})
	if err != nil {
		return Page{}, fmt.Errorf("list access records: %w", err)
	}
	return result, nil
}
