package search

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

func countRows(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A backup's catalog copy holds no index state, so the restored server
// builds a new index from the start, with no rebuild left running and no
// Needs rebuild mark.
func TestClearIndexState(t *testing.T) {
	db := testutil.OpenCatalog(t, filepath.Join(t.TempDir(), "catalog.db"))
	defer db.Close()
	for _, statement := range []string{
		"INSERT INTO account (id, email, password_hash, created_at) VALUES (1, 'a@example.test', 'x', 1)",
		"INSERT INTO search_rebuild (id, started_by, started_at) VALUES (1, 1, 1)",
		"INSERT INTO search_generation (role, schema_version, cursor, created_at) VALUES ('active', 1, 5, 1)",
		"INSERT INTO search_generation (role, schema_version, cursor, rebuild_id, created_at) VALUES ('building', 1, 2, 1, 2)",
		"INSERT INTO search_needs_rebuild (id, category, since) VALUES (1, 'index_damaged', 3)",
	} {
		if _, err := db.Writer.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}

	// The writer's connections enforce foreign keys, as the backup's do.
	ctx := context.Background()
	if err := sqlitedb.InTx(ctx, db.Writer, func(tx *sql.Tx) error { return ClearIndexState(ctx, tx) }); err != nil {
		t.Fatalf("ClearIndexState: %v", err)
	}
	for _, table := range []string{"search_generation", "search_rebuild", "search_needs_rebuild"} {
		if n := countRows(t, db.Reader, table); n != 0 {
			t.Errorf("%s holds %d rows, want none", table, n)
		}
	}
	if n := countRows(t, db.Reader, "account"); n != 1 {
		t.Errorf("account holds %d rows, want 1", n)
	}
}

// A catalog from before search existed has none of the tables, and there's
// nothing to clear.
func TestClearIndexStateOnACatalogWithoutSearch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"0001_initial.sql", "0002_imap_collection.sql"} {
		statements, err := os.ReadFile(filepath.Join("..", "sqlitedb", "migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(statements)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := ClearIndexState(ctx, tx); err != nil {
		t.Fatalf("ClearIndexState: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
