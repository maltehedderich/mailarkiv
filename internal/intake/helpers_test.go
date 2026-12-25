package intake

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

var testNow = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

type fixture struct {
	dataDir string
	db      *sqlitedb.DB
	archive *archive.Archive
	status  *opstatus.Status
	logger  *slog.Logger
	log     *testutil.LockedBuffer
	clock   *testutil.FakeClock
	intake  *Intake
}

// newFixture opens an intake that listens, over an empty catalog.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	logger, log := testutil.NewLogger()
	f := &fixture{dataDir: filepath.Join(t.TempDir(), "data"), logger: logger, log: log, clock: testutil.NewFakeClock(testNow)}
	if err := os.Mkdir(f.dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlitedb.Open(filepath.Join(f.dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	f.db = db
	f.status = opstatus.New(logger, f.clock.Now)
	if f.archive, err = archive.Open(f.dataDir, db, f.status, logger, f.clock.Now); err != nil {
		t.Fatal(err)
	}
	f.intake = f.reopen(t, true)
	return f
}

// reopen returns a new intake over the same catalog, as the next start opens
// it.
func (f *fixture) reopen(t *testing.T, listening bool) *Intake {
	t.Helper()
	intake, err := Open(context.Background(), Deps{
		DB: f.db, Archive: f.archive, Logger: f.logger, Now: f.clock.Now, Listening: listening,
	})
	if err != nil {
		t.Fatal(err)
	}
	return intake
}

func (f *fixture) add(t *testing.T, name string, networks ...string) SourceDetails {
	t.Helper()
	source, err := f.intake.Add(context.Background(), SourceInput{Name: name, Networks: networks})
	if err != nil {
		t.Fatal(err)
	}
	return source
}

// remove removes a source as the catalog holds it. It takes effect for
// deliveries at the next start.
func (f *fixture) remove(t *testing.T, id int64) {
	t.Helper()
	for _, statement := range []string{
		"UPDATE smtp_source SET removed_at = 1, address_key = NULL WHERE id = ?",
		"DELETE FROM smtp_source_network WHERE source_id = ?",
	} {
		if _, err := f.db.Writer.Exec(statement, id); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *fixture) count(t *testing.T, query string) int {
	t.Helper()
	var n int
	if err := f.db.Reader.QueryRow(query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
