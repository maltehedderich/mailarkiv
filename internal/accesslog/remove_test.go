package accesslog

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

func (f *fixture) count(t *testing.T, table string) int {
	t.Helper()
	var count int
	if err := f.db.Reader.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func ids(first, count int64) []int64 {
	list := make([]int64, count)
	for i := range list {
		list[i] = first + int64(i)
	}
	return list
}

func TestRemoveOld(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// More records than a batch, and one with more messages than a batch.
	for message := range int64(2*removeRecords + 1) {
		f.begin(t, opening(1, message+1))
	}
	export := f.begin(t, Request{AccountID: 1, Action: ExportDownload})
	if err := export.AddMessages(t.Context(), ids(1, 2*removeMessages+1)); err != nil {
		t.Fatal(err)
	}
	// Exactly 30 days old at the removal, so it stays.
	f.clock.Advance(time.Millisecond)
	kept := f.begin(t, opening(2, 1))
	f.clock.Advance(30 * day)
	latest := f.begin(t, opening(1, 2))

	if err := f.RemoveOld(t.Context(), 30); err != nil {
		t.Fatal(err)
	}
	page, err := f.List(t.Context(), Filter{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || page.Entries[0].ID != latest.ID() || page.Entries[1].ID != kept.ID() {
		t.Errorf("%d records are left: %+v, want %d and %d", page.Total, page.Entries, latest.ID(), kept.ID())
	}
	if got := f.count(t, "access_record_message"); got != 2 {
		t.Errorf("%d messages are left, want 2", got)
	}
}

func TestRemoveOldRefusesAWrongNumberOfDays(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.clock.Advance(4000 * day)
	for _, days := range []int{-1, 0, 3651} {
		if err := f.RemoveOld(t.Context(), days); err == nil {
			t.Errorf("%d days were accepted", days)
		}
	}
	if got := f.count(t, "access_record"); got != 1 {
		t.Errorf("%d records are left, want 1", got)
	}
}

// The clock in here jumps ahead whenever everything waits.
func TestRemoveDaily(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		db, err := sqlitedb.Open(filepath.Join(t.TempDir(), "catalog.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		log := New(db, time.Now)
		f := &fixture{Log: log}
		f.setRecording(t, true)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			log.RemoveDaily(ctx, 1, slog.New(slog.DiscardHandler))
		}()

		time.Sleep(day - time.Second)
		if got := f.count(t, "access_record"); got != 1 {
			t.Errorf("%d records before a day has passed, want 1", got)
		}
		time.Sleep(day + 2*time.Second)
		if got := f.count(t, "access_record"); got != 0 {
			t.Errorf("%d records after two days, want none", got)
		}
		cancel()
		<-ended
	})
}
