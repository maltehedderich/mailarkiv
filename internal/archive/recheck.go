package archive

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// MIMERechecks lists candidates selected by the upgrade, newest first.
func (a *Archive) MIMERechecks(ctx context.Context, limit int, skip map[int64]bool) ([]int64, error) {
	return a.pendingIDs(ctx, "SELECT message_id FROM mime_recheck WHERE stage = 'parse' AND message_id NOT IN (SELECT message_id FROM problem_item WHERE stage <> 'done') ORDER BY message_id DESC LIMIT ?", limit, skip)
}

// RecordMIMERecheck preserves the processing sequence so index cursors stay valid.
func (a *Archive) RecordMIMERecheck(ctx context.Context, id int64, problems []Problem, summary Summary) error {
	state := Processed
	if len(problems) > 0 {
		state = ProcessedWithProblems
	}
	err := sqlitedb.InTx(ctx, a.db.Writer, func(tx *sql.Tx) error {
		removed, err := tx.ExecContext(ctx, "DELETE FROM mime_recheck WHERE message_id=? AND stage='parse'", id)
		if err != nil {
			return err
		}
		if n, err := removed.RowsAffected(); err != nil || n == 0 {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE message SET processing_state=? WHERE id=?", state.name, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM message_problem WHERE message_id=?", id); err != nil {
			return err
		}
		if err := insertProblems(ctx, tx, id, problems); err != nil {
			return err
		}
		var oldAttachments, fallbackSender bool
		err = tx.QueryRowContext(ctx, `
SELECT has_attachments, sender_name IS NOT NULL AND sender_address IS NULL
FROM message_summary WHERE message_id=?`, id).Scan(&oldAttachments, &fallbackSender)
		if err != nil {
			return err
		}
		recovered := fallbackSender && summary.SenderAddress != nil
		if oldAttachments == summary.HasAttachments && !recovered {
			return nil
		}
		if recovered {
			if _, err := tx.ExecContext(ctx, "UPDATE message_summary SET sender_name=?, sender_address=? WHERE message_id=?",
				summary.SenderName, summary.SenderAddress, id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE message_summary SET has_attachments=? WHERE message_id=?", summary.HasAttachments, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO mime_recheck (message_id,stage) VALUES (?, 'index')", id)
		return err
	})
	if err != nil {
		return fmt.Errorf("record MIME recheck for message %d: %w", id, err)
	}
	return nil
}

// MIMEIndexUpdates returns corrected messages and completed administrator retries.
func (a *Archive) MIMEIndexUpdates(ctx context.Context, limit int) ([]ProcessedMessage, error) {
	rows, err := a.db.Reader.QueryContext(ctx, `
SELECT m.id, m.processed_seq, m.processing_state, m.first_archived_at, m.list_date, `+summaryColumns+`
FROM mime_recheck r JOIN message m ON m.id=r.message_id
LEFT JOIN message_summary s ON s.message_id=m.id
WHERE r.stage='index' ORDER BY r.message_id LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("read MIME index updates: %w", err)
	}
	return scanProcessed(rows)
}

// FinishMIMEIndexUpdates acknowledges updates after all affected indexes committed.
func (a *Archive) FinishMIMEIndexUpdates(ctx context.Context, ids []int64) error {
	return sqlitedb.InTx(ctx, a.db.Writer, func(tx *sql.Tx) error {
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, "UPDATE problem_item SET stage='done' WHERE stage <> 'done' AND stage='refresh' AND message_id=?", id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM mime_recheck WHERE message_id=? AND stage='index'", id); err != nil {
				return fmt.Errorf("finish MIME index update for %d: %w", id, err)
			}
		}
		return nil
	})
}
