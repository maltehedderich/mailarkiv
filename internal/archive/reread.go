package archive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// IndexUpdate asks for one message's search document to be written again.
type IndexUpdate struct {
	// ID names this request. A newer request for the message has another.
	ID      int64
	Message ProcessedMessage
}

// Rereads returns up to limit IDs of messages waiting to be read again,
// newest first, leaving out the IDs in skip. A message with a waiting retry
// is left to the retry, which reads it too.
func (a *Archive) Rereads(ctx context.Context, limit int, skip map[int64]bool) ([]int64, error) {
	return a.pendingIDs(ctx, `SELECT message_id FROM reread
 WHERE message_id NOT IN (SELECT message_id FROM problem_item WHERE stage <> 'done' AND stage='parse')
 ORDER BY message_id DESC LIMIT ?`, limit, skip)
}

// RecordReread replaces a queued message's result and takes it off the
// queue. It changes nothing when the message no longer waits, for example
// because it was deleted or a retry read it first. It also changes nothing
// when the message's trust changed since it was read, and the message keeps
// waiting.
func (a *Archive) RecordReread(ctx context.Context, id int64, result ProcessingResult) error {
	err := sqlitedb.InTx(ctx, a.db.Writer, func(tx *sql.Tx) error {
		var waiting bool
		err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM reread WHERE message_id=?)", id).Scan(&waiting)
		if err != nil || !waiting {
			return err
		}
		trusted, err := isTrusted(ctx, tx, id)
		if err != nil || trusted != result.Trusted {
			return err
		}
		changed, err := replaceResult(ctx, tx, id, result)
		if err != nil || !changed {
			return err
		}
		return queueIndexUpdate(ctx, tx, id)
	})
	if err != nil {
		return fmt.Errorf("record message %d read again: %w", id, err)
	}
	return nil
}

// replaceResult replaces everything processing stored for a message that
// already has a result, and takes the message off the reread queue. It keeps
// processed_seq, so index cursors stay valid. It reports whether the state,
// list date, or summary changed. The search document depends on no other part
// of the result.
func replaceResult(ctx context.Context, tx *sql.Tx, id int64, result ProcessingResult) (bool, error) {
	var state string
	var listDate int64
	var summary summaryRow
	err := tx.QueryRowContext(ctx, `
SELECT m.processing_state, m.list_date, `+summaryColumns+`
FROM message m LEFT JOIN message_summary s ON s.message_id=m.id
WHERE m.id=?`, id).Scan(append([]any{&state, &listDate}, summary.targets()...)...)
	if err != nil {
		return false, err
	}
	changed := state != result.State.name || listDate != result.ListDate.UnixMilli() ||
		!reflect.DeepEqual(summary.summary(), result.Summary)

	if _, err := tx.ExecContext(ctx, "UPDATE message SET processing_state=?, list_date=? WHERE id=?",
		result.State.name, result.ListDate.UnixMilli(), id); err != nil {
		return false, err
	}
	for _, query := range []string{
		"DELETE FROM message_problem WHERE message_id=?",
		"DELETE FROM message_summary WHERE message_id=?",
		"DELETE FROM reread WHERE message_id=?",
	} {
		if _, err := tx.ExecContext(ctx, query, id); err != nil {
			return false, err
		}
	}
	return changed, insertResult(ctx, tx, id, result)
}

// queueIndexUpdate asks for the message's search document to be written
// again. It replaces a request that still waits, under a new ID.
func queueIndexUpdate(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO index_update (message_id) VALUES (?)", id)
	return err
}

// IndexUpdates returns up to limit waiting search updates with their
// messages' current results, in message ID order.
func (a *Archive) IndexUpdates(ctx context.Context, limit int) ([]IndexUpdate, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `
SELECT u.id, `+processedColumns+`
FROM index_update u JOIN message m ON m.id=u.message_id
LEFT JOIN message_summary s ON s.message_id=m.id
ORDER BY u.message_id LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("read index updates: %w", err)
	}
	defer rows.Close()
	var updates []IndexUpdate
	for rows.Next() {
		var update IndexUpdate
		if update.Message, err = scanProcessed(rows, &update.ID); err != nil {
			return nil, fmt.Errorf("read index updates: %w", err)
		}
		updates = append(updates, update)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read index updates: %w", err)
	}
	return updates, nil
}

// FinishIndexUpdates removes requests by their IDs after every affected index
// committed them, and completes the retries that waited for them. A request
// that a newer one replaced is already gone, so its message keeps waiting.
func (a *Archive) FinishIndexUpdates(ctx context.Context, updateIDs []int64) error {
	return sqlitedb.InTx(ctx, a.db.Writer, func(tx *sql.Tx) error {
		for _, id := range updateIDs {
			var messageID int64
			err := tx.QueryRowContext(ctx, "DELETE FROM index_update WHERE id=? RETURNING message_id", id).Scan(&messageID)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return fmt.Errorf("finish index update %d: %w", id, err)
			}
			if _, err := tx.ExecContext(ctx, "UPDATE problem_item SET stage='done' WHERE stage <> 'done' AND stage='refresh' AND message_id=?", messageID); err != nil {
				return fmt.Errorf("finish the retry of message %d: %w", messageID, err)
			}
		}
		return nil
	})
}
