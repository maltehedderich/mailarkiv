package accesslog

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

const (
	// MinDays and MaxDays bound how long records can stay.
	MinDays = 1
	MaxDays = 3650

	day = 24 * time.Hour

	// Each batch is one transaction, and mail that arrives waits for it.
	removeRecords  = 100
	removeMessages = 1000
)

// RemoveDaily removes records older than days, now and then once a day, until
// ctx ends. After a failure it tries again in an hour.
func (l *Log) RemoveDaily(ctx context.Context, days int, logger *slog.Logger) {
	for {
		wait := day
		if err := l.RemoveOld(ctx, days); err != nil && ctx.Err() == nil {
			logger.LogAttrs(ctx, slog.LevelError, "old access records not removed", slog.String("error", err.Error()))
			wait = time.Hour
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// RemoveOld removes the records older than days, oldest first.
func (l *Log) RemoveOld(ctx context.Context, days int) error {
	if days < MinDays || days > MaxDays {
		return fmt.Errorf("remove old access records: %d days isn't between %d and %d", days, MinDays, MaxDays)
	}
	before := l.now().Add(-time.Duration(days) * day)
	for {
		more, err := l.removeBatch(ctx, before)
		if err != nil {
			return fmt.Errorf("remove old access records: %w", err)
		}
		if !more {
			return nil
		}
	}
}

// removeBatch reports whether there may be more to remove. One export's record
// can name 10,000 messages, so those rows have a limit of their own, and a
// record goes once it names none.
func (l *Log) removeBatch(ctx context.Context, before time.Time) (more bool, err error) {
	const oldest = "SELECT id FROM access_record WHERE recorded_at < ? ORDER BY recorded_at, id LIMIT ?"
	err = sqlitedb.InTx(ctx, l.db.Writer, func(tx *sql.Tx) error {
		removed, err := affected(tx.ExecContext(ctx,
			`DELETE FROM access_record_message WHERE (message_id, record_id) IN (
			     SELECT message_id, record_id FROM access_record_message WHERE record_id IN (`+oldest+`) LIMIT ?)`,
			before.UnixMilli(), removeRecords, removeMessages))
		if err != nil {
			return err
		}
		if removed == removeMessages {
			more = true
			return nil
		}
		removed, err = affected(tx.ExecContext(ctx,
			"DELETE FROM access_record WHERE id IN ("+oldest+")", before.UnixMilli(), removeRecords))
		more = removed == removeRecords
		return err
	})
	return more, err
}

func affected(result sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
