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

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// Item is one selected message as an export reads it.
type Item struct {
	MessageID       int64
	ContentHash     string
	Size            int64
	FirstArchivedAt time.Time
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

// Snapshot reads the selected messages in one read transaction and returns
// them in list order. ids must not repeat. If any ID names no message, it
// returns *UnknownMessagesError and no items. The IDs reach SQLite as one
// JSON array, so a selection of any size is one statement.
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
			item.FirstArchivedAt = time.UnixMilli(firstArchived).UTC()
			items = append(items, item)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("read the selected messages: %w", err)
	}
	if len(unknown) > 0 {
		return nil, &UnknownMessagesError{IDs: unknown}
	}
	return items, nil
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
// size, in the items' order. It only looks at each file's size, so it is
// quick for any selection, and a file that kept its size but changed is found
// later, when the export hashes it.
func (a *Archive) CheckStored(ctx context.Context, items []Item) ([]Unavailable, error) {
	var unavailable []Unavailable
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := os.Stat(a.blobPath(item.ContentHash))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			unavailable = append(unavailable, Unavailable{MessageID: item.MessageID, Category: opstatus.StoredOriginalMissing})
		case err != nil || !info.Mode().IsRegular() || info.Size() != item.Size:
			unavailable = append(unavailable, Unavailable{MessageID: item.MessageID, Category: opstatus.StoredOriginalDamaged})
		}
	}
	return unavailable, nil
}
