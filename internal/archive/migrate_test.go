package archive

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// version1Entry is one entry in a catalog at user_version 1, which records
// only imports.
type version1Entry struct {
	id           int64
	messageID    int64
	observedAt   int64
	accountEmail string
	fileName     *string
}

// buildVersion1Catalog writes a catalog at user_version 1: the first
// migration only, and rows written by hand.
func buildVersion1Catalog(t *testing.T, dataDir string, bodies map[int64][]byte, entries []version1Entry) {
	t.Helper()
	schema, err := os.ReadFile(filepath.Join("..", "sqlitedb", "migrations", "0001_initial.sql"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(string(schema)); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("PRAGMA user_version = 1"); err != nil {
		t.Fatal(err)
	}

	latest := map[int64]int64{}
	for _, entry := range entries {
		latest[entry.messageID] = max(latest[entry.messageID], entry.id)
	}
	for id, body := range bodies {
		if _, err := raw.Exec("INSERT INTO message (id, content_hash, size) VALUES (?, ?, ?)", id, testutil.SHA256Hex(body), len(body)); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dataDir, filepath.FromSlash(blobPath(testutil.SHA256Hex(body))))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range entries {
		_, err := raw.Exec(`INSERT INTO source_observation (id, message_id, source_type, observed_at, account_email, file_name)
			VALUES (?, ?, 'manual_import', ?, ?, ?)`,
			entry.id, entry.messageID, entry.observedAt, entry.accountEmail, entry.fileName)
		if err != nil {
			t.Fatal(err)
		}
	}
	for messageID, observationID := range latest {
		if _, err := raw.Exec("UPDATE message SET latest_observation_id = ? WHERE id = ?", observationID, messageID); err != nil {
			t.Fatal(err)
		}
	}
}

// Migration 0002 rebuilds source_observation, which message references. A
// catalog with imports must come through with its list, history, and stored
// originals unchanged.
func TestMigrateVersion1Catalog(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	bodies := map[int64][]byte{
		1: []byte("From: anna@example.test\r\nSubject: Invoice\r\n\r\nInvoice\r\n"),
		2: []byte("From: ben@example.test\r\nSubject: Notes\r\n\r\nNotes\r\n"),
		3: []byte("From: cara@example.test\r\nSubject: Report\r\n\r\nReport\r\n"),
	}
	entries := []version1Entry{
		{id: 1, messageID: 1, observedAt: 1_000, accountEmail: "admin@example.test", fileName: name("invoice.eml")},
		{id: 2, messageID: 2, observedAt: 2_000, accountEmail: "admin@example.test", fileName: nil},
		{id: 3, messageID: 3, observedAt: 3_000, accountEmail: "other@example.test", fileName: name("report.eml")},
		{id: 4, messageID: 1, observedAt: 4_000, accountEmail: "other@example.test", fileName: name("invoice-again.eml")},
		{id: 5, messageID: 3, observedAt: 5_000, accountEmail: "admin@example.test", fileName: name("report.eml")},
	}
	buildVersion1Catalog(t, dataDir, bodies, entries)

	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatalf("sqlitedb.Open on a version 1 catalog: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	clock := func() time.Time { return testNow }
	archive, err := Open(dataDir, db, opstatus.New(logger, clock), logger, clock)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("the list keeps its messages and counts", func(t *testing.T) {
		page, err := archive.List(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		// Newest list date first. Until processing reads a message, its list
		// date is its first entry's time: message 3 (3,000), 2 (2,000), 1 (1,000).
		want := []Message{
			{ID: 3, ContentHash: testutil.SHA256Hex(bodies[3]), Size: int64(len(bodies[3])), ObservationCount: 2,
				Latest: ImportEntry{ObservedAt: time.UnixMilli(5_000).UTC(), AccountEmail: "admin@example.test", FileName: name("report.eml")}},
			{ID: 2, ContentHash: testutil.SHA256Hex(bodies[2]), Size: int64(len(bodies[2])), ObservationCount: 1,
				Latest: ImportEntry{ObservedAt: time.UnixMilli(2_000).UTC(), AccountEmail: "admin@example.test", FileName: nil}},
			{ID: 1, ContentHash: testutil.SHA256Hex(bodies[1]), Size: int64(len(bodies[1])), ObservationCount: 2,
				Latest: ImportEntry{ObservedAt: time.UnixMilli(4_000).UTC(), AccountEmail: "other@example.test", FileName: name("invoice-again.eml")}},
		}
		if page.Total != 3 || len(page.Items) != len(want) {
			t.Fatalf("page = %+v, want 3 items and a total of 3", page)
		}
		for i := range want {
			if !equalMessages(page.Items[i], want[i]) {
				t.Errorf("item %d = %+v, want %+v", i, page.Items[i], want[i])
			}
		}
	})

	t.Run("history keeps every entry", func(t *testing.T) {
		for messageID := range bodies {
			history, err := archive.History(ctx, messageID)
			if err != nil {
				t.Fatal(err)
			}
			var want []version1Entry
			for i := len(entries) - 1; i >= 0; i-- {
				if entries[i].messageID == messageID {
					want = append(want, entries[i])
				}
			}
			if len(history.Entries) != len(want) {
				t.Fatalf("message %d has %d entries, want %d", messageID, len(history.Entries), len(want))
			}
			for i, entry := range want {
				got := history.Entries[i]
				imported := ImportEntry{ObservedAt: time.UnixMilli(entry.observedAt), AccountEmail: entry.accountEmail, FileName: entry.fileName}
				if !sameEntry(got, imported) {
					t.Errorf("message %d entry %d = %+v, want %+v", messageID, i, got, entry)
				}
			}
		}
	})

	t.Run("stored originals are unchanged", func(t *testing.T) {
		for messageID, body := range bodies {
			original, err := archive.OpenVerified(ctx, messageID)
			if err != nil {
				t.Fatalf("message %d: %v", messageID, err)
			}
			got, err := io.ReadAll(original.File)
			original.File.Close()
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(body) {
				t.Errorf("message %d reads %q, want %q", messageID, got, body)
			}
		}
	})

	t.Run("latest entries point at the same rows", func(t *testing.T) {
		for messageID, want := range map[int64]int64{1: 4, 2: 2, 3: 5} {
			var latest int64
			if err := db.Reader.QueryRow("SELECT latest_observation_id FROM message WHERE id = ?", messageID).Scan(&latest); err != nil {
				t.Fatal(err)
			}
			if latest != want {
				t.Errorf("message %d latest_observation_id = %d, want %d", messageID, latest, want)
			}
		}
	})

	t.Run("references hold", func(t *testing.T) {
		rows, err := db.Reader.Query("PRAGMA foreign_key_check")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		if rows.Next() {
			t.Error("foreign_key_check found a broken reference")
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}

		_, err = db.Writer.Exec(`INSERT INTO source_observation (message_id, source_type, observed_at, account_email)
			VALUES (999, 'manual_import', 1, 'admin@example.test')`)
		if err == nil {
			t.Error("the catalog accepted an entry for message 999")
		}
	})
}

func equalNames(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// version2Entry is one entry in a catalog at user_version 2 or 3: an import,
// or a collection when sourceID is set.
type version2Entry struct {
	id           int64
	messageID    int64
	observedAt   int64
	accountEmail string  // Imports only.
	fileName     *string // Imports only.
	sourceID     int64   // Collections only.
	folderID     int64   // Collections only.
	receivedAt   *int64  // Collections only.
}

func (e version2Entry) want() Entry {
	if e.sourceID == 0 {
		return ImportEntry{ObservedAt: time.UnixMilli(e.observedAt), AccountEmail: e.accountEmail, FileName: e.fileName}
	}
	entry := CollectionEntry{ObservedAt: time.UnixMilli(e.observedAt), SourceID: e.sourceID, FolderID: e.folderID}
	if e.receivedAt != nil {
		received := time.UnixMilli(*e.receivedAt)
		entry.ReceivedAt = &received
	}
	return entry
}

// buildVersion2Catalog writes a catalog at user_version 2: the first two
// migrations, and rows written by hand. The message sequence is set to
// sequence.
func buildVersion2Catalog(t *testing.T, dataDir string, bodies map[int64][]byte, entries []version2Entry, sequence int64) {
	t.Helper()
	raw, err := sql.Open("sqlite", filepath.Join(dataDir, "catalog.db"))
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
	for _, file := range []string{"0001_initial.sql", "0002_imap_collection.sql"} {
		schema, err := os.ReadFile(filepath.Join("..", "sqlitedb", "migrations", file))
		if err != nil {
			t.Fatal(err)
		}
		exec(string(schema))
	}
	exec("PRAGMA user_version = 2")

	exec(`INSERT INTO imap_source (id, name, host, port, security, user_name, user_key, sealed_password, created_at)
		VALUES (1, 'Anna', 'imap.example.test', 993, 'tls', 'anna@example.test', 'anna@example.test', x'00', 0)`)
	exec(`INSERT INTO imap_folder (id, source_id, name, chosen, uid_validity, last_uid) VALUES (1, 1, 'INBOX', 1, 7, 2)`)

	latest := map[int64]int64{}
	collected := map[int64]bool{}
	for _, entry := range entries {
		latest[entry.messageID] = max(latest[entry.messageID], entry.id)
		if entry.sourceID != 0 {
			collected[entry.messageID] = true
		}
	}
	for id, body := range bodies {
		exec("INSERT INTO message (id, content_hash, size) VALUES (?, ?, ?)", id, testutil.SHA256Hex(body), len(body))
		path := filepath.Join(dataDir, filepath.FromSlash(blobPath(testutil.SHA256Hex(body))))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range entries {
		if entry.sourceID == 0 {
			exec(`INSERT INTO source_observation (id, message_id, source_type, observed_at, account_email, file_name)
				VALUES (?, ?, 'manual_import', ?, ?, ?)`,
				entry.id, entry.messageID, entry.observedAt, entry.accountEmail, entry.fileName)
			continue
		}
		exec(`INSERT INTO source_observation (id, message_id, source_type, observed_at, imap_source_id, imap_folder_id, received_at)
			VALUES (?, ?, 'imap_collection', ?, ?, ?, ?)`,
			entry.id, entry.messageID, entry.observedAt, entry.sourceID, entry.folderID, entry.receivedAt)
	}
	for messageID, observationID := range latest {
		exec("UPDATE message SET latest_observation_id = ? WHERE id = ?", observationID, messageID)
	}
	exec("INSERT INTO collected_message_count (imap_source_id, messages) VALUES (1, ?)", len(collected))
	exec("UPDATE sqlite_sequence SET seq = ? WHERE name = 'message'", sequence)
}

// Migration 0003 rebuilds message, which source_observation references. A
// catalog with imports and collections must come through with its history
// and stored originals unchanged, and every message waiting to be processed.
func TestMigrateVersion2Catalog(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	bodies := map[int64][]byte{
		1: []byte("From: anna@example.test\r\nSubject: Invoice\r\n\r\nInvoice\r\n"),
		2: []byte("From: ben@example.test\r\nSubject: Notes\r\n\r\nNotes\r\n"),
		3: []byte("From: cara@example.test\r\nSubject: Report\r\n\r\nReport\r\n"),
	}
	received := int64(500)
	// Message 1 has two imports and a collection, message 2 only a
	// collection, and message 3 only an import.
	entries := []version2Entry{
		{id: 1, messageID: 1, observedAt: 1_000, accountEmail: "admin@example.test", fileName: name("invoice.eml")},
		{id: 2, messageID: 3, observedAt: 2_000, accountEmail: "admin@example.test"},
		{id: 3, messageID: 1, observedAt: 3_000, sourceID: 1, folderID: 1, receivedAt: &received},
		{id: 4, messageID: 2, observedAt: 4_000, sourceID: 1, folderID: 1},
		{id: 5, messageID: 1, observedAt: 6_000, accountEmail: "other@example.test", fileName: name("invoice-again.eml")},
	}
	// The sequence runs ahead of the highest ID, as after a row deleted by
	// hand, so a sequence recomputed from the rows would hand out ID 4 again.
	const sequence = 10
	buildVersion2Catalog(t, dataDir, bodies, entries, sequence)

	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatalf("sqlitedb.Open on a version 2 catalog: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	clock := func() time.Time { return testNow }
	archive, err := Open(dataDir, db, opstatus.New(logger, clock), logger, clock)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("every message waits to be processed, dated by its first entry", func(t *testing.T) {
		earliest := map[int64]int64{1: 1_000, 2: 4_000, 3: 2_000}
		for messageID, want := range earliest {
			var firstArchived, listDate int64
			var state string
			var seq sql.NullInt64
			err := db.Reader.QueryRow(
				"SELECT first_archived_at, list_date, processing_state, processed_seq FROM message WHERE id = ?",
				messageID).Scan(&firstArchived, &listDate, &state, &seq)
			if err != nil {
				t.Fatal(err)
			}
			if firstArchived != want || listDate != want || state != "not_processed" || seq.Valid {
				t.Errorf("message %d: first_archived_at %d, list_date %d, %s, processed_seq %v; want %d, %d, not_processed, NULL",
					messageID, firstArchived, listDate, state, seq, want, want)
			}
		}
	})

	t.Run("the list holds every message in list date order", func(t *testing.T) {
		page, err := archive.List(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		want := []Message{
			{ID: 2, ContentHash: testutil.SHA256Hex(bodies[2]), Size: int64(len(bodies[2])), ObservationCount: 1, Latest: entries[3].want()},
			{ID: 3, ContentHash: testutil.SHA256Hex(bodies[3]), Size: int64(len(bodies[3])), ObservationCount: 1, Latest: entries[1].want()},
			{ID: 1, ContentHash: testutil.SHA256Hex(bodies[1]), Size: int64(len(bodies[1])), ObservationCount: 3, Latest: entries[4].want()},
		}
		if page.Total != 3 || len(page.Items) != len(want) {
			t.Fatalf("page = %+v, want 3 items and a total of 3", page)
		}
		for i := range want {
			if !equalMessages(page.Items[i], want[i]) {
				t.Errorf("item %d = %+v, want %+v", i, page.Items[i], want[i])
			}
		}
	})

	t.Run("history keeps every entry", func(t *testing.T) {
		for messageID := range bodies {
			history, err := archive.History(ctx, messageID)
			if err != nil {
				t.Fatal(err)
			}
			var want []Entry
			for i := len(entries) - 1; i >= 0; i-- {
				if entries[i].messageID == messageID {
					want = append(want, entries[i].want())
				}
			}
			if len(history.Entries) != len(want) {
				t.Fatalf("message %d has %d entries, want %d", messageID, len(history.Entries), len(want))
			}
			for i := range want {
				if !sameEntry(history.Entries[i], want[i]) {
					t.Errorf("message %d entry %d = %+v, want %+v", messageID, i, history.Entries[i], want[i])
				}
			}
		}
	})

	t.Run("latest entries point at the same rows", func(t *testing.T) {
		for messageID, want := range map[int64]int64{1: 5, 2: 4, 3: 2} {
			var latest int64
			if err := db.Reader.QueryRow("SELECT latest_observation_id FROM message WHERE id = ?", messageID).Scan(&latest); err != nil {
				t.Fatal(err)
			}
			if latest != want {
				t.Errorf("message %d latest_observation_id = %d, want %d", messageID, latest, want)
			}
		}
	})

	t.Run("the collected count is unchanged", func(t *testing.T) {
		counts, err := archive.CollectedCounts(ctx, []int64{1})
		if err != nil {
			t.Fatal(err)
		}
		if counts[1] != 2 {
			t.Errorf("source 1 collected %d, want 2", counts[1])
		}
	})

	t.Run("stored originals are unchanged", func(t *testing.T) {
		for messageID, body := range bodies {
			original, err := archive.OpenVerified(ctx, messageID)
			if err != nil {
				t.Fatalf("message %d: %v", messageID, err)
			}
			got, err := io.ReadAll(original.File)
			original.File.Close()
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(body) {
				t.Errorf("message %d reads %q, want %q", messageID, got, body)
			}
		}
	})

	t.Run("references hold", func(t *testing.T) {
		rows, err := db.Reader.Query("PRAGMA foreign_key_check")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		if rows.Next() {
			t.Error("foreign_key_check found a broken reference")
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}

		_, err = db.Writer.Exec(`INSERT INTO source_observation (message_id, source_type, observed_at, account_email)
			VALUES (999, 'manual_import', 1, 'admin@example.test')`)
		if err == nil {
			t.Error("the catalog accepted an entry for message 999")
		}
	})

	t.Run("the list's indexes", func(t *testing.T) {
		indexes := map[string]bool{}
		rows, err := db.Reader.Query("SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = 'message'")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var index string
			if err := rows.Scan(&index); err != nil {
				t.Fatal(err)
			}
			indexes[index] = true
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if indexes["message_by_latest_observation"] {
			t.Error("message_by_latest_observation is still there")
		}
		for _, index := range []string{"message_list_order", "message_with_problems", "message_by_processed_seq", "message_not_processed"} {
			if !indexes[index] {
				t.Errorf("%s is missing, the indexes are %v", index, indexes)
			}
		}
	})

	t.Run("a new capture gets a new ID", func(t *testing.T) {
		result, err := archive.Import(ctx, bytes.NewReader([]byte("Subject: New\r\n\r\nNew\r\n")), ImportMeta{AccountEmail: account})
		if err != nil {
			t.Fatal(err)
		}
		stored, ok := result.(Stored)
		if !ok {
			t.Fatalf("result = %#v, want Stored", result)
		}
		if stored.Message.ID <= sequence {
			t.Errorf("new message ID = %d, want above %d", stored.Message.ID, sequence)
		}
	})
}

// version3Message is a message row in a catalog at user_version 3. A message
// that isn't not_processed has a summary with subject, and one processed
// with problems also has a problem.
type version3Message struct {
	body           []byte
	firstArchived  int64
	listDate       int64
	state          string
	processedSeq   *int64
	subject        string
	hasAttachments bool
}

// buildVersion3Catalog writes a catalog at user_version 3: the first three
// migrations, and rows written by hand.
func buildVersion3Catalog(t *testing.T, dataDir string, messages map[int64]version3Message, entries []version2Entry) {
	t.Helper()
	raw, err := sql.Open("sqlite", filepath.Join(dataDir, "catalog.db"))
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
	for _, file := range []string{"0001_initial.sql", "0002_imap_collection.sql", "0003_search_preview.sql"} {
		schema, err := os.ReadFile(filepath.Join("..", "sqlitedb", "migrations", file))
		if err != nil {
			t.Fatal(err)
		}
		exec(string(schema))
	}
	exec("PRAGMA user_version = 3")

	exec(`INSERT INTO imap_source (id, name, host, port, security, user_name, user_key, sealed_password, created_at)
		VALUES (1, 'Anna', 'imap.example.test', 993, 'tls', 'anna@example.test', 'anna@example.test', x'00', 0)`)
	exec(`INSERT INTO imap_folder (id, source_id, name, chosen, uid_validity, last_uid)
		VALUES (1, 1, 'INBOX', 1, 7, 2), (2, 1, 'Archiv', 1, 7, 1)`)

	for id, m := range messages {
		exec(`INSERT INTO message (id, content_hash, size, first_archived_at, list_date, processing_state, processed_seq)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, id, testutil.SHA256Hex(m.body), len(m.body), m.firstArchived, m.listDate, m.state, m.processedSeq)
		if m.state != "not_processed" {
			exec(`INSERT INTO message_summary (message_id, sender_address, more_senders, subject, has_attachments)
				VALUES (?, 'sender@example.test', 0, ?, ?)`, id, m.subject, m.hasAttachments)
		}
		if m.state == "processed_with_problems" {
			exec(`INSERT INTO message_problem (message_id, position, kind) VALUES (?, '', 'malformed_header')`, id)
		}
		path := filepath.Join(dataDir, filepath.FromSlash(blobPath(testutil.SHA256Hex(m.body))))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, m.body, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	latest := map[int64]int64{}
	collected := map[int64]bool{}
	for _, entry := range entries {
		latest[entry.messageID] = max(latest[entry.messageID], entry.id)
		if entry.sourceID != 0 {
			collected[entry.messageID] = true
			exec(`INSERT INTO source_observation (id, message_id, source_type, observed_at, imap_source_id, imap_folder_id, received_at)
				VALUES (?, ?, 'imap_collection', ?, ?, ?, ?)`,
				entry.id, entry.messageID, entry.observedAt, entry.sourceID, entry.folderID, entry.receivedAt)
			continue
		}
		exec(`INSERT INTO source_observation (id, message_id, source_type, observed_at, account_email, file_name)
			VALUES (?, ?, 'manual_import', ?, ?, ?)`,
			entry.id, entry.messageID, entry.observedAt, entry.accountEmail, entry.fileName)
	}
	for messageID, observationID := range latest {
		exec("UPDATE message SET latest_observation_id = ? WHERE id = ?", observationID, messageID)
	}
	exec("INSERT INTO collected_message_count (imap_source_id, messages) VALUES (1, ?)", len(collected))
}

// row is the source_observation row the entry was written as.
func (e version2Entry) row() observation {
	o := observation{id: e.id, messageID: e.messageID, observedAt: e.observedAt}
	if e.sourceID == 0 {
		o.sourceType = "manual_import"
		o.accountEmail = valid(e.accountEmail)
		if e.fileName != nil {
			o.fileName = valid(*e.fileName)
		}
		return o
	}
	o.sourceType = "imap_collection"
	o.sourceID = sql.NullInt64{Int64: e.sourceID, Valid: true}
	o.folderID = sql.NullInt64{Int64: e.folderID, Valid: true}
	if e.receivedAt != nil {
		o.receivedAt = sql.NullInt64{Int64: *e.receivedAt, Valid: true}
	}
	return o
}

// Migration 0004 rebuilds source_observation again, which message
// references. Every entry must keep its ID and values, so each message's
// latest entry, list row, and history stay the same.
func TestMigrateVersion3Catalog(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	seq := func(n int64) *int64 { return &n }
	messages := map[int64]version3Message{
		1: {body: []byte("From: anna@example.test\r\nSubject: Invoice\r\n\r\nInvoice\r\n"),
			firstArchived: 1_000, listDate: 10_000, state: "processed", processedSeq: seq(1), subject: "Invoice"},
		2: {body: []byte("From: ben@example.test\r\nSubject: Notes\r\n\r\nNotes\r\n"),
			firstArchived: 4_000, listDate: 8_000, state: "processed_with_problems", processedSeq: seq(2), subject: "Notes"},
		3: {body: []byte("From: cara@example.test\r\nSubject: Report\r\n\r\nReport\r\n"),
			firstArchived: 2_000, listDate: 2_000, state: "not_processed"},
	}
	received := int64(500)
	// Message 1 has two imports and a collection in each folder, message 2
	// only a collection, and message 3 only an import. ID 6 is missing, as
	// after a row deleted by hand, so a copy that renumbers would show.
	entries := []version2Entry{
		{id: 1, messageID: 1, observedAt: 1_000, accountEmail: "admin@example.test", fileName: name("invoice.eml")},
		{id: 2, messageID: 3, observedAt: 2_000, accountEmail: "admin@example.test"},
		{id: 3, messageID: 1, observedAt: 3_000, sourceID: 1, folderID: 1, receivedAt: &received},
		{id: 4, messageID: 2, observedAt: 4_000, sourceID: 1, folderID: 1},
		{id: 5, messageID: 1, observedAt: 5_000, sourceID: 1, folderID: 2},
		{id: 7, messageID: 1, observedAt: 7_000, accountEmail: "other@example.test", fileName: name("invoice-again.eml")},
	}
	buildVersion3Catalog(t, dataDir, messages, entries)

	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatalf("sqlitedb.Open on a version 3 catalog: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	clock := func() time.Time { return testNow }
	archive, err := Open(dataDir, db, opstatus.New(logger, clock), logger, clock)
	if err != nil {
		t.Fatal(err)
	}
	latestID := func(t *testing.T, messageID int64) int64 {
		t.Helper()
		var id int64
		if err := db.Reader.QueryRow("SELECT latest_observation_id FROM message WHERE id = ?", messageID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	t.Run("every entry keeps its ID and values", func(t *testing.T) {
		got := readObservations(t, db.Reader)
		if len(got) != len(entries) {
			t.Fatalf("observations = %+v, want %d", got, len(entries))
		}
		for i, entry := range entries {
			if want := entry.row(); got[i] != want {
				t.Errorf("observation %d = %+v, want %+v", i, got[i], want)
			}
		}
	})

	t.Run("latest entries point at the same rows", func(t *testing.T) {
		for messageID, want := range map[int64]int64{1: 7, 2: 4, 3: 2} {
			if latest := latestID(t, messageID); latest != want {
				t.Errorf("message %d latest_observation_id = %d, want %d", messageID, latest, want)
			}
		}
	})

	t.Run("sequence starts above existing results", func(t *testing.T) {
		var last int64
		if err := db.Reader.QueryRow("SELECT last_seq FROM processing_counter").Scan(&last); err != nil || last != 2 {
			t.Fatalf("counter = %d, %v", last, err)
		}
	})
	t.Run("processing state is unchanged", func(t *testing.T) {
		for id, m := range messages {
			var firstArchived, listDate int64
			var state string
			var processedSeq sql.NullInt64
			err := db.Reader.QueryRow(
				"SELECT first_archived_at, list_date, processing_state, processed_seq FROM message WHERE id = ?", id).
				Scan(&firstArchived, &listDate, &state, &processedSeq)
			if err != nil {
				t.Fatal(err)
			}
			wantSeq := sql.NullInt64{}
			if m.processedSeq != nil {
				wantSeq = sql.NullInt64{Int64: *m.processedSeq, Valid: true}
			}
			if firstArchived != m.firstArchived || listDate != m.listDate || state != m.state || processedSeq != wantSeq {
				t.Errorf("message %d: %d, %d, %s, %v; want %d, %d, %s, %v",
					id, firstArchived, listDate, state, processedSeq, m.firstArchived, m.listDate, m.state, wantSeq)
			}
		}
	})

	t.Run("the list holds every message in list date order", func(t *testing.T) {
		page, err := archive.List(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		want := []Message{
			{ID: 1, ContentHash: testutil.SHA256Hex(messages[1].body), Size: int64(len(messages[1].body)), ObservationCount: 4,
				Latest: entries[5].want(), Processing: Processed},
			{ID: 2, ContentHash: testutil.SHA256Hex(messages[2].body), Size: int64(len(messages[2].body)), ObservationCount: 1,
				Latest: entries[3].want(), Processing: ProcessedWithProblems},
			{ID: 3, ContentHash: testutil.SHA256Hex(messages[3].body), Size: int64(len(messages[3].body)), ObservationCount: 1,
				Latest: entries[1].want(), Processing: NotProcessed},
		}
		if page.Total != 3 || len(page.Items) != len(want) {
			t.Fatalf("page = %+v, want 3 items and a total of 3", page)
		}
		for i := range want {
			got := page.Items[i]
			if !equalMessages(got, want[i]) || got.Processing != want[i].Processing {
				t.Errorf("item %d = %+v, want %+v", i, got, want[i])
			}
			wantSubject := messages[want[i].ID].subject
			if (got.Summary == nil) != (wantSubject == "") ||
				(got.Summary != nil && (got.Summary.Subject == nil || *got.Summary.Subject != wantSubject)) {
				t.Errorf("item %d summary = %+v, want the subject %q", i, got.Summary, wantSubject)
			}
		}
	})

	t.Run("history keeps every entry", func(t *testing.T) {
		for messageID := range messages {
			history, err := archive.History(ctx, messageID)
			if err != nil {
				t.Fatal(err)
			}
			var want []Entry
			for i := len(entries) - 1; i >= 0; i-- {
				if entries[i].messageID == messageID {
					want = append(want, entries[i].want())
				}
			}
			if len(history.Entries) != len(want) {
				t.Fatalf("message %d has %d entries, want %d", messageID, len(history.Entries), len(want))
			}
			for i := range want {
				if !sameEntry(history.Entries[i], want[i]) {
					t.Errorf("message %d entry %d = %+v, want %+v", messageID, i, history.Entries[i], want[i])
				}
			}
		}
	})

	t.Run("the indexes", func(t *testing.T) {
		type index struct {
			unique, partial bool
			columns         string
		}
		want := map[string]index{
			"source_observation_by_message":           {false, false, "message_id, id"},
			"source_observation_once_per_folder":      {true, true, "imap_folder_id, message_id"},
			"source_observation_by_source":            {false, true, "imap_source_id, message_id"},
			"source_observation_once_per_label":       {true, true, "source_label, message_id"},
			"source_observation_once_per_smtp_source": {true, true, "smtp_source_id, message_id"},
		}
		got := map[string]index{}
		rows, err := db.Reader.Query(`SELECT l.name, l."unique", l.partial, group_concat(i.name, ', ')
			FROM pragma_index_list('source_observation') l, pragma_index_info(l.name) i
			GROUP BY l.name`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			var found index
			if err := rows.Scan(&name, &found.unique, &found.partial, &found.columns); err != nil {
				t.Fatal(err)
			}
			got[name] = found
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(got, want) {
			t.Errorf("indexes = %+v, want %+v", got, want)
		}
	})

	t.Run("references hold", func(t *testing.T) {
		rows, err := db.Reader.Query("PRAGMA foreign_key_check")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		if rows.Next() {
			t.Error("foreign_key_check found a broken reference")
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}

		_, err = db.Writer.Exec(`INSERT INTO source_observation (message_id, source_type, observed_at, account_email)
			VALUES (999, 'manual_import', 1, 'admin@example.test')`)
		if err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
			t.Errorf("an entry for message 999 gave %v, want a foreign key error", err)
		}
		// message's reference must name the rebuilt table.
		_, err = db.Writer.Exec("UPDATE message SET latest_observation_id = 999 WHERE id = 1")
		if err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
			t.Errorf("a latest entry that doesn't exist gave %v, want a foreign key error", err)
		}
	})

	t.Run("an archive import adds its entry", func(t *testing.T) {
		meta := ArchiveImportMeta{SourceLabel: mailArchiva, ArchiveName: exportName, EntryPath: "ab/cd/1234.eml"}
		result, err := archive.StoreArchiveEntry(ctx, bytes.NewReader(messages[1].body), meta)
		if err != nil {
			t.Fatal(err)
		}
		want := ArchiveImportEntry{ObservedAt: testNow, SourceLabel: mailArchiva, ArchiveName: exportName, EntryPath: "ab/cd/1234.eml"}
		stored, ok := result.(Stored)
		if !ok || stored.Outcome != AlreadyArchived || stored.Message.ID != 1 ||
			stored.Message.ObservationCount != 5 || !sameEntry(stored.Message.Latest, want) {
			t.Fatalf("result = %#v, want Stored with AlreadyArchived for message 1, five entries, the latest the archive's", result)
		}
		if latest := latestID(t, 1); latest <= 7 {
			t.Errorf("latest_observation_id = %d, want a new entry above 7", latest)
		}

		again, err := archive.StoreArchiveEntry(ctx, bytes.NewReader(messages[1].body), meta)
		if err != nil {
			t.Fatal(err)
		}
		if stored, ok := again.(Stored); !ok || stored.Message.ObservationCount != 5 {
			t.Errorf("storing again = %#v, want Stored with five entries", again)
		}
	})
}

// upgradeCatalog runs the migrations in files on a hand-written catalog, sets
// user_version, and then runs statements, for rows that only this version
// holds.
func upgradeCatalog(t *testing.T, dataDir string, files []string, version int, statements ...string) {
	t.Helper()
	raw, err := sql.Open("sqlite", filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var queries []string
	for _, file := range files {
		schema, err := os.ReadFile(filepath.Join("..", "sqlitedb", "migrations", file))
		if err != nil {
			t.Fatal(err)
		}
		queries = append(queries, string(schema))
	}
	queries = append(queries, fmt.Sprintf("PRAGMA user_version = %d", version))
	for _, query := range append(queries, statements...) {
		if _, err := raw.Exec(query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
}

// buildVersion5Catalog writes a catalog at user_version 5, with a message for
// each reason to read one again after the upgrade and each reason not to.
func buildVersion5Catalog(t *testing.T, dataDir string) {
	t.Helper()
	seq := func(n int64) *int64 { return &n }
	received := int64(500)
	messages := map[int64]version3Message{
		// Has every type of entry. Its search update from an earlier recheck
		// still waits.
		1: {body: []byte("Subject: Invoice\r\n\r\nInvoice\r\n"), hasAttachments: true,
			firstArchived: 1_000, listDate: 10_000, state: "processed", processedSeq: seq(1), subject: "Invoice"},
		// Only collected, but its earlier recheck still waits.
		2: {body: []byte("Subject: Notes\r\n\r\nNotes\r\n"), hasAttachments: true,
			firstArchived: 4_000, listDate: 8_000, state: "processed_with_problems", processedSeq: seq(2), subject: "Notes"},
		// Not processed yet. Message 4, added below, couldn't be read.
		3: {body: []byte("Subject: Report\r\n\r\nReport\r\n"),
			firstArchived: 2_000, listDate: 2_000, state: "not_processed"},
		// Has no attachment.
		5: {body: []byte("Subject: Lunch\r\n\r\nLunch\r\n"),
			firstArchived: 10_000, listDate: 7_000, state: "processed", processedSeq: seq(4), subject: "Lunch"},
		// Only collected.
		6: {body: []byte("Subject: Offer\r\n\r\nOffer\r\n"), hasAttachments: true,
			firstArchived: 11_000, listDate: 6_000, state: "processed", processedSeq: seq(5), subject: "Offer"},
		// Only imported from an archive file, below.
		7: {body: []byte("Subject: Plan\r\n\r\nPlan\r\n"), hasAttachments: true,
			firstArchived: 12_000, listDate: 5_000, state: "processed", processedSeq: seq(6), subject: "Plan"},
		// Only imported in the browser.
		8: {body: []byte("Subject: Quote\r\n\r\nQuote\r\n"), hasAttachments: true,
			firstArchived: 13_000, listDate: 4_000, state: "processed", processedSeq: seq(7), subject: "Quote"},
		// Imported, and its earlier recheck still waits.
		9: {body: []byte("Subject: Order\r\n\r\nOrder\r\n"), hasAttachments: true,
			firstArchived: 15_000, listDate: 3_000, state: "processed_with_problems", processedSeq: seq(8), subject: "Order"},
	}
	buildVersion3Catalog(t, dataDir, messages, []version2Entry{
		{id: 1, messageID: 1, observedAt: 1_000, accountEmail: "admin@example.test", fileName: name("invoice.eml")},
		{id: 2, messageID: 3, observedAt: 2_000, accountEmail: "admin@example.test"},
		{id: 3, messageID: 1, observedAt: 3_000, sourceID: 1, folderID: 1, receivedAt: &received},
		{id: 4, messageID: 2, observedAt: 4_000, sourceID: 1, folderID: 1},
		{id: 5, messageID: 5, observedAt: 10_000, accountEmail: "admin@example.test"},
		{id: 6, messageID: 6, observedAt: 11_000, sourceID: 1, folderID: 1},
		{id: 7, messageID: 8, observedAt: 13_000, accountEmail: "admin@example.test"},
		{id: 11, messageID: 9, observedAt: 15_000, accountEmail: "admin@example.test"},
	})
	upgradeCatalog(t, dataDir, []string{"0004_archive_import.sql", "0005_mime_recheck.sql"}, 5,
		`INSERT INTO message (id, content_hash, size, first_archived_at, list_date, processing_state, processed_seq)
			VALUES (4, '`+strings.Repeat("4", 64)+`', 9, 9000, 9000, 'unreadable', 3)`,
		"INSERT INTO message_problem (message_id, position, kind) VALUES (4, '', 'took_too_long')",
		`INSERT INTO source_observation (id, message_id, source_type, observed_at, account_email)
			VALUES (8, 4, 'manual_import', 9000, 'admin@example.test')`,
		`INSERT INTO source_observation (id, message_id, source_type, observed_at, source_label, archive_name, entry_path)
			VALUES (9, 1, 'archive_import', 14000, 'MailArchiva', 'export.zip', 'ab/cd/1234.eml'),
			       (10, 7, 'archive_import', 12000, 'MailArchiva', 'export.zip', 'ab/cd/5678.eml')`,
		"UPDATE message SET latest_observation_id = 8 WHERE id = 4",
		"UPDATE message SET latest_observation_id = 9 WHERE id = 1",
		"UPDATE message SET latest_observation_id = 10 WHERE id = 7",
		"INSERT INTO account VALUES (1, 'admin@example.test', 'unused', 0)",
		"INSERT INTO mime_recheck (message_id, stage) VALUES (1, 'index'), (2, 'parse'), (9, 'parse')",
	)
}

// tableRows reads every table of a catalog as sorted text rows.
func tableRows(t *testing.T, db *sql.DB) map[string][]string {
	t.Helper()
	found := map[string][]string{}
	for _, table := range textRows(t, db, "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'") {
		found[table] = textRows(t, db, "SELECT * FROM "+table)
		slices.Sort(found[table])
	}
	return found
}

// textRows returns each row of a query as its values joined by "|".
func textRows(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	found := []string{}
	for rows.Next() {
		values := make([]any, len(columns))
		targets := make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := rows.Scan(targets...); err != nil {
			t.Fatal(err)
		}
		texts := make([]string, len(columns))
		for i, value := range values {
			texts[i] = fmt.Sprint(value)
		}
		found = append(found, strings.Join(texts, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return found
}

// assertJournalUpgrade opens the catalog buildVersion5Catalog wrote, or a
// later version of it. Imported messages with an attachment must wait to be
// read again, each once, beside the work an earlier upgrade left. created
// holds the rows of tables that migrations before 0007 still have to create.
// Nothing else may change.
func assertJournalUpgrade(t *testing.T, dataDir string, created map[string][]string) {
	t.Helper()
	path := filepath.Join(dataDir, "catalog.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	want := tableRows(t, raw)
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	maps.Copy(want, created)
	delete(want, "mime_recheck")
	want["reread"] = []string{"1", "2", "7", "8", "9"}
	want["index_update"] = []string{"1|1"}
	want["imap_journal_source"] = []string{}
	// Every earlier result describes the message as received.
	for i := range want["message_summary"] {
		want["message_summary"][i] += "|0"
	}
	withIntake(want)
	withProviderSignIn(want)
	withAccessLog(want)
	withOAuthSignIn(want)
	withDownloadLimit(want)
	assertUpgraded(t, dataDir, want)
}

// withIntake adds to want what migration 0008 does to every catalog: the
// tables for SMTP sources, empty, and an entry's two new columns.
func withIntake(want map[string][]string) {
	for _, table := range []string{"smtp_source", "smtp_source_network", "smtp_journal_source", "smtp_source_delivery"} {
		want[table] = []string{}
	}
	for i := range want["source_observation"] {
		want["source_observation"][i] += "|<nil>|<nil>"
	}
}

// withProviderSignIn adds to want what migration 0009 does to every catalog:
// no account is disabled, and none has a provider identity.
func withProviderSignIn(want map[string][]string) {
	want["account_link"] = []string{}
	for i := range want["account"] {
		want["account"][i] += "|0"
	}
}

// withAccessLog adds to want what migration 0010 does to every catalog:
// recording is off, and nothing is recorded.
func withAccessLog(want map[string][]string) {
	want["access_log_state"] = []string{"1|0"}
	want["access_record"] = []string{}
	want["access_record_message"] = []string{}
}

// withOAuthSignIn adds to want what migration 0011 does to every catalog:
// each source goes on signing in with its password, and no OAuth client is
// saved.
func withOAuthSignIn(want map[string][]string) {
	want["oauth_client"] = []string{}
	for i := range want["imap_source"] {
		want["imap_source"][i] += "|password|<nil>"
	}
}

// withDownloadLimit adds to want what migration 0012 does to every catalog: no
// download is counted, and no source waits for its next day.
func withDownloadLimit(want map[string][]string) {
	want["imap_download"] = []string{}
	for i := range want["imap_source"] {
		want["imap_source"][i] += "|<nil>"
	}
}

// assertUpgraded opens an earlier catalog and checks the rows of every table.
func assertUpgraded(t *testing.T, dataDir string, want map[string][]string) {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatalf("sqlitedb.Open on an earlier catalog: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	got := tableRows(t, db.Reader)
	for table := range want {
		if !slices.Equal(got[table], want[table]) {
			t.Errorf("%s holds %q, want %q", table, got[table], want[table])
		}
		delete(got, table)
	}
	if len(got) != 0 {
		t.Errorf("the catalog has further tables %v", got)
	}
}

// Release 2026.12.2 has a version 5 catalog.
func TestMigrateVersion5Catalog(t *testing.T) {
	dataDir := t.TempDir()
	buildVersion5Catalog(t, dataDir)
	assertJournalUpgrade(t, dataDir, map[string][]string{
		"processing_counter": {"1|8"}, "problem_operation": {}, "problem_item": {},
	})
}

func TestMigrateVersion6Catalog(t *testing.T) {
	dataDir := t.TempDir()
	buildVersion5Catalog(t, dataDir)
	upgradeCatalog(t, dataDir, []string{"0006_problem_operations.sql"}, 6,
		"INSERT INTO problem_operation VALUES ('finished-retry-key-01', 1, 10000, 'retry')",
		"INSERT INTO problem_item (operation_id, message_id, stage, outcome) VALUES ('finished-retry-key-01', 2, 'done', 'remaining')",
	)
	assertJournalUpgrade(t, dataDir, nil)
}

// Migration 0008 rebuilds source_observation once more and renames
// journal_source. The catalog holds an entry of each kind, a marked journal
// mailbox, and a removed one.
func TestMigrateVersion7Catalog(t *testing.T) {
	dataDir := t.TempDir()
	buildVersion5Catalog(t, dataDir)
	upgradeCatalog(t, dataDir, []string{"0006_problem_operations.sql", "0007_journal_reports.sql"}, 7,
		"INSERT INTO journal_source (imap_source_id) VALUES (1)",
		`INSERT INTO imap_source (id, name, host, port, security, user_name, user_key, created_at, removed_at)
			VALUES (2, 'Old journal', 'imap.example.test', 993, 'tls', 'journal@example.test', 'journal@example.test', 0, 20000)`,
		"INSERT INTO imap_folder (id, source_id, name, chosen) VALUES (3, 2, 'INBOX', 1)",
		"INSERT INTO journal_source (imap_source_id) VALUES (2)",
		`INSERT INTO source_observation (id, message_id, source_type, observed_at, imap_source_id, imap_folder_id)
			VALUES (12, 6, 'imap_collection', 16000, 2, 3)`,
		"INSERT INTO collected_message_count (imap_source_id, messages) VALUES (2, 1)",
		"UPDATE message SET latest_observation_id = 12 WHERE id = 6",
	)
	raw, err := sql.Open("sqlite", filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	want := tableRows(t, raw)
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(want["journal_source"], []string{"1", "2"}) || len(want["source_observation"]) != 12 {
		t.Fatalf("the version 7 catalog holds %v and %d entries, want two journal mailboxes and 12 entries",
			want["journal_source"], len(want["source_observation"]))
	}
	want["imap_journal_source"] = want["journal_source"]
	delete(want, "journal_source")
	withIntake(want)
	withProviderSignIn(want)
	withAccessLog(want)
	withOAuthSignIn(want)
	withDownloadLimit(want)

	assertUpgraded(t, dataDir, want)
}
