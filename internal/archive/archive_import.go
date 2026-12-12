package archive

import (
	"context"
	"database/sql"
	"io"
)

// StoreArchiveEntry stores one entry of an archive file in the same capture
// order as Import, with the same file check and size limit. A label gets at
// most one entry per message, so storing the same bytes again under the same
// label adds nothing.
//
// The caller limits body to MaxSize+1 bytes. A read error gives Dropped, and
// the caller, which owns the reader, decides what it means.
func (a *Archive) StoreArchiveEntry(ctx context.Context, body io.Reader, meta ArchiveImportMeta) (Result, error) {
	head, err := io.ReadAll(io.LimitReader(body, headSize))
	if err != nil {
		return Dropped{}, nil
	}
	// Unlike Import, a refusal leaves the rest unread: no client waits for the
	// answer, and the caller skips to the next entry.
	if reason, refused := checkHead(head); refused {
		return Refused{Reason: reason}, nil
	}
	return a.capture(context.WithoutCancel(ctx), head, body, a.archiveImporting(meta))
}

func (a *Archive) archiveImporting(meta ArchiveImportMeta) captureKind {
	return captureKind{
		record: func(ctx context.Context, tx *sql.Tx, messageID, observedAt int64) error {
			inserted, err := tx.ExecContext(ctx,
				`INSERT INTO source_observation (message_id, source_type, observed_at, source_label, archive_name, entry_path)
				 VALUES (?, 'archive_import', ?, ?, ?, ?)
				 ON CONFLICT (source_label, message_id) WHERE source_label IS NOT NULL DO NOTHING`,
				messageID, observedAt, meta.SourceLabel, meta.ArchiveName, meta.EntryPath)
			if err != nil {
				return err
			}
			added, err := inserted.RowsAffected()
			if err != nil || added == 0 {
				return err
			}
			// LastInsertId is only this row's when the insert added it.
			observationID, err := inserted.LastInsertId()
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx,
				"UPDATE message SET latest_observation_id = ? WHERE id = ?", observationID, messageID)
			return err
		},
		fail: a.fail,
	}
}
