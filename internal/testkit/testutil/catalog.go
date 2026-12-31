package testutil

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// migratedCatalog is the file of an empty catalog with every migration
// applied. Running them takes a quarter of a second under the race detector,
// so a test process does it once.
var migratedCatalog = sync.OnceValues(func() (content []byte, err error) {
	dir, err := os.MkdirTemp("", "mailarkiv-catalog-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	path := filepath.Join(dir, "catalog.db")
	db, err := sqlitedb.Open(path)
	if err != nil {
		return nil, err
	}
	// Closing moves the write-ahead log into the file, so the file is whole.
	if err := db.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

// OpenCatalog opens the catalog at path as sqlitedb.Open does. A missing one
// starts as a copy of a migrated catalog. The caller closes it.
func OpenCatalog(t testing.TB, path string) *sqlitedb.DB {
	t.Helper()
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		content, err := migratedCatalog()
		if err != nil {
			t.Fatalf("migrate a catalog: %v", err)
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sqlitedb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return db
}
