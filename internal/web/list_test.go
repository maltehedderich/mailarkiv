package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// With 10,000 messages, a page answers in under 2 seconds: the first, one in
// the middle, the last, which has the deepest offset, and the empty one after
// it. Each holds its own 50 messages, newest first. The seeded IDs rise with
// the import times, so a page starts 50 IDs below the page before. The
// archive's tests walk every page of a shorter list.
func TestListAtTenThousand(t *testing.T) {
	const messages = 10_000
	const pageSize = 50
	const budget = 2 * time.Second

	h := newHarness(t, Routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	seedMessages(t, h, messages)

	type listed struct {
		Items []struct {
			ID     int64 `json:"id"`
			Latest struct {
				ObservedAt string `json:"observed_at"`
			} `json:"latest"`
		} `json:"items"`
		PageSize int `json:"page_size"`
		Total    int `json:"total"`
	}

	lastPage := messages / pageSize
	for _, tt := range []struct{ page, items int }{
		{1, pageSize},
		{lastPage / 2, pageSize},
		{lastPage, pageSize},
		{lastPage + 1, 0},
	} {
		started := time.Now()
		response, body := h.do(t, http.MethodGet, "/api/messages?page="+strconv.Itoa(tt.page), session)
		if took := time.Since(started); took >= budget {
			t.Errorf("page %d took %v, want under %v", tt.page, took, budget)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("page %d: status %d %s", tt.page, response.StatusCode, body)
		}
		var got listed
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("page %d: %v", tt.page, err)
		}
		if got.Total != messages || got.PageSize != pageSize {
			t.Fatalf("page %d: total = %d and page size = %d, want %d and %d", tt.page, got.Total, got.PageSize, messages, pageSize)
		}
		if len(got.Items) != tt.items {
			t.Fatalf("page %d has %d items, want %d", tt.page, len(got.Items), tt.items)
		}
		var previous time.Time
		for i, item := range got.Items {
			if want := int64(messages - (tt.page-1)*pageSize - i); item.ID != want {
				t.Fatalf("page %d: item %d is message %d, want %d", tt.page, i+1, item.ID, want)
			}
			at, err := time.Parse(time.RFC3339Nano, item.Latest.ObservedAt)
			if err != nil {
				t.Fatalf("page %d: observed_at %q: %v", tt.page, item.Latest.ObservedAt, err)
			}
			// Each seeded import has its own time, so most recent first is
			// strictly decreasing.
			if !previous.IsZero() && !at.Before(previous) {
				t.Fatalf("page %d: message %d imported at %v follows %v", tt.page, item.ID, at, previous)
			}
			previous = at
		}
	}
}

// seedMessages writes count messages straight to the catalog in one
// transaction, each with one import a second after the last, dated by that
// import as capture dates it. Real imports would take minutes, and archtest
// ignores test files. Three statements instead of three per message, because
// the race detector slows each one.
func seedMessages(t *testing.T, h *harness, count int) {
	t.Helper()
	first := testNow.Add(-time.Duration(count) * time.Second).UnixMilli()
	err := sqlitedb.InTx(context.Background(), h.db.Writer, func(tx *sql.Tx) error {
		for _, step := range []struct {
			query string
			args  []any
		}{
			{`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
			  INSERT INTO message (id, content_hash, size, first_archived_at, list_date, processing_state)
			  SELECT i, printf('%064x', i), 100 + i, ? + i * 1000, ? + i * 1000, 'not_processed' FROM n`, []any{count, first, first}},
			{`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
			  INSERT INTO source_observation (id, message_id, source_type, observed_at, account_email, file_name)
			  SELECT i, i, 'manual_import', ? + i * 1000, 'admin@example.test', printf('seed-%05d.eml', i) FROM n`, []any{count, first}},
			{`UPDATE message SET latest_observation_id = id`, nil},
		} {
			if _, err := tx.Exec(step.query, step.args...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
