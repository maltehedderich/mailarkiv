package accesslog

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

const (
	// PageSize is how many records List returns at most.
	PageSize = 50

	// batchSize is how many records Older returns at most.
	batchSize = 500
)

// Filter narrows the log. A field with its zero value narrows nothing.
type Filter struct {
	// AccountID is the person who acted. What the host or the server did to an
	// account isn't something its person did.
	AccountID int64
	// MessageID is what the action was about, alone or among others.
	MessageID int64
	// Action is a name as Entry has it.
	Action string
	// From is the first instant, and Before the one after the last.
	From, Before time.Time
}

// where returns the filter as an SQL condition with its arguments.
func (f Filter) where() (string, []any) {
	conditions, args := []string{"TRUE"}, []any{}
	add := func(condition string, arg any) {
		conditions, args = append(conditions, condition), append(args, arg)
	}
	if f.AccountID != 0 {
		add("account_id = ?", f.AccountID)
	}
	if f.MessageID != 0 {
		add("id IN (SELECT record_id FROM access_record_message WHERE message_id = ?)", f.MessageID)
	}
	if f.Action != "" {
		add("action = ?", f.Action)
	}
	// The + keeps SQLite off the index by time. With it, SQLite would sort
	// every match by ID before it cuts out a page.
	if !f.From.IsZero() {
		add("+recorded_at >= ?", f.From.UnixMilli())
	}
	if !f.Before.IsZero() {
		add("+recorded_at < ?", f.Before.UnixMilli())
	}
	return strings.Join(conditions, " AND "), args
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

// Page is one page of the matching records, newest first, and how many match.
type Page struct {
	Entries []Entry
	Total   int
}

// List returns a page of the matching records, counted from 1. A page past the
// end is empty.
func (l *Log) List(ctx context.Context, filter Filter, page int) (Page, error) {
	if page < 1 {
		return Page{}, fmt.Errorf("list access records: page %d: pages count from 1", page)
	}
	// A page so far past the end that its offset overflows still lists nothing.
	offset := math.MaxInt
	if page-1 <= math.MaxInt/PageSize {
		offset = (page - 1) * PageSize
	}
	where, args := filter.where()
	var result Page
	// One read transaction, so the entries and the total come from one snapshot.
	err := sqlitedb.InTx(ctx, l.db.Reader, func(tx *sql.Tx) error {
		var err error
		if result.Entries, err = readEntries(ctx, tx, where, args, PageSize, offset); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM access_record WHERE "+where, args...).Scan(&result.Total)
	})
	if err != nil {
		return Page{}, fmt.Errorf("list access records: %w", err)
	}
	return result, nil
}

// Older returns the newest matching records from before the given record, up to
// a fixed number of them, and none at the end. Reading the whole log this way
// takes many short reads, so a slow reader doesn't keep the catalog's
// write-ahead log from being emptied.
func (l *Log) Older(ctx context.Context, filter Filter, recordID int64) ([]Entry, error) {
	where, args := filter.where()
	entries, err := readEntries(ctx, l.db.Reader, where+" AND id < ?", append(args, recordID), batchSize, 0)
	if err != nil {
		return nil, fmt.Errorf("read access records before %d: %w", recordID, err)
	}
	return entries, nil
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func readEntries(ctx context.Context, db querier, where string, args []any, limit, offset int) ([]Entry, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT id, recorded_at, actor, account_id, action, outcome, about_account_id, imap_source_id, smtp_source_id,
		        (SELECT COUNT(*) FROM access_record_message WHERE record_id = access_record.id),
		        (SELECT MIN(message_id) FROM access_record_message WHERE record_id = access_record.id)
		 FROM access_record WHERE `+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []Entry{}
	for rows.Next() {
		var entry Entry
		var at int64
		if err := rows.Scan(&entry.ID, &at, &entry.Actor, &entry.AccountID, &entry.Action, &entry.Outcome,
			&entry.AboutAccountID, &entry.IMAPSourceID, &entry.SMTPSourceID, &entry.Messages, &entry.MessageID); err != nil {
			return nil, err
		}
		entry.At = time.UnixMilli(at).UTC()
		if entry.Messages > 1 {
			entry.MessageID = nil
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

// Messages returns the IDs of all messages that a record is about, in order.
func (l *Log) Messages(ctx context.Context, recordID int64) ([]int64, error) {
	var ids []int64
	rows, err := l.db.Reader.QueryContext(ctx,
		"SELECT message_id FROM access_record_message WHERE record_id = ? ORDER BY message_id", recordID)
	if err != nil {
		return nil, fmt.Errorf("read the messages of access record %d: %w", recordID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read the messages of access record %d: %w", recordID, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the messages of access record %d: %w", recordID, err)
	}
	return ids, nil
}
