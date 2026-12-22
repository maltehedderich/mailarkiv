package archive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"syscall"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// checkPageSize is how many messages the check reads at a time. Each page is
// its own short read, so a check that takes hours never keeps SQLite from
// checkpointing its WAL.
const checkPageSize = 1000

// errCatalogDamaged marks what the check itself finds wrong with the catalog.
var errCatalogDamaged = errors.New("the catalog is damaged")

// StartIntegrityCheck starts a check of the catalog and every stored original,
// which RunIntegrityChecks carries out, and returns its state and true. While
// one runs, it returns that one's state and false.
func (a *Archive) StartIntegrityCheck(ctx context.Context) (opstatus.IntegrityCheck, bool) {
	var total int64
	if err := a.db.Reader.QueryRowContext(ctx, "SELECT COUNT(*) FROM message").Scan(&total); err != nil {
		// Only the progress needs the total. A catalog that can't be read is
		// for the check to report.
		a.logger.Error("count the originals to check", "error", err.Error())
	}
	check, started := a.status.StartIntegrityCheck(total)
	if started {
		// Never blocks: no other check starts until this one was received.
		a.checking <- total
	}
	return check, started
}

// RunIntegrityChecks carries out each started check until ctx ends. A check
// that this cuts short reports nothing.
func (a *Archive) RunIntegrityChecks(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case total := <-a.checking:
			a.checkIntegrity(ctx, total)
		}
	}
}

func (a *Archive) checkIntegrity(ctx context.Context, total int64) {
	catalogDamaged := false
	for _, step := range []func() error{
		func() error { return a.checkCatalog(ctx) },
		// Before the originals, so blobs/ that can't be read ends the check
		// at once, and not after hours of originals that seem to be missing.
		func() error { return a.checkUnreferenced(ctx) },
		func() error { return a.checkOriginals(ctx, total) },
	} {
		err := step()
		switch {
		case ctx.Err() != nil:
			return
		case err == nil:
		case errors.Is(err, errCatalogDamaged), sqlitedb.IsDamaged(err):
			// The operator's next step is to restore a backup, so a read that
			// failed for another reason mustn't count as damage.
			catalogDamaged = true
			a.logger.Error("check the catalog", "error", err.Error())
		default:
			a.logger.Error("read the catalog or the stored originals", "error", err.Error())
			a.status.StopIntegrityCheck(stopCause(err))
			return
		}
	}
	a.status.FinishIntegrityCheck(catalogDamaged)
}

func stopCause(err error) opstatus.IntegrityStopCause {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return opstatus.StopCausePermissionDenied
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return opstatus.StopCauseStorageUnreadable
	default:
		return opstatus.StopCauseStorageError
	}
}

// unreadPage matches what integrity_check says about a page that the disk
// didn't give it. It lists that as a finding instead of failing.
var unreadPage = regexp.MustCompile(`(unable to get the|failed to get) page`)

// checkCatalog has SQLite check the catalog's structure and references.
func (a *Archive) checkCatalog(ctx context.Context) error {
	// SQLite names a table, an index, or a page here, and never a value.
	var result string
	if err := a.db.Reader.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&result); err != nil {
		return fmt.Errorf("read the catalog: %w", err)
	}
	if unreadPage.MatchString(result) {
		return fmt.Errorf("read the catalog: %s", result)
	}
	if result != "ok" {
		return fmt.Errorf("%w: %s", errCatalogDamaged, result)
	}
	var broken bool
	if err := a.db.Reader.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pragma_foreign_key_check)").Scan(&broken); err != nil {
		return fmt.Errorf("read the catalog: %w", err)
	}
	if broken {
		return fmt.Errorf("%w: a row refers to one that doesn't exist", errCatalogDamaged)
	}
	return nil
}

// checkUnreferenced reports each stored original with no catalog entry.
func (a *Archive) checkUnreferenced(ctx context.Context) error {
	lookup, err := a.prepareReferenced(ctx)
	if err != nil {
		return err
	}
	// A prepared read holds nothing a failed close could lose.
	defer lookup.Close()
	return a.walkBlobs(func(path, contentHash string, _ fs.DirEntry) error {
		if known, err := referenced(ctx, lookup, contentHash); err != nil || known {
			return err
		}
		return a.confirmUnreferenced(ctx, lookup, path, contentHash)
	})
}

