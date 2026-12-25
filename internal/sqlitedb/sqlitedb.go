// Package sqlitedb opens the catalog with its durability settings and applies
// the schema migrations. The modules that own the tables do all the reading and
// writing.
package sqlitedb

import (
	"context"
	"database/sql"
	"embed"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"

	// Registers the "sqlite" driver. ADR 0002 records the choice.
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// ErrNewerDatabase means the catalog was migrated by a newer binary, which
// this one can't read safely.
var ErrNewerDatabase = errors.New("the catalog is newer than this binary")

// IsDamaged reports whether err is SQLite saying that the file itself is
// broken. A read that fails for another reason, such as a disk error or too
// many open files, says nothing about the catalog.
func IsDamaged(err error) bool {
	failure, ok := errors.AsType[*sqlite.Error](err)
	if !ok {
		return false
	}
	// The low byte is the primary code. The rest narrows it down.
	code := failure.Code() & 0xff
	return code == sqlite3.SQLITE_CORRUPT || code == sqlite3.SQLITE_NOTADB
}

// settings apply to every connection. The driver runs each _pragma when it opens
// a connection, so connections the pool opens later get them too.
const settings = "_pragma=busy_timeout(5000)" +
	"&_pragma=journal_mode(WAL)" +
	"&_pragma=synchronous(FULL)" +
	"&_pragma=foreign_keys(ON)"

// The writer takes its lock at BEGIN, so a transaction that reads before it
// writes waits for another process instead of failing. The reader can't use
// this: on a query_only connection, BEGIN IMMEDIATE fails.
const (
	writerSettings = settings + "&_txlock=immediate"
	readerSettings = settings + "&_pragma=query_only(ON)"
)

//go:embed migrations/*.sql
var migrations embed.FS

// DB is the catalog. Writer holds one connection, so writes queue in this
// process. Reader is a pool that refuses writes.
type DB struct {
	Writer *sql.DB
	Reader *sql.DB
}

// Open opens the catalog at path, creating it if it's missing, and brings its
// schema up to date.
func Open(path string) (*DB, error) {
	return open(path, migrations)
}

// open is Open with the migrations taken from set, so tests can run the
// runner against migrations of their own.
func open(path string, set fs.FS) (*DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("find the catalog: %w", err)
	}
	// A URI keeps characters such as ? and # in the path from being read as
	// the start of the settings.
	location := (&url.URL{Scheme: "file", Path: absolute}).String()

	writer, err := sql.Open("sqlite", location+"?"+writerSettings)
	if err != nil {
		return nil, fmt.Errorf("open the catalog: %w", err)
	}
	writer.SetMaxOpenConns(1)
	if err := migrate(context.Background(), writer, set); err != nil {
		return nil, errors.Join(err, writer.Close())
	}

	reader, err := sql.Open("sqlite", location+"?"+readerSettings)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open the catalog for reading: %w", err), writer.Close())
	}
	if err := reader.Ping(); err != nil {
		return nil, errors.Join(fmt.Errorf("open the catalog for reading: %w", err), reader.Close(), writer.Close())
	}

	return &DB{Writer: writer, Reader: reader}, nil
}

// Close closes both pools.
func (db *DB) Close() error {
	return errors.Join(db.Reader.Close(), db.Writer.Close())
}

// SchemaVersion is the highest catalog version this binary's migrations reach.
func SchemaVersion() int {
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		// The pattern is fixed and valid, so only a broken build gets here.
		panic(fmt.Sprintf("list the embedded migrations: %v", err))
	}
	return len(files)
}

// OpenReadOnly opens an existing catalog for reading and returns its
// user_version. It never creates the file, sets no journal mode, and runs no
// migration, so the catalog's bytes stay as they are. The connections can't
// write.
func OpenReadOnly(ctx context.Context, path string) (*sql.DB, int, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, 0, fmt.Errorf("find the catalog: %w", err)
	}
	// mode=ro opens a missing file with an unclear error, so check first.
	if _, err := os.Stat(absolute); err != nil {
		return nil, 0, fmt.Errorf("open the catalog: %w", err)
	}
	location := (&url.URL{Scheme: "file", Path: absolute}).String()
	db, err := sql.Open("sqlite", location+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, 0, fmt.Errorf("open the catalog: %w", err)
	}
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return nil, 0, errors.Join(fmt.Errorf("read the catalog's version: %w", err), db.Close())
	}
	return db, version, nil
}

// OpenForBackup is OpenReadOnly for a catalog this binary can read: it
// refuses one that a newer binary migrated, with an error wrapping
// ErrNewerDatabase.
//
// A read-only open of a WAL catalog creates empty -wal and -shm files when
// they're missing, so the version in the file's header is checked first, and
// a stopped newer catalog is refused with its directory unchanged. The check
// after the open catches a newer version still in a running server's WAL.
func OpenForBackup(ctx context.Context, path string) (*sql.DB, int, error) {
	stored, err := headerVersion(path)
	if err != nil {
		return nil, 0, err
	}
	if stored > SchemaVersion() {
		return nil, 0, newerError(stored)
	}
	db, version, err := OpenReadOnly(ctx, path)
	if err != nil {
		return nil, 0, err
	}
	if version > SchemaVersion() {
		return nil, 0, errors.Join(newerError(version), db.Close())
	}
	return db, version, nil
}

