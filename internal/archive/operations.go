package archive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/fault"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

type Action string

const (
	Retry  Action = "retry"
	Delete Action = "delete"
)

var ErrBusy = errors.New("selection already in use")

// ErrRolledBack marks an error from inside an operation's transaction, which
// therefore wrote nothing. A failed commit stays unmarked: it may have written.
var ErrRolledBack = errors.New("operation rolled back")

type Operation struct {
	ID        string  `json:"id"`
	Action    Action  `json:"action"`
	Total     int     `json:"total"`
	Done      int     `json:"done"`
	Remaining int     `json:"remaining"`
	Original  int     `json:"original"`
	Worker    int     `json:"worker"`
	Removed   []int64 `json:"removed_ids"`
}

func (a *Archive) Operation(ctx context.Context, id string, account int64) (Operation, error) {
	op := Operation{ID: id, Removed: []int64{}}
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT action,message_id,stage,coalesce(outcome,'') FROM problem_operation o JOIN problem_item i ON i.operation_id=o.id WHERE o.id=? AND account_id=?`, id, account)
	if err != nil {
		return op, err
	}
	defer rows.Close()
	for rows.Next() {
		var message int64
		var stage, outcome string
		if err := rows.Scan(&op.Action, &message, &stage, &outcome); err != nil {
			return op, err
		}
		op.Total++
		if stage == "done" {
			op.Done++
		}
		if op.Action == Delete || outcome == "cleared" {
			op.Removed = append(op.Removed, message)
		}
		switch outcome {
		case "remaining":
			op.Remaining++
		case "worker":
			op.Worker++
		case "original":
			op.Original++
		}
	}
	if err := rows.Err(); err != nil {
		return op, err
	}
	if op.Total == 0 {
		return op, sql.ErrNoRows
	}
	return op, nil
}

// StartOperation starts an action on a Processing problems selection. It
// accepts the whole selection or none, and only while every message still has
// processing problems. A repeated request key can only replay the same
// account, action and set of messages.
func (a *Archive) StartOperation(ctx context.Context, id string, account int64, action Action, ids []int64) error {
	return a.start(ctx, id, account, action, ids, withProblems)
}

// DeleteMessage deletes one message in any processing state, with the same
// transaction, replay and cleanup as a deletion from Processing problems.
func (a *Archive) DeleteMessage(ctx context.Context, id string, account, message int64) error {
	return a.start(ctx, id, account, Delete, []int64{message}, "TRUE")
}

// start resolves a replay before eligibility, so a matching request can
// return its operation after the message is gone. eligible is an SQL
// condition on the selected message m.
func (a *Archive) start(ctx context.Context, id string, account int64, action Action, ids []int64, eligible string) error {
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	selection := string(raw)
	var inner error
	err = sqlitedb.InTx(ctx, a.db.Writer, func(tx *sql.Tx) error {
		inner = a.startIn(ctx, tx, id, account, action, selection, len(ids), eligible)
		return inner
	})
	if inner != nil {
		err = fmt.Errorf("%w: %w", ErrRolledBack, err)
	}
	if err == nil {
		if action == Delete {
			_ = fault.At("delete-after-commit")
			signal(a.deleting)
		} else {
			signal(a.captured)
		}
	}
	return err
}

func (a *Archive) startIn(ctx context.Context, tx *sql.Tx, id string, account int64, action Action, selection string, count int, eligible string) error {
	inserted, err := tx.ExecContext(ctx, "INSERT INTO problem_operation VALUES (?,?,?,?) ON CONFLICT(id) DO NOTHING", id, account, a.now().UnixMilli(), action)
	if err != nil {
		return err
	}
	n, err := inserted.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		var same bool
		err = tx.QueryRowContext(ctx, `SELECT count(*)=? AND count(*) FILTER (WHERE i.message_id IN (SELECT value FROM json_each(?)))=?
 FROM problem_operation o JOIN problem_item i ON i.operation_id=o.id
 WHERE o.id=? AND account_id=? AND action=?`, count, selection, count, id, account, action).Scan(&same)
		if err != nil {
			return err
		}
		if !same {
			return ErrBusy
		}
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT j.value FROM json_each(?) j LEFT JOIN message m ON m.id=j.value AND `+eligible+` WHERE m.id IS NULL`, selection)
	if err != nil {
		return err
	}
	var stale []int64
	for rows.Next() {
		var mid int64
		if err := rows.Scan(&mid); err != nil {
			rows.Close()
			return err
		}
		stale = append(stale, mid)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(stale) > 0 {
		return &UnknownMessagesError{IDs: stale}
	}
	var busy bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM problem_item WHERE stage <> 'done' AND message_id IN (SELECT value FROM json_each(?)))`, selection).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return ErrBusy
	}
	if action == Retry {
		_, err = tx.ExecContext(ctx, `INSERT INTO problem_item(operation_id,message_id,stage) SELECT ?,value,'parse' FROM json_each(?)`, id, selection)
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO problem_item(operation_id,message_id,stage,blob) SELECT ?,id,'remove',content_hash FROM message WHERE id IN (SELECT value FROM json_each(?))`, id, selection); err != nil {
		return err
	}
	const selected = " IN (SELECT value FROM json_each(?))"
	for _, query := range []string{
		"UPDATE message SET latest_observation_id=NULL WHERE id" + selected,
		"DELETE FROM mime_recheck WHERE message_id" + selected,
		"DELETE FROM message_problem WHERE message_id" + selected,
		"DELETE FROM message_summary WHERE message_id" + selected,
		`WITH removed AS (
 SELECT imap_source_id,COUNT(DISTINCT message_id) AS n FROM source_observation
 WHERE message_id IN (SELECT value FROM json_each(?)) AND imap_source_id IS NOT NULL GROUP BY imap_source_id)
 UPDATE collected_message_count AS c SET messages=messages-removed.n FROM removed WHERE c.imap_source_id=removed.imap_source_id`,
		"DELETE FROM source_observation WHERE message_id" + selected,
		"DELETE FROM message WHERE id" + selected,
	} {
		if _, err = tx.ExecContext(ctx, query, selection); err != nil {
			return err
		}
	}
	return fault.At("delete-before-commit")
}

