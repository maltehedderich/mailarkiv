package identity

import (
	"crypto/sha256"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// buildVersion8Catalog writes a catalog at user_version 8: the first eight
// migrations only, and rows written by hand. Anna's password is goodPassword
// and Ben's is newPassword. Ben has a session with the given token.
func buildVersion8Catalog(t *testing.T, path, token string, signedIn time.Time) {
	t.Helper()
	// Glob returns the names sorted, which is the order the numbers give.
	files, err := filepath.Glob(filepath.Join("..", "sqlitedb", "migrations", "*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 8 {
		t.Fatalf("found %d migrations, want at least 8", len(files))
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := raw.Exec(query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}

	for _, file := range files[:8] {
		schema, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(schema))
	}
	exec("PRAGMA user_version = 8")

	const insertAccount = "INSERT INTO account (id, email, password_hash, created_at) VALUES (?, ?, ?, ?)"
	exec(insertAccount, 3, "anna@example.test", lowCostHash(goodPassword), 1_000)
	exec(insertAccount, 7, "ben@example.test", lowCostHash(newPassword), 2_000)
	tokenHash := sha256.Sum256([]byte(token))
	exec("INSERT INTO session (token_hash, account_id, created_at, expires_at) VALUES (?, 7, ?, ?)",
		tokenHash[:], signedIn.UnixMilli(), signedIn.Add(12*time.Hour).UnixMilli())
}

// Migration 0009 changes the account table in place. Nobody loses an account,
// a password, or an open session, and nobody is shut out.
func TestUpgradeFromVersion8KeepsAccountsAndSessions(t *testing.T) {
	t.Parallel()
	const openToken = "a token from before the upgrade"
	signedIn := time.Date(2026, 11, 6, 9, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "catalog.db")
	buildVersion8Catalog(t, path, openToken, signedIn)

	db, err := sqlitedb.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	clock := testutil.NewFakeClock(signedIn.Add(time.Hour))
	f := &fixture{identity: New(db, clock.Now), db: db, clock: clock}

	type account struct {
		id        int64
		email     string
		createdAt int64
		disabled  int64
	}
	rows, err := db.Reader.Query("SELECT id, email, created_at, disabled FROM account ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []account
	for rows.Next() {
		var a account
		if err := rows.Scan(&a.id, &a.email, &a.createdAt, &a.disabled); err != nil {
			t.Fatal(err)
		}
		got = append(got, a)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []account{{3, "anna@example.test", 1_000, 0}, {7, "ben@example.test", 2_000, 0}}
	if !slices.Equal(got, want) {
		t.Errorf("accounts = %v, want %v", got, want)
	}

	var links int
	if err := db.Reader.QueryRow("SELECT COUNT(*) FROM account_link").Scan(&links); err != nil {
		t.Fatal(err)
	}
	if links != 0 {
		t.Errorf("account_link has %d rows, want none", links)
	}

	f.assertSession(t, openToken, "ben@example.test")
	f.assertSession(t, f.startSession(t, "anna@example.test", goodPassword), "anna@example.test")
	f.assertSession(t, f.startSession(t, "ben@example.test", newPassword), "ben@example.test")
}
