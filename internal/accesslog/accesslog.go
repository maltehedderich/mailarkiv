// Package accesslog owns the record of who did what in the archive: the
// access_log_state, access_record, and access_record_message tables.
// docs/adr/0026-access-log-in-the-catalog.md says what is recorded and why.
package accesslog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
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
	SignInPassword     = Action{"sign_in_password"}
	SignInProvider     = Action{"sign_in_provider"}
	SignOut            = Action{"sign_out"}
	Search             = Action{"search"}
	MessageOpen        = Action{"message_open"}
	OriginalDownload   = Action{"original_download"}
	AttachmentDownload = Action{"attachment_download"}
	ExportDownload     = Action{"export_download"}
	MessageImport      = Action{"message_import"}
	MessageDelete      = Action{"message_delete"}
	ProcessingRetry    = Action{"processing_retry"}

	IMAPSourceAdd    = Action{"imap_source_add"}
	IMAPSourceEdit   = Action{"imap_source_edit"}
	IMAPSourcePause  = Action{"imap_source_pause"}
	IMAPSourceResume = Action{"imap_source_resume"}
	IMAPSourceSync   = Action{"imap_source_sync"}
	IMAPSourceRemove = Action{"imap_source_remove"}
	// IMAPSourceSignIn is a finished sign-in at the OAuth provider. It names the
	// source it connected again, and none for a new mailbox.
	IMAPSourceSignIn = Action{"imap_source_sign_in"}
	// OAuthClientSave replaces the client that every mailbox at the provider
	// signs in with.
	OAuthClientSave = Action{"oauth_client_save"}

	SMTPSourceAdd            = Action{"smtp_source_add"}
	SMTPSourceEdit           = Action{"smtp_source_edit"}
	SMTPSourceReplaceAddress = Action{"smtp_source_replace_address"}
	SMTPSourceRemove         = Action{"smtp_source_remove"}

	IntegrityCheckStart = Action{"integrity_check_start"}
	SearchRebuildStart  = Action{"search_rebuild_start"}
	LogOpen             = Action{"access_log_open"}

	AccountCreate      = Action{"account_create"}
	AccountSetPassword = Action{"account_set_password"}
	AccountDisable     = Action{"account_disable"}
	AccountEnable      = Action{"account_enable"}
	accountBlocked     = Action{"account_blocked"}
	recordingOn        = Action{"recording_on"}
	recordingOff       = Action{"recording_off"}
)

// Actor is who acted.
type Actor string

const (
	// Person is someone with an account.
	Person Actor = "person"
	// Host is whoever ran an account command on the server's host.
	Host Actor = "host"
	// Server is MailArkiv itself.
	Server Actor = "server"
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
	// MessageID, IMAPSourceID, and SMTPSourceID are what the request named,
	// which may not exist, or 0 for an action that is about none.
	MessageID    int64
	IMAPSourceID int64
	SMTPSourceID int64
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
		// Turning it off is recorded too, so this doesn't ask the state.
		_, err := tx.ExecContext(ctx,
			"INSERT INTO access_record (recorded_at, actor, action, outcome) VALUES (?, ?, ?, ?)",
			l.now().UnixMilli(), string(Server), action.name, string(Done))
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
			`INSERT INTO access_record (recorded_at, actor, account_id, action, outcome, imap_source_id, smtp_source_id)
			 SELECT ?, ?, ?, ?, ?, NULLIF(?, 0), NULLIF(?, 0) FROM access_log_state WHERE recording = 1
			 RETURNING id`,
			at.UnixMilli(), string(Person), request.AccountID, request.Action.name, string(Unknown),
			request.IMAPSourceID, request.SMTPSourceID).Scan(&id)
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

// AddMessages names messages that the request's path didn't. No ID may repeat.
func (r *Record) AddMessages(ctx context.Context, ids []int64) error {
	list, err := json.Marshal(ids)
	if err != nil {
		return fmt.Errorf("name the messages of access record %d: %w", r.id, err)
	}
	return r.write(ctx, "name the messages",
		"INSERT INTO access_record_message (message_id, record_id) SELECT value, ? FROM json_each(?)", r.id, string(list))
}

// SetIMAPSource names the source that the request added or connected again.
func (r *Record) SetIMAPSource(ctx context.Context, sourceID int64) error {
	return r.write(ctx, "name the source", "UPDATE access_record SET imap_source_id = ? WHERE id = ?", sourceID, r.id)
}

// SetSMTPSource is SetIMAPSource for a mail server.
func (r *Record) SetSMTPSource(ctx context.Context, sourceID int64) error {
	return r.write(ctx, "name the source", "UPDATE access_record SET smtp_source_id = ? WHERE id = ?", sourceID, r.id)
}

// Finish saves how a request ended. A shared record keeps Done once one of its
// requests succeeded.
func (r *Record) Finish(ctx context.Context, outcome Outcome) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return nil
	}
	if err := r.write(ctx, "save the outcome", "UPDATE access_record SET outcome = ? WHERE id = ?", string(outcome), r.id); err != nil {
		return err
	}
	r.done = outcome == Done
	return nil
}

// write runs a statement about the record, also after the caller has left.
// what says what it does, for the error.
func (r *Record) write(ctx context.Context, what, statement string, args ...any) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveLimit)
	defer cancel()
	if _, err := r.log.db.Writer.ExecContext(ctx, statement, args...); err != nil {
		return fmt.Errorf("%s of access record %d: %w", what, r.id, err)
	}
	return nil
}

// Entry is a record as the log lists it.
type Entry struct {
	ID    int64
	At    time.Time
	Actor Actor
	// AccountID is the person's account, or nil for another actor.
	AccountID *int64
	Action    string
	Outcome   Outcome
	// AboutAccountID is the account that was changed, or nil.
	AboutAccountID *int64
	// IMAPSourceID and SMTPSourceID may name a source that never existed.
	IMAPSourceID *int64
	SMTPSourceID *int64
	// Messages is how many messages the action was about.
	Messages int
	// MessageID is the message when there is one, and nil otherwise.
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
			`SELECT id, recorded_at, actor, account_id, action, outcome, about_account_id, imap_source_id, smtp_source_id,
			        (SELECT COUNT(*) FROM access_record_message WHERE record_id = access_record.id),
			        (SELECT MIN(message_id) FROM access_record_message WHERE record_id = access_record.id)
			 FROM access_record ORDER BY id DESC LIMIT ? OFFSET ?`, PageSize, offset)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var entry Entry
			var at int64
			if err := rows.Scan(&entry.ID, &at, &entry.Actor, &entry.AccountID, &entry.Action, &entry.Outcome,
				&entry.AboutAccountID, &entry.IMAPSourceID, &entry.SMTPSourceID, &entry.Messages, &entry.MessageID); err != nil {
				return err
			}
			entry.At = time.UnixMilli(at).UTC()
			if entry.Messages > 1 {
				entry.MessageID = nil
			}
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