func (a *Archive) DeleteSignal() <-chan struct{} { return a.deleting }
func (a *Archive) Removals(ctx context.Context, limit int) ([]int64, error) {
	return a.pendingIDs(ctx, "SELECT message_id FROM problem_item WHERE stage <> 'done' AND stage='remove' ORDER BY message_id LIMIT ?", limit, nil)
}
func (a *Archive) FinishRemovals(ctx context.Context, ids []int64) error {
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = a.db.Writer.ExecContext(ctx, "UPDATE problem_item SET stage='unlink' WHERE stage <> 'done' AND stage='remove' AND message_id IN (SELECT value FROM json_each(?))", string(raw))
	if err == nil {
		_ = fault.At("delete-after-index-ack")
		signal(a.captured)
	}
	return err
}

// Shared through capture's commit across processes, exclusive while cleanup
// checks for a new owner and unlinks the old original.
func (a *Archive) lockBlobs(mode int) (*os.File, error) {
	dir, err := os.Open(a.blobsDir)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(dir.Fd()), mode); err != nil {
		dir.Close()
		return nil, err
	}
	return dir, nil
}

func (a *Archive) Cleanup(ctx context.Context, limit int) (int, error) {
	// Defer failed files so they cannot block unrelated deletions.
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT message_id FROM problem_item
 WHERE stage <> 'done' AND stage='unlink' AND (retry_at IS NULL OR retry_at<=?)
 ORDER BY message_id LIMIT ?`, a.now().UnixMilli(), limit)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	cleaned := 0
	var failed error
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return cleaned, err
		}
		if err := a.unlink(ctx, id); err != nil {
			if ctx.Err() != nil {
				return cleaned, ctx.Err()
			}
			failed = err
			if _, err := a.db.Writer.ExecContext(ctx, `UPDATE problem_item SET retry_at=?
 WHERE stage <> 'done' AND stage='unlink' AND message_id=?`, a.now().Add(30*time.Second).UnixMilli(), id); err != nil {
				return cleaned, errors.Join(failed, err)
			}
			continue
		}
		cleaned++
	}
	return cleaned, errors.Join(failed, rows.Err())
}

func (a *Archive) unlink(ctx context.Context, id int64) error {
	lock, err := a.lockBlobs(syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer lock.Close()
	var hash string
	var owned bool
	err = a.db.Reader.QueryRowContext(ctx, `SELECT blob,EXISTS(SELECT 1 FROM message WHERE content_hash=blob) FROM problem_item WHERE stage <> 'done' AND stage='unlink' AND message_id=?`, id).Scan(&hash, &owned)
	if err != nil {
		return err
	}
	if !owned {
		if !blobName.MatchString(hash) {
			return errors.New("invalid deletion path")
		}
		path := a.blobPath(hash)
		if err := syscall.Unlink(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("remove deleted original")
		}
		if err := fault.At("delete-after-unlink"); err != nil {
			return err
		}
		if err := syncDir(filepath.Dir(path)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("sync deleted original directory")
		}
		if err := fault.At("delete-after-sync"); err != nil {
			return err
		}
	}
	_, err = a.db.Writer.ExecContext(ctx, "UPDATE problem_item SET stage='done',outcome='deleted',blob=NULL,retry_at=NULL WHERE stage <> 'done' AND stage='unlink' AND message_id=?", id)
	if err == nil {
		_ = fault.At("delete-after-done")
	}
	return err
}

func (a *Archive) Retries(ctx context.Context, limit int) ([]int64, error) {
	return a.pendingIDs(ctx, `SELECT message_id FROM problem_item WHERE stage <> 'done' AND stage='parse'
 AND message_id NOT IN (SELECT message_id FROM mime_recheck WHERE stage='index')
 ORDER BY message_id LIMIT ?`, limit, nil)
}

func (a *Archive) FailRetry(ctx context.Context, id int64, original bool) error {
	reason := "worker"
	if original {
		reason = "original"
	}
	_, err := a.db.Writer.ExecContext(ctx, "UPDATE problem_item SET stage='done',outcome=? WHERE stage <> 'done' AND stage='parse' AND message_id=?", reason, id)
	return err
}

func (a *Archive) RecordRetry(ctx context.Context, id int64, result ProcessingResult) error {
	return sqlitedb.InTx(ctx, a.db.Writer, func(tx *sql.Tx) error {
		outcome := "remaining"
		if result.State == Processed {
			outcome = "cleared"
		}
		updated, err := tx.ExecContext(ctx, "UPDATE problem_item SET stage='refresh',outcome=? WHERE stage <> 'done' AND stage='parse' AND message_id=?", outcome, id)
		if err != nil {
			return err
		}
		if n, err := updated.RowsAffected(); err != nil || n == 0 {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE message SET processing_state=?,list_date=? WHERE id=?", result.State.name, result.ListDate.UnixMilli(), id); err != nil {
			return err
		}
		for _, query := range []string{"DELETE FROM message_problem WHERE message_id=?", "DELETE FROM message_summary WHERE message_id=?", "INSERT OR REPLACE INTO mime_recheck VALUES (?,'index')"} {
			if _, err := tx.ExecContext(ctx, query, id); err != nil {
				return err
			}
		}
		return insertResult(ctx, tx, id, result)
	})
}

// SearchEpoch changes at catalog deletion, including when cleanup finishes
// while an earlier search still holds a reader on the old segments.
func (a *Archive) SearchEpoch(ctx context.Context) (int64, error) {
	var epoch int64
	err := a.db.Reader.QueryRowContext(ctx, `SELECT CASE WHEN EXISTS(
 SELECT 1 FROM problem_item WHERE stage <> 'done' AND stage='remove')
 THEN -1 ELSE COALESCE(MAX(rowid),0) END FROM problem_operation WHERE action='delete'`).Scan(&epoch)
	return epoch, err
}
