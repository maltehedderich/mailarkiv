package archive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/maltehedderich/mailarkiv/internal/fault"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
)

// ErrCatalogUnusable marks a recovery error caused by the catalog, so startup
// can name it as the cause. Any other recovery error is storage. It covers
// every failed read, whether or not the catalog is damaged.
var ErrCatalogUnusable = errors.New("the catalog can't be read")

// probeName is the fixed name of the startup probe. The lock is held while it
// exists, and a fixed name means a crash can leave at most one per directory.
const probeName = ".probe"

// CheckStorage refuses an unfinished restore, creates tmp/ and blobs/ if
// they're missing, and writes and removes a probe file in each, so unusable
// storage stops the start instead of the first import. The caller holds the
// data directory's lock.
func CheckStorage(dataDir string) error {
	if err := CheckNotRestoring(dataDir); err != nil {
		return err
	}
	for _, name := range []string{"tmp", "blobs"} {
		dir := filepath.Join(dataDir, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
		probe := filepath.Join(dir, probeName)
		if err := os.WriteFile(probe, []byte("probe"), 0o600); err != nil {
			return fmt.Errorf("write a probe file: %w", err)
		}
		if err := os.Remove(probe); err != nil {
			return fmt.Errorf("remove a probe file: %w", err)
		}
	}
	return nil
}

// CheckBlobsUnchanged returns an error unless blobsDir still leads to the
// directory that before describes. When the disk behind blobs/ goes away, every
// original looks missing, so whoever finds one missing asks here before
// reporting it.
func CheckBlobsUnchanged(blobsDir string, before fs.FileInfo) error {
	now, err := os.Stat(blobsDir)
	if err != nil {
		return fmt.Errorf("read the blob directory: %w", err)
	}
	// An unmounted disk leaves its empty mount point behind.
	if !os.SameFile(before, now) {
		return fmt.Errorf("read the blob directory: %w: another directory is in its place", fs.ErrNotExist)
	}
	return nil
}

// Recover runs once at startup, before the server accepts imports. It removes
// leftover temp files and lists stored originals with no catalog entry. It
// never hashes or deletes a stored original, and running it again after an
// interruption gives the same result.
//
// An error means the catalog or the storage can't be used, and the server must
// not start. A temp file that can't be removed isn't an error: it's a failure
// event, and startup continues.
func (a *Archive) Recover(ctx context.Context) error {
	started := a.now()

	removed, notRemoved, err := a.removeTempFiles()
	if err != nil {
		return err
	}
	// Only a kill means anything here. No step is in progress to fail.
	_ = fault.At("recovery-after-temp-removal")

	unreferenced, err := a.findUnreferenced(ctx)
	if err != nil {
		return err
	}

	finished := a.now()
	a.status.RecordRecovery(opstatus.RecoveryResult{
		FinishedAt:          finished,
		TempFilesRemoved:    removed,
		TempFilesNotRemoved: notRemoved,
		UnreferencedFound:   unreferenced,
		Duration:            finished.Sub(started),
	})
	return nil
}

func (a *Archive) removeTempFiles() (removed, notRemoved int, err error) {
	entries, err := os.ReadDir(a.tmpDir)
	if err != nil {
		return 0, 0, fmt.Errorf("read the temp directory: %w", err)
	}
	for _, entry := range entries {
		lock, running := a.lockBackup(entry.Name())
		if running {
			continue
		}
		if err := a.removeTempFile(filepath.Join(a.tmpDir, entry.Name())); err != nil {
			notRemoved++
			a.logger.Error("remove a leftover temp file", "error", err.Error())
			a.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.TempFileNotRemoved})
		} else {
			removed++
		}
		if lock != nil {
			lock.Close()
		}
	}
	return removed, notRemoved, nil
}

// backupTemp matches the files a backup keeps in tmp/ while it runs: its
// catalog snapshot, the snapshot's journal, and the lock beside them, all named
// backup-<hex>.<suffix>.
var backupTemp = regexp.MustCompile(`^backup-([0-9a-f]+)\.`)

