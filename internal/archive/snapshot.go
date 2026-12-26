package archive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
	"unicode/utf8"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// Item is one selected message as an export reads it.
type Item struct {
	MessageID       int64
	ContentHash     string
	Size            int64
	FirstArchivedAt time.Time
	// History is every entry for the message's bytes, oldest first. A
	// collection entry names its folder by ID, and a delivery its source.
	// collect and intake hold the labels.
	History []Entry
}

// UnknownMessagesError lists the selected IDs that name no message, in the
// order given.
type UnknownMessagesError struct {
	IDs []int64
}

func (e *UnknownMessagesError) Error() string {
	return fmt.Sprintf("%d selected IDs name no message", len(e.IDs))
}

// Unavailable is a selected message whose stored original can't be sent.
// Category is StoredOriginalMissing or StoredOriginalDamaged.
type Unavailable struct {
	MessageID int64
	Category  opstatus.Category
}

// Snapshot reads the selected messages and their history in one read
// transaction and returns them in list order. ids must not repeat. If any ID
// names no message, it returns *UnknownMessagesError and no items. The IDs
// reach SQLite as one JSON array, so a selection of any size is one
// statement.
//
// An export writes every string exactly, and JSON would replace bytes that
// aren't UTF-8. So a string that isn't valid UTF-8 is an error that names the
// message and the field, and never its value.
func (a *Archive) Snapshot(ctx context.Context, ids []int64) ([]Item, error) {
	selected, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("encode the selected IDs: %w", err)
	}

	var items []Item
	var unknown []int64
	err = sqlitedb.InTx(ctx, a.db.Reader, func(tx *sql.Tx) error {
		unknown, err = scanIDs(tx.QueryContext(ctx, `
			SELECT j.value FROM json_each(?) j
			LEFT JOIN message m ON m.id = j.value
			WHERE m.id IS NULL
			ORDER BY j.key`, string(selected)))
		if err != nil || len(unknown) > 0 {
			return err
		}

		rows, err := tx.QueryContext(ctx, `
			SELECT m.id, m.content_hash, m.size, m.first_archived_at
			FROM json_each(?) j
			JOIN message m ON m.id = j.value
			`+listOrder, string(selected))
		if err != nil {
			return err
		}
		defer rows.Close()
		items = make([]Item, 0, len(ids))
		for rows.Next() {
			var item Item
			var firstArchived int64
			if err := rows.Scan(&item.MessageID, &item.ContentHash, &item.Size, &firstArchived); err != nil {
				return err
			}
			if !utf8.ValidString(item.ContentHash) {
				return invalidText(item.MessageID, "content_hash")
			}
			item.FirstArchivedAt = time.UnixMilli(firstArchived).UTC()
			item.History = []Entry{}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return readHistories(ctx, tx, string(selected), items)
	})
	if err != nil {
		return nil, fmt.Errorf("read the selected messages: %w", err)
	}
	if len(unknown) > 0 {
		return nil, &UnknownMessagesError{IDs: unknown}
	}
	return items, nil
}

// readHistories adds each item's entries, oldest first. Entry IDs grow with
// each entry recorded, so they give the order even when the clock went back.
func readHistories(ctx context.Context, tx *sql.Tx, selected string, items []Item) error {
	byID := make(map[int64]*Item, len(items))
	for i := range items {
		byID[items[i].MessageID] = &items[i]
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT o.message_id, `+entryColumns+`
		FROM json_each(?) j
		JOIN source_observation o ON o.message_id = j.value
		ORDER BY o.id`, selected)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var messageID int64
		var row entryRow
		if err := rows.Scan(append([]any{&messageID}, row.targets()...)...); err != nil {
			return err
		}
		switch {
		case row.accountEmail.Valid && !utf8.ValidString(row.accountEmail.String):
			return invalidText(messageID, "account_email")
		case row.fileName.Valid && !utf8.ValidString(row.fileName.String):
			return invalidText(messageID, "file_name")
		case row.sourceLabel.Valid && !utf8.ValidString(row.sourceLabel.String):
			return invalidText(messageID, "source_label")
		case row.archiveName.Valid && !utf8.ValidString(row.archiveName.String):
			return invalidText(messageID, "archive_name")
		case row.entryPath.Valid && !utf8.ValidString(row.entryPath.String):
			return invalidText(messageID, "entry_path")
		case row.envelopeSender.Valid && !utf8.ValidString(row.envelopeSender.String):
			return invalidText(messageID, "envelope_sender")
		}
		entry, err := row.entry()
		if err != nil {
			return err
		}
		item := byID[messageID]
		item.History = append(item.History, entry)
	}
	return rows.Err()
}

func invalidText(messageID int64, field string) error {
	return fmt.Errorf("message %d has a %s that isn't valid UTF-8", messageID, field)
}

func scanIDs(rows *sql.Rows, err error) ([]int64, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// CheckStored finds the items whose stored original is gone or has the wrong
// size, in the items' order, and records a failure event for each, as
// OpenVerified does. It only looks at each file's size, so it is quick for
// any selection, and a file that kept its size but changed is found later,
// when the export hashes it.
func (a *Archive) CheckStored(ctx context.Context, items []Item) ([]Unavailable, error) {
	var unavailable []Unavailable
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := os.Stat(a.blobPath(item.ContentHash))
		var category opstatus.Category
		switch {
		case errors.Is(err, fs.ErrNotExist):
			category = opstatus.StoredOriginalMissing
		case err != nil || !info.Mode().IsRegular() || info.Size() != item.Size:
			category = opstatus.StoredOriginalDamaged
		default:
			continue
		}
		a.recordFailedRead(category, item.MessageID, item.ContentHash, item.Size, item.FirstArchivedAt)
		unavailable = append(unavailable, Unavailable{MessageID: item.MessageID, Category: category})
	}
	return unavailable, nil
}