func newerError(version int) error {
	return fmt.Errorf("%w: the catalog has version %d, and this binary knows versions up to %d",
		ErrNewerDatabase, version, SchemaVersion())
}

// headerVersion reads user_version from the catalog file's header: bytes 60
// to 63, big-endian, after the 16-byte magic string. It returns 0 for a file
// that isn't a SQLite database, which the open then refuses.
func headerVersion(path string) (int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, fmt.Errorf("open the catalog: %w", err)
	}
	// Opened for reading only, so closing it can't lose anything.
	defer file.Close()
	header := make([]byte, 100)
	if _, err := io.ReadFull(file, header); errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return 0, nil
	} else if err != nil {
		return 0, fmt.Errorf("read the catalog's header: %w", err)
	}
	if string(header[:16]) != "SQLite format 3\x00" {
		return 0, nil
	}
	return int(binary.BigEndian.Uint32(header[60:64])), nil
}

// migrate applies each migration in set that the catalog lacks, one
// transaction each, and counts them in PRAGMA user_version. It reads the
// version inside the write transaction, so `serve` and an account command
// starting together can't both apply the same file.
func migrate(ctx context.Context, writer *sql.DB, set fs.FS) (err error) {
	// Glob returns the names sorted, which is the order the numbers give.
	files, err := fs.Glob(set, "migrations/*.sql")
	if err != nil {
		return fmt.Errorf("list the migrations: %w", err)
	}

	// foreign_keys is a setting of one connection, so every step runs on the
	// same one.
	conn, err := writer.Conn(ctx)
	if err != nil {
		return fmt.Errorf("open the catalog: %w", err)
	}
	defer func() { err = errors.Join(err, conn.Close()) }()

	// An index on a large table is sorted in a temporary file by default. The
	// container's root file system is read-only, so SQLite finds no place for
	// one there, and the upgrade would fail.
	if _, err := conn.ExecContext(ctx, "PRAGMA temp_store = MEMORY"); err != nil {
		return fmt.Errorf("prepare the catalog for a migration: %w", err)
	}
	defer func() {
		_, resetErr := conn.ExecContext(ctx, "PRAGMA temp_store = DEFAULT")
		err = errors.Join(err, resetErr)
	}()

	for {
		applied, err := migrateOnce(ctx, conn, set, files)
		if err != nil {
			return err
		}
		if !applied {
			return nil
		}
	}
}

// migrateOnce applies the next migration and reports whether there was one.
//
// Foreign keys are off while it runs: rebuilding a table that another one
// references means dropping it, which fails while they're on. SQLite ignores
// the setting inside a transaction, so it changes outside one. A reference
// check before the commit takes the place of the enforcement.
func migrateOnce(ctx context.Context, conn *sql.Conn, set fs.FS, files []string) (applied bool, err error) {
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return false, fmt.Errorf("prepare the catalog for a migration: %w", err)
	}
	// Deferred first, so it runs after the rollback below.
	defer func() { err = errors.Join(err, enableForeignKeys(ctx, conn)) }()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("open the catalog: %w", err)
	}
	defer func() {
		if !applied {
			err = errors.Join(err, tx.Rollback())
		}
	}()

	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return false, fmt.Errorf("read the catalog's version: %w", err)
	}
	if version > len(files) {
		return false, fmt.Errorf("%w: the catalog has version %d, and this binary knows versions up to %d",
			ErrNewerDatabase, version, len(files))
	}
	if version == len(files) {
		return false, nil
	}

	name := files[version]
	statements, err := fs.ReadFile(set, name)
	if err != nil {
		return false, fmt.Errorf("read %s: %w", name, err)
	}
	if _, err := tx.ExecContext(ctx, string(statements)); err != nil {
		return false, fmt.Errorf("apply %s: %w", name, err)
	}
	// PRAGMA takes no parameters. The value is an integer this code computed.
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version+1)); err != nil {
		return false, fmt.Errorf("record %s: %w", name, err)
	}
	if err := checkReferences(ctx, tx); err != nil {
		return false, fmt.Errorf("apply %s: %w", name, err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit %s: %w", name, err)
	}
	return true, nil
}

// checkReferences fails if any row refers to a row that doesn't exist.
func checkReferences(ctx context.Context, tx *sql.Tx) error {
	var (
		table, parent string
		rowID         sql.NullInt64 // NULL for a table without rowids.
		constraint    int64
	)
	err := tx.QueryRowContext(ctx, "PRAGMA foreign_key_check").Scan(&table, &rowID, &parent, &constraint)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check references: %w", err)
	}
	return fmt.Errorf("a row in %s refers to a missing row in %s", table, parent)
}

// enableForeignKeys turns enforcement back on and confirms it, because
// SQLite ignores the setting without an error while a transaction is open.
func enableForeignKeys(ctx context.Context, conn *sql.Conn) error {
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		return fmt.Errorf("turn foreign keys back on: %w", err)
	}
	var on int
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&on); err != nil {
		return fmt.Errorf("read foreign_keys: %w", err)
	}
	if on != 1 {
		return fmt.Errorf("foreign_keys reads %d after turning it back on", on)
	}
	return nil
}

// InTx runs fn in a transaction on db, and commits only if fn returns nil.
// Otherwise it rolls back and returns fn's error.
func InTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin a transaction: %w", err)
	}
	if err := fn(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