// lockBackup takes the lock of the backup that name belongs to,
// backup-<hex>.lock, or reports that the backup still runs and holds it. A
// backup can run beside a starting server, and the kernel releases a killed
// backup's lock, so its files are removed like any other leftover. When the
// lock can't be checked, the files stay: a temp file left over costs less than
// a backup cut short.
//
// The caller closes the lock once the file is gone. A backup that created its
// lock file but hasn't locked it yet waits until then, and starts only if the
// file is still there. The lock is nil when there is none to take.
func (a *Archive) lockBackup(name string) (lock *os.File, running bool) {
	match := backupTemp.FindStringSubmatch(name)
	if match == nil {
		return nil, false
	}
	lock, err := os.Open(filepath.Join(a.tmpDir, "backup-"+match[1]+".lock"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}
	if err != nil {
		return nil, true
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, true
	}
	return lock, false
}

func (a *Archive) removeTempFile(path string) error {
	if err := fault.At("temp-remove"); err != nil {
		return err
	}
	return os.Remove(path)
}

// blobName is a stored original's name: lowercase hex SHA-256.
var blobName = regexp.MustCompile(`^[0-9a-f]{64}$`)

// validBlobPath reports whether a path relative to blobs/ is ab/cd/<hash>, with
// directories that match the hash.
func validBlobPath(relative string) bool {
	parts := strings.Split(filepath.ToSlash(relative), "/")
	if len(parts) != 3 || !blobName.MatchString(parts[2]) {
		return false
	}
	return parts[0] == parts[2][0:2] && parts[1] == parts[2][2:4]
}

// prepareReferenced prepares the read that referenced runs for each blob. A
// pending deletion's blob counts as referenced until cleanup removes it.
func (a *Archive) prepareReferenced(ctx context.Context) (*sql.Stmt, error) {
	lookup, err := a.db.Reader.PrepareContext(ctx, "SELECT 1 FROM message WHERE content_hash = ?1 UNION ALL SELECT 1 FROM problem_item WHERE blob=?1")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCatalogUnusable, err)
	}
	return lookup, nil
}

func referenced(ctx context.Context, lookup *sql.Stmt, contentHash string) (bool, error) {
	var present int
	err := lookup.QueryRowContext(ctx, contentHash).Scan(&present)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrCatalogUnusable, err)
	}
	return true, nil
}

// walkBlobs calls visit with each valid blob, in the order of their hashes. It
// logs only the count of invalid names, because they aren't ours and could
// hold anything.
func (a *Archive) walkBlobs(visit func(path, contentHash string, entry fs.DirEntry) error) error {
	// WalkDir doesn't follow a symbolic link, and blobs/ may be one.
	root, err := filepath.EvalSymlinks(a.blobsDir)
	if err != nil {
		return fmt.Errorf("walk the blob directory: %w", err)
	}
	invalid := 0
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("walk the blob directory: %w", err)
		}
		if entry.IsDir() {
			return nil
		}
		if path == root {
			return fmt.Errorf("walk the blob directory: %w", syscall.ENOTDIR)
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return fmt.Errorf("walk the blob directory: %w", err)
		}
		if !entry.Type().IsRegular() || !validBlobPath(relative) {
			invalid++
			return nil
		}
		return visit(path, entry.Name(), entry)
	})
	if err != nil {
		return err
	}
	if invalid > 0 {
		a.logger.Warn("invalid names in blobs", "count", invalid)
	}
	return nil
}

// findUnreferenced adds each valid blob with no message row to the
// unreferenced list and returns how many there are.
func (a *Archive) findUnreferenced(ctx context.Context) (int, error) {
	lookup, err := a.prepareReferenced(ctx)
	if err != nil {
		return 0, err
	}
	// A prepared read holds nothing a failed close could lose.
	defer lookup.Close()

	unreferenced := 0
	err = a.walkBlobs(func(_, contentHash string, entry fs.DirEntry) error {
		if known, err := referenced(ctx, lookup, contentHash); err != nil || known {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("read a stored original's size: %w", err)
		}
		a.status.AddUnreferenced(opstatus.UnreferencedOriginal{ContentHash: contentHash, Size: info.Size()})
		unreferenced++
		return nil
	})
	if err != nil {
		return 0, err
	}
	return unreferenced, nil
}
