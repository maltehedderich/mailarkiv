package archive

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// MessageSize is a message's ID and size, which is what a selection keeps.
type MessageSize struct {
	ID   int64
	Size int64
}

// ListSizes returns every message's ID and size in list order, and the
// total. When the total is larger than limit, it returns only the total.
func (a *Archive) ListSizes(ctx context.Context, limit int) ([]MessageSize, int, error) {
	messages, total, err := a.listSizes(ctx, limit, "1")
	if err != nil {
		return nil, 0, fmt.Errorf("list message sizes: %w", err)
	}
	return messages, total, nil
}

// ProblemSizes is ListSizes with only the messages processed with problems or
// that couldn't be read.
func (a *Archive) ProblemSizes(ctx context.Context, limit int) ([]MessageSize, int, error) {
	messages, total, err := a.listSizes(ctx, limit, withProblems)
	if err != nil {
		return nil, 0, fmt.Errorf("list processing problem sizes: %w", err)
	}
	return messages, total, nil
}

// listSizes reads the ID and size of every message that matches where, a
// constant condition on message m, in list order. When the total is larger
// than limit, it returns only the total.
func (a *Archive) listSizes(ctx context.Context, limit int, where string) ([]MessageSize, int, error) {
	var messages []MessageSize
	var total int
	// One read transaction, so the total and the list agree.
	err := sqlitedb.InTx(ctx, a.db.Reader, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM message m WHERE "+where).Scan(&total); err != nil {
			return err
		}
		if total > limit {
			return nil
		}
		var err error
		messages, err = scanSizes(tx.QueryContext(ctx, "SELECT m.id, m.size FROM message m WHERE "+where+" "+listOrder))
		return err
	})
	return messages, total, err
}

// Sizes returns the ID and size of each of ids that names a message, in the
// order given. The IDs reach SQLite as one JSON array.
func (a *Archive) Sizes(ctx context.Context, ids []int64) ([]MessageSize, error) {
	encoded, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("encode the IDs: %w", err)
	}
	messages, err := scanSizes(a.db.Reader.QueryContext(ctx, `
		SELECT m.id, m.size FROM json_each(?) j
		JOIN message m ON m.id = j.value
		ORDER BY j.key`, string(encoded)))
	if err != nil {
		return nil, fmt.Errorf("read message sizes: %w", err)
	}
	return messages, nil
}

func scanSizes(rows *sql.Rows, err error) ([]MessageSize, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := []MessageSize{}
	for rows.Next() {
		var message MessageSize
		if err := rows.Scan(&message.ID, &message.Size); err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}
	return messages, rows.Err()
}
