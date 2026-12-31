package testutil

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// SeedMessages stores bodies as imports by admin@example.test at the given
// time leave them: each original in blobs/, a message row, and its history
// entry. It returns the message IDs in the order of bodies. All rows share one
// transaction, because real imports sync every file and row to disk, which
// takes most of a minute for 1,000. It wakes no processing.
func SeedMessages(t testing.TB, db *sqlitedb.DB, dataDir string, at time.Time, bodies [][]byte) []int64 {
	t.Helper()
	ids := make([]int64, len(bodies))
	err := sqlitedb.InTx(context.Background(), db.Writer, func(tx *sql.Tx) error {
		for i, body := range bodies {
			hash := SHA256Hex(body)
			path := filepath.Join(dataDir, "blobs", hash[0:2], hash[2:4], hash)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(path, body, 0o600); err != nil {
				return err
			}
			message, err := tx.Exec(`INSERT INTO message (content_hash, size, first_archived_at, list_date, processing_state)
				VALUES (?, ?, ?, ?, 'not_processed')`, hash, len(body), at.UnixMilli(), at.UnixMilli())
			if err != nil {
				return err
			}
			if ids[i], err = message.LastInsertId(); err != nil {
				return err
			}
			entry, err := tx.Exec(`INSERT INTO source_observation (message_id, source_type, observed_at, account_email)
				VALUES (?, 'manual_import', ?, 'admin@example.test')`, ids[i], at.UnixMilli())
			if err != nil {
				return err
			}
			entryID, err := entry.LastInsertId()
			if err != nil {
				return err
			}
			if _, err := tx.Exec("UPDATE message SET latest_observation_id = ? WHERE id = ?", entryID, ids[i]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return ids
}