// confirmUnreferenced looks again while no capture is between placing its blob
// and committing, and no cleanup between removing one and recording that. The
// finding is reported before either can go on, so an import that claims the
// original next also resolves it.
func (a *Archive) confirmUnreferenced(ctx context.Context, lookup *sql.Stmt, path, contentHash string) error {
	lock, err := a.lockBlobs(syscall.LOCK_EX)
	if err != nil {
		return fmt.Errorf("lock the blob directory: %w", err)
	}
	defer lock.Close()
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read a stored original's size: %w", err)
	}
	if known, err := referenced(ctx, lookup, contentHash); err != nil || known {
		return err
	}
	a.status.AddIntegrityFinding(opstatus.IntegrityFinding{
		Category: opstatus.OriginalUnreferenced, Size: info.Size(), ContentHash: contentHash,
	})
	return nil
}

type checkedMessage struct {
	id            int64
	contentHash   string
	size          int64
	firstArchived int64
}

// checkOriginals reads the original of every message, including those captured
// meanwhile. If it ends early, the earlier findings about the messages it
// didn't get to stay.
func (a *Archive) checkOriginals(ctx context.Context, total int64) (err error) {
	blobs, err := os.Stat(a.blobsDir)
	if err != nil {
		return fmt.Errorf("read the blob directory: %w", err)
	}
	checked, last := int64(0), int64(0)
	defer func() {
		if err != nil {
			a.status.KeepFindingsAfter(last)
		}
	}()
	for {
		page, err := a.messagesAfter(ctx, last)
		if err != nil {
			return fmt.Errorf("read the catalog: %w", err)
		}
		if len(page) == 0 {
			return nil
		}
		for _, message := range page {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := a.checkOriginal(ctx, blobs, message); err != nil {
				return err
			}
			checked, last = checked+1, message.id
			a.status.IntegrityProgress(checked, total)
		}
	}
}

func (a *Archive) messagesAfter(ctx context.Context, id int64) ([]checkedMessage, error) {
	rows, err := a.db.Reader.QueryContext(ctx,
		"SELECT id, content_hash, size, first_archived_at FROM message WHERE id > ? ORDER BY id LIMIT ?", id, checkPageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var page []checkedMessage
	for rows.Next() {
		var message checkedMessage
		if err := rows.Scan(&message.id, &message.contentHash, &message.size, &message.firstArchived); err != nil {
			return nil, fmt.Errorf("%w: %w", errCatalogDamaged, err)
		}
		page = append(page, message)
	}
	return page, rows.Err()
}

// checkOriginal reports the message's original if it's missing or damaged.
// blobs is what blobs/ led to before the first original was read.
func (a *Archive) checkOriginal(ctx context.Context, blobs fs.FileInfo, message checkedMessage) error {
	if !blobName.MatchString(message.contentHash) {
		return fmt.Errorf("%w: message %d has no valid content hash", errCatalogDamaged, message.id)
	}
	var category opstatus.Category
	switch a.inspectBlob(a.blobPath(message.contentHash), message.contentHash) {
	case blobMatching:
		return nil
	case blobAbsent:
		category = opstatus.StoredOriginalMissing
	default:
		category = opstatus.StoredOriginalDamaged
	}
	if err := CheckBlobsUnchanged(a.blobsDir, blobs); err != nil {
		return err
	}
	// A deletion removes the row before the original, so a message that's
	// still there didn't lose its original that way.
	var exists bool
	if err := a.db.Reader.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM message WHERE id = ?)", message.id).Scan(&exists); err != nil {
		return fmt.Errorf("read the catalog: %w", err)
	}
	if !exists {
		return nil
	}
	capturedAt := time.UnixMilli(message.firstArchived).UTC()
	a.status.AddIntegrityFinding(opstatus.IntegrityFinding{
		Category: category, MessageID: &message.id, CapturedAt: &capturedAt, Size: message.size, ContentHash: message.contentHash,
	})
	return nil
}
