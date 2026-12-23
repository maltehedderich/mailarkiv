package archive

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

var (
	// ErrNotFound means no message or operation has the requested ID.
	ErrNotFound = errors.New("no message has that ID")
	// ErrOriginalMissing means the message exists and its stored file doesn't.
	ErrOriginalMissing = errors.New("the stored original is missing")
	// ErrOriginalDamaged means the stored file can't be read or doesn't match
	// its content hash.
	ErrOriginalDamaged = errors.New("the stored original is damaged")
)

var errHashMismatch = errors.New("the file doesn't match its content hash")

// Original is an open stored original whose bytes matched its hash when they
// were read. The caller closes File.
type Original struct {
	File        *os.File
	MessageID   int64
	ContentHash string
	Size        int64
	// CRC32 is the IEEE CRC-32 of the bytes, which a ZIP header needs before
	// the bytes are written.
	CRC32 uint32
	// FirstArchivedAt is the time of the message's first entry, which
	// processing's list date rule needs.
	FirstArchivedAt time.Time
	// Unwrapped is the recorded result's Summary.Unwrapped, and false for a
	// message without a summary. The bytes are the report either way.
	Unwrapped bool
}

// OpenVerified opens a message's stored original, hashes all of it, and
// returns the same open file at its start, so the bytes sent are the bytes
// checked. The path comes from the content hash alone, never from a supplied
// name. ErrOriginalMissing and ErrOriginalDamaged each record a failure
// event, and ErrNotFound doesn't, because nothing is wrong with the archive.
func (a *Archive) OpenVerified(ctx context.Context, id int64) (Original, error) {
	var contentHash string
	var size, firstArchived int64
	var unwrapped bool
	err := a.db.Reader.QueryRowContext(ctx, `
SELECT m.content_hash, m.size, m.first_archived_at, COALESCE(s.unwrapped, 0)
FROM message m LEFT JOIN message_summary s ON s.message_id = m.id
WHERE m.id = ?`, id).Scan(&contentHash, &size, &firstArchived, &unwrapped)
	if errors.Is(err, sql.ErrNoRows) {
		return Original{}, ErrNotFound
	}
	if err != nil {
		return Original{}, fmt.Errorf("read the message: %w", err)
	}

	capturedAt := time.UnixMilli(firstArchived).UTC()
	file, checked, err := openMatching(a.blobPath(contentHash), contentHash)
	switch {
	case err == nil:
		return Original{
			File: file, MessageID: id, ContentHash: contentHash, Size: checked.size, CRC32: checked.crc32,
			FirstArchivedAt: capturedAt, Unwrapped: unwrapped,
		}, nil
	case errors.Is(err, fs.ErrNotExist):
		a.recordFailedRead(opstatus.StoredOriginalMissing, id, contentHash, size, capturedAt)
		return Original{}, ErrOriginalMissing
	default:
		a.logger.Error("check a stored original", "message_id", id, "error", err.Error())
		a.recordFailedRead(opstatus.StoredOriginalDamaged, id, contentHash, size, capturedAt)
		return Original{}, ErrOriginalDamaged
	}
}

// RecordDamaged records that a checked original failed while it was being sent.
func (a *Archive) RecordDamaged(original Original) {
	a.recordFailedRead(opstatus.StoredOriginalDamaged, original.MessageID, original.ContentHash, original.Size, original.FirstArchivedAt)
}

func (a *Archive) recordFailedRead(category opstatus.Category, id int64, contentHash string, size int64, capturedAt time.Time) {
	a.status.RecordFailure(opstatus.FailureEvent{
		Category:    category,
		MessageID:   &id,
		ContentHash: &contentHash,
		CapturedAt:  &capturedAt,
		Size:        &size,
	})
}

// checked is what one read of a stored original found.
type checked struct {
	size  int64
	crc32 uint32
}

// openMatching opens the file at path and reads all of it once, through the
// SHA-256 and the CRC-32. It returns the file at its start only if the hash
// matches. An error for a missing file wraps fs.ErrNotExist, and any other
// means the file can't be read or doesn't match, which counts as Stored
// original damaged.
func openMatching(path, contentHash string) (*os.File, checked, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, checked{}, err
	}

	hash := sha256.New()
	crc := crc32.NewIEEE()
	size, err := io.Copy(io.MultiWriter(hash, crc), file)
	if err == nil && hex.EncodeToString(hash.Sum(nil)) != contentHash {
		err = errHashMismatch
	}
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		// Opened for reading only, so closing it can't lose anything.
		file.Close()
		return nil, checked{}, err
	}
	return file, checked{size: size, crc32: crc.Sum32()}, nil
}

// History is a message with every entry for its bytes, newest first.
type History struct {
	ID          int64
	ContentHash string
	Size        int64
	Entries     []Entry
}

// History returns a message's history with no cap, or ErrNotFound.
func (a *Archive) History(ctx context.Context, id int64) (History, error) {
	history := History{ID: id, Entries: []Entry{}}

	// One read transaction, so the message and its entries agree.
	err := sqlitedb.InTx(ctx, a.db.Reader, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT content_hash, size FROM message WHERE id = ?", id).
			Scan(&history.ContentHash, &history.Size)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}

		rows, err := tx.QueryContext(ctx, `
SELECT `+entryColumns+`
FROM source_observation o
WHERE o.message_id = ?
ORDER BY o.id DESC`, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var row entryRow
			if err := rows.Scan(row.targets()...); err != nil {
				return err
			}
			entry, err := row.entry()
			if err != nil {
				return err
			}
			history.Entries = append(history.Entries, entry)
		}
		return rows.Err()
	})
	if errors.Is(err, ErrNotFound) {
		return History{}, ErrNotFound
	}
	if err != nil {
		return History{}, fmt.Errorf("read a message's history: %w", err)
	}
	return history, nil
}
