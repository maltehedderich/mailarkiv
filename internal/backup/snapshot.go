package backup

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/maltehedderich/mailarkiv/internal/identity"
	"github.com/maltehedderich/mailarkiv/internal/search"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// snapshot is a copy of the catalog at one moment, in tmp/, without sessions,
// sign-in limits, or index state. It stays until close.
//
// Its files are named backup-<hex>.<suffix>, beside backup-<hex>.lock, which
// it holds with LOCK_EX. A server that starts during the backup skips files
// whose lock is held, and removes them once the lock is free, as after a
// killed backup.
type snapshot struct {
	path    string
	version int
	// live answers whether a message still exists. It's nil when the
	// catalog was copied because no server had it open.
	live  *sql.DB
	db    *sql.DB
	lock  *os.File
	files []string
}

// tempDirSetting guards SQLite's temp_store_directory, which is one setting
// for the whole process.
var tempDirSetting sync.Mutex

// takeSnapshot copies the catalog at catalogPath into tmpDir and strips it.
// It refuses a catalog that a newer binary migrated before it creates
// anything, unless that catalog has to be copied first.
func takeSnapshot(ctx context.Context, catalogPath, tmpDir string) (_ *snapshot, err error) {
	// Opening a WAL catalog whose -shm file is gone, as after a crash, would
	// create one in the data directory, so a copy is opened instead. Without
	// -shm, no server has the catalog open.
	copyFirst := exists(catalogPath+"-wal") && !exists(catalogPath+"-shm")
	var live *sql.DB
	if !copyFirst {
		live, _, err = sqlitedb.OpenForBackup(ctx, catalogPath)
		if err != nil {
			return nil, err
		}
	}

	s := &snapshot{live: live}
	defer func() {
		if err != nil {
			err = errors.Join(err, s.close())
		}
	}()
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return nil, fmt.Errorf("create the temp directory: %w", err)
	}
	prefix, err := s.takeLock(tmpDir)
	if err != nil {
		return nil, err
	}

	source := live
	if copyFirst {
		copied := prefix + ".copy.db"
		s.files = append(s.files, copied, copied+"-wal", copied+"-shm")
		if err := copyFile(catalogPath, copied); err != nil {
			return nil, err
		}
		if err := copyFile(catalogPath+"-wal", copied+"-wal"); err != nil {
			return nil, err
		}
		source, _, err = sqlitedb.OpenForBackup(ctx, copied)
		if err != nil {
			return nil, err
		}
		defer source.Close()
	}

	s.path = prefix + ".db"
	s.files = append(s.files, s.path, s.path+"-journal")
	if err := vacuumInto(ctx, source, s.path, tmpDir); err != nil {
		return nil, err
	}
	if err := s.strip(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// takeLock creates and locks tmp/backup-<hex>.lock and returns the path
// without its suffix.
func (s *snapshot) takeLock(tmpDir string) (string, error) {
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	prefix := filepath.Join(tmpDir, "backup-"+hex.EncodeToString(random))
	lock, err := os.OpenFile(prefix+".lock", os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return "", fmt.Errorf("create the backup's lock: %w", err)
	}
	s.lock = lock
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return "", fmt.Errorf("lock the backup's files: %w", err)
	}
	// A starting server may have seen the file before the lock and removed
	// it as a leftover. Then the lock protects nothing.
	held, err := lock.Stat()
	if err != nil {
		return "", err
	}
	named, err := os.Lstat(prefix + ".lock")
	if err != nil || !os.SameFile(held, named) {
		return "", errors.New("a starting server removed the backup's temp files: run the backup again")
	}
	return prefix, nil
}

func copyFile(from, to string) error {
	source, err := os.Open(from)
	if err != nil {
		return fmt.Errorf("copy the catalog: %w", err)
	}
	// Opened for reading only, so closing it can't lose anything.
	defer source.Close()
	target, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("copy the catalog: %w", err)
	}
	_, err = io.Copy(target, source)
	if err := errors.Join(err, target.Close()); err != nil {
		return fmt.Errorf("copy the catalog: %w", err)
	}
	return nil
}

// vacuumInto writes a consistent copy of source to path in one read
// transaction, so a running server keeps writing. SQLite's temp files go to
// tmpDir, because the system's temp directory may be read-only or small.
func vacuumInto(ctx context.Context, source *sql.DB, path, tmpDir string) error {
	conn, err := source.Conn(ctx)
	if err != nil {
		return fmt.Errorf("copy the catalog: %w", err)
	}
	// The connection is returned to a pool that closes with source.
	defer conn.Close()

	tempDirSetting.Lock()
	defer tempDirSetting.Unlock()
	quoted := "'" + strings.ReplaceAll(tmpDir, "'", "''") + "'"
	if _, err := conn.ExecContext(ctx, "PRAGMA temp_store_directory = "+quoted); err != nil {
		return fmt.Errorf("set the catalog copy's temp directory: %w", err)
	}
	_, err = conn.ExecContext(ctx, "VACUUM INTO ?", path)
	_, resetErr := conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA temp_store_directory = ''")
	if err := errors.Join(err, resetErr); err != nil {
		return fmt.Errorf("copy the catalog: %w", err)
	}
	return nil
}

// strip deletes what the backup leaves out, with secure_delete so the
// deleted bytes are zeroed in the file.
func (s *snapshot) strip(ctx context.Context) error {
	location := (&url.URL{Scheme: "file", Path: s.path}).String()
	db, err := sql.Open("sqlite", location+"?_pragma=journal_mode(DELETE)&_pragma=synchronous(OFF)"+
		"&_pragma=foreign_keys(ON)&_pragma=secure_delete(ON)&_pragma=temp_store(MEMORY)")
	if err != nil {
		return fmt.Errorf("open the catalog copy: %w", err)
	}
	db.SetMaxOpenConns(1)
	s.db = db
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&s.version); err != nil {
		return fmt.Errorf("read the catalog copy's version: %w", err)
	}
	if s.version > sqlitedb.SchemaVersion() {
		return fmt.Errorf("%w: the catalog has version %d", sqlitedb.ErrNewerDatabase, s.version)
	}
	err = sqlitedb.InTx(ctx, db, func(tx *sql.Tx) error {
		if err := identity.ClearEphemeral(ctx, tx); err != nil {
			return err
		}
		return search.ClearIndexState(ctx, tx)
	})
	if err != nil {
		return fmt.Errorf("strip the catalog copy: %w", err)
	}
	return nil
}

// closeCopy closes the connection to the copy, so its file is final.
func (s *snapshot) closeCopy() error {
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

// close removes the snapshot's files, the lock last.
func (s *snapshot) close() error {
	errs := []error{s.closeCopy()}
	if s.live != nil {
		errs = append(errs, s.live.Close())
	}
	for _, path := range s.files {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if s.lock != nil {
		if err := os.Remove(s.lock.Name()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
		errs = append(errs, s.lock.Close())
	}
	return errors.Join(errs...)
}
