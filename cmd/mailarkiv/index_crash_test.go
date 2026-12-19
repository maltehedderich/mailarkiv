package main

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// crashSetup is how a crash matrix row's data directory gets to the point
// where the faults binary starts.
type crashSetup int

const (
	// unprocessed leaves the three messages for processing.
	unprocessed crashSetup = iota
	// processedOnly has them processed and no index yet.
	processedOnly
	// indexed has them in an active index, and the faults binary starts a
	// rebuild.
	indexed
)

// crashRow is one stop point. before checks the catalog and the index
// directories after the faults binary died, and after checks them once the
// default binary has indexed every message. Both get what before kept.
type crashRow struct {
	point  string
	setup  crashSetup
	before func(t *testing.T, dataDir string, c indexCatalog) (kept any)
	after  func(t *testing.T, dataDir string, server *serverProcess, kept any)
}

// rebuildKept is what a rebuild row remembers from before the restart.
type rebuildKept struct {
	old, building int64
	segments      []indexSegment
}

// assertRebuilding checks that the rebuild runs, the old index is still
// active, and the new one holds every message at its cursor.
func assertRebuilding(t *testing.T, dataDir string, c indexCatalog) any {
	t.Helper()
	active, building := c.withRole(t, "active"), c.withRole(t, "building")
	if !building.rebuildID.Valid || c.outcomes[building.rebuildID.Int64].Valid {
		t.Errorf("building %+v with rebuilds %v, want a running rebuild", building, c.outcomes)
	}
	if building.cursor != c.highest {
		t.Errorf("the rebuild's cursor is %d, want the batch's last, %d", building.cursor, c.highest)
	}
	segments := indexSegments(t, dataDir, building.id)
	if documents(segments) != 3 {
		t.Errorf("the rebuild's index holds %+v, want 3 documents", segments)
	}
	return rebuildKept{old: active.id, building: building.id, segments: segments}
}

// assertRebuildFinished checks that the restarted server finished the
// rebuild without sending what it had again, and removed the old index.
func assertRebuildFinished(t *testing.T, dataDir string, server *serverProcess, kept rebuildKept) {
	t.Helper()
	server.waitForLogLine("rebuild finished")
	c := readIndexCatalog(t, dataDir)
	if active := c.withRole(t, "active"); active.id != kept.building || len(c.generations) != 1 {
		t.Errorf("generations %+v, want only %d, active", c.generations, kept.building)
	}
	for id, outcome := range c.outcomes {
		if outcome.String != "finished" {
			t.Errorf("rebuild %d ended %+v, want finished", id, outcome)
		}
	}
	assertNotSentAgain(t, dataDir, kept.building, kept.segments)
	waitForNoDir(t, indexDir(dataDir, kept.old))
}

// assertNotSentAgain checks that a generation still holds the segments it
// had, with none of their documents deleted, so no batch was sent again.
func assertNotSentAgain(t *testing.T, dataDir string, generation int64, before []indexSegment) {
	t.Helper()
	after := indexSegments(t, dataDir, generation)
	if !slices.EqualFunc(before, after, func(a, b indexSegment) bool {
		return a.ID == b.ID && a.MaxDoc == b.MaxDoc && b.Deletes == nil
	}) {
		t.Errorf("segments went from %+v to %+v, want the same and none deleted", before, after)
	}
}

// waitForNoDir waits for a directory to be removed.
func waitForNoDir(t *testing.T, dir string) {
	t.Helper()
	deadline := time.Now().Add(processTimeout)
	for {
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s still there after %s", dir, processTimeout)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

var crashRows = []crashRow{
	{
		point: "after-processing-commit",
		setup: unprocessed,
		before: func(t *testing.T, dataDir string, c indexCatalog) any {
			if c.processed != 1 {
				t.Errorf("%d messages processed, want 1", c.processed)
			}
			for _, g := range c.generations {
				if g.cursor != 0 {
					t.Errorf("generation %+v, want cursor 0", g)
				}
			}
			return nil
		},
	},
	{
		point: "after-index-send",
		setup: processedOnly,
		before: func(t *testing.T, dataDir string, c indexCatalog) any {
			building := c.withRole(t, "building")
			// The search process died with the server, before it committed.
			if segments := indexSegments(t, dataDir, building.id); building.cursor != 0 || len(segments) != 0 {
				t.Errorf("generation %+v holds %+v, want cursor 0 and nothing committed", building, segments)
			}
			return building.id
		},
		after: func(t *testing.T, dataDir string, _ *serverProcess, kept any) {
			if segments := indexSegments(t, dataDir, kept.(int64)); documents(segments) != 3 {
				t.Errorf("the index holds %+v, want 3 documents", segments)
			}
		},
	},
	{
		point: "after-index-commit",
		setup: processedOnly,
		before: func(t *testing.T, dataDir string, c indexCatalog) any {
			building := c.withRole(t, "building")
			segments := indexSegments(t, dataDir, building.id)
			if building.cursor != 0 || documents(segments) != 3 {
				t.Errorf("generation %+v holds %+v, want cursor 0 and the batch's 3 documents", building, segments)
			}
			return rebuildKept{building: building.id, segments: segments}
		},
		after: func(t *testing.T, dataDir string, _ *serverProcess, kept any) {
			// The batch sent again deleted every document of the first
			// commit, so that segment is gone and 3 documents are left.
			k := kept.(rebuildKept)
			segments := indexSegments(t, dataDir, k.building)
			if documents(segments) != 3 || slices.ContainsFunc(segments, func(s indexSegment) bool { return s.ID == k.segments[0].ID }) {
				t.Errorf("the index holds %+v, want 3 documents and not %s", segments, k.segments[0].ID)
			}
		},
	},
	{
		point: "after-cursor-commit",
		setup: processedOnly,
		before: func(t *testing.T, dataDir string, c indexCatalog) any {
			building := c.withRole(t, "building")
			if building.cursor != 3 || c.highest != 3 {
				t.Errorf("generation %+v with highest %d, want cursor 3", building, c.highest)
			}
			return rebuildKept{building: building.id, segments: indexSegments(t, dataDir, building.id)}
		},
		after: func(t *testing.T, dataDir string, _ *serverProcess, kept any) {
			k := kept.(rebuildKept)
			assertNotSentAgain(t, dataDir, k.building, k.segments)
		},
	},
	{
		point:  "rebuild-after-cursor-commit",
		setup:  indexed,
		before: assertRebuilding,
		after: func(t *testing.T, dataDir string, server *serverProcess, kept any) {
			assertRebuildFinished(t, dataDir, server, kept.(rebuildKept))
		},
	},
	{
		point:  "before-swap-commit",
		setup:  indexed,
		before: assertRebuilding,
		after: func(t *testing.T, dataDir string, server *serverProcess, kept any) {
			assertRebuildFinished(t, dataDir, server, kept.(rebuildKept))
		},
	},
	{
		point: "after-swap-commit",
		setup: indexed,
		before: func(t *testing.T, dataDir string, c indexCatalog) any {
			active := c.withRole(t, "active")
			if !active.rebuildID.Valid || c.outcomes[active.rebuildID.Int64].String != "finished" || len(c.generations) != 1 {
				t.Errorf("generations %+v with rebuilds %v, want only the rebuild's, active and finished", c.generations, c.outcomes)
			}
			return active.id
		},
		after: func(t *testing.T, dataDir string, _ *serverProcess, kept any) {
			// Startup removed the old index, so only the new one is left.
			entries, err := os.ReadDir(filepath.Join(dataDir, "index"))
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			if want := []string{strconv.FormatInt(kept.(int64), 10)}; !slices.Equal(names, want) {
				t.Errorf("index/ holds %v, want %v", names, want)
			}
		},
	},
}

// A crash at each stop point on the way from processing to a swapped index
// loses no message and indexes none twice.
func TestIndexCrashMatrix(t *testing.T) {
	for _, row := range crashRows {
		t.Run(row.point, func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			createAdmin(t, dataDir)
			words := map[int64]string{}
			contents := [][]byte{indexMail("eintraga"), indexMail("eintragb"), indexMail("eintragc")}
			for i, id := range captureUnprocessed(t, dataDir, contents...) {
				words[id] = []string{"eintraga", "eintragb", "eintragc"}[i]
			}

			switch row.setup {
			case processedOnly:
				processWithoutIndexing(t, dataDir)
			case indexed:
				server := startServer(t, dataDir)
				token := signInOverHTTP(t, server.baseURL, adminAddress)
				server.waitForAllIndexed(token, sharedWord, 3)
				if code := server.stop(syscall.SIGTERM); code != 0 {
					t.Fatalf("exit = %d, want 0:\n%s", code, server.stderr())
				}
			}

			if row.setup == indexed {
				faults := startFaultsWith(t, dataDir, row.point+"=kill", "", nil)
				token := signInOverHTTP(t, faults.baseURL, adminAddress)
				faults.waitForState("available", "up_to_date")
				faults.startRebuild(token)
				faults.waitForKill()
			} else {
				// Processing and indexing start with the server, so the fault
				// can end it before it listens.
				runFaultsUntilKilled(t, dataDir, row.point+"=kill")
			}
			kept := row.before(t, dataDir, readIndexCatalog(t, dataDir))

			server := startServer(t, dataDir)
			token := signInOverHTTP(t, server.baseURL, adminAddress)
			server.waitForAllIndexed(token, sharedWord, 3)
			server.waitForState("available", "up_to_date")
			if row.after != nil {
				row.after(t, dataDir, server, kept)
			}
			server.assertEachFoundOnce(token, words)
		})
	}
}

// deletionItem is a deletion's durable record: its stage, its outcome, and
// whether it still holds the original's hash.
type deletionItem struct {
	stage   string
	outcome sql.NullString
	hashed  bool
}

// deletionRecords reads every deletion item and the audit query's rows from
// a stopped server's catalog.
func deletionRecords(t *testing.T, dataDir string) (items []deletionItem, audit [][3]int64) {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Reader.Query("SELECT stage, outcome, blob IS NOT NULL FROM problem_item ORDER BY message_id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var item deletionItem
		if err := rows.Scan(&item.stage, &item.outcome, &item.hashed); err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	accepted, err := db.Reader.Query(`SELECT o.account_id, o.started_at, i.message_id
FROM problem_operation AS o
JOIN problem_item AS i ON i.operation_id = o.id
WHERE o.action = 'delete'
ORDER BY o.started_at, i.message_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Close()
	for accepted.Next() {
		var row [3]int64
		if err := accepted.Scan(&row[0], &row[1], &row[2]); err != nil {
			t.Fatal(err)
		}
		audit = append(audit, row)
	}
	if err := accepted.Err(); err != nil {
		t.Fatal(err)
	}
	return items, audit
}

// postDeletion sends a deletion and returns its status and body. A lost
// answer gives status 0.
func postDeletion(t *testing.T, baseURL, token, path, body string) (int, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, baseURL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Cookie", "__Host-mailarkiv_session="+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := (&http.Client{Timeout: 10 * time.Second}).Do(request)
	if err != nil {
		return 0, ""
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		return 0, ""
	}
	return response.StatusCode, string(answer)
}

// operationSnapshot reads GET /api/operations/{key}.
func operationSnapshot(t *testing.T, baseURL, token, key string) (int, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, baseURL+"/api/operations/"+key, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Cookie", "__Host-mailarkiv_session="+token)
	response, err := processClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(answer)
}

// deleteCrashStages is the durable stage each stop point leaves behind. No
// point before the last may leave the deletion done.
var deleteCrashStages = []struct {
	point string
	// stage is "" when nothing was accepted.
	stage string
	// unlinked means the original is already gone.
	unlinked bool
}{
	{"delete-before-commit", "", false},
	{"delete-after-commit", "remove", false},
	{"delete-after-index-commit", "remove", false},
	{"delete-after-index-ack", "unlink", false},
	{"delete-after-unlink", "unlink", true},
	{"delete-after-sync", "unlink", true},
	{"delete-after-done", "done", true},
}

// A crash at each durable step of a deletion, from the message sheet or from
// Processing problems, leaves the message whole or one deletion that the
// restarted server finishes. Nothing reports the deletion done early, the
// request key finds and replays it, and one audit row remains.
func TestDeleteCrashMatrix(t *testing.T) {
	broken, err := os.ReadFile("../../internal/mailparse/testdata/malformed/broken-base64.eml")
	if err != nil {
		t.Fatal(err)
	}
	entries := []struct {
		name    string
		path    func(id int64) string
		request func(key string, id int64) string
	}{
		{"sheet", func(id int64) string { return fmt.Sprintf("/api/messages/%d/delete", id) },
			func(key string, _ int64) string { return fmt.Sprintf(`{"request_id":%q}`, key) }},
		{"problems", func(int64) string { return "/api/processing-problems/delete" },
			func(key string, id int64) string { return fmt.Sprintf(`{"request_id":%q,"message_ids":[%d]}`, key, id) }},
	}
	for _, entry := range entries {
		for _, row := range deleteCrashStages {
			t.Run(entry.name+"/"+row.point, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				createAdmin(t, dir)
				keep := indexMail("behalten")
				ids := captureUnprocessed(t, dir, keep, broken)
				target := ids[1]
				key := "crash-deletion-key-" + entry.name
				faults := startFaultsWith(t, dir, row.point+"=kill", "", nil)
				token := signInOverHTTP(t, faults.baseURL, adminAddress)
				faults.waitForAllIndexed(token, "Bericht", 1)
				sent := time.Now().UnixMilli()
				// The fault ends the process before or after the answer.
				if status, body := postDeletion(t, faults.baseURL, token, entry.path(target), entry.request(key, target)); status != 0 && status != http.StatusAccepted {
					t.Fatalf("the deletion = %d %s", status, body)
				}
				faults.waitForKill()
				killed := time.Now().UnixMilli()

				path := blobPath(dir, contentHash(broken))
				items, _ := deletionRecords(t, dir)
				_, statErr := os.Stat(path)
				switch {
				case row.stage == "" && len(items) != 0:
					t.Fatalf("after the crash the catalog holds %+v, want nothing accepted", items)
				case row.stage != "" && (len(items) != 1 || items[0].stage != row.stage):
					t.Fatalf("after the crash the catalog holds %+v, want one item at %s", items, row.stage)
				case row.stage != "" && row.stage != "done" && (items[0].outcome.Valid || !items[0].hashed):
					t.Errorf("the pending item is %+v, want no outcome and its hash", items[0])
				case row.unlinked != errors.Is(statErr, fs.ErrNotExist):
					t.Errorf("after the crash at %s the original: %v", row.point, statErr)
				}

				server := startServer(t, dir)
				token = signInOverHTTP(t, server.baseURL, adminAddress)
				want := 0
				if row.stage == "" {
					want = 1
				}
				server.waitForAllIndexed(token, "Bericht", want)
				server.waitForAllIndexed(token, "behalten", 1)
				if data, err := os.ReadFile(blobPath(dir, contentHash(keep))); err != nil || !bytes.Equal(keep, data) {
					t.Fatalf("unrelated original changed: %v", err)
				}
				if row.stage == "" {
					if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, broken) {
						t.Fatalf("uncommitted deletion: %v", err)
					}
					status, body := operationSnapshot(t, server.baseURL, token, key)
					if status != http.StatusNotFound || !strings.Contains(body, `"unknown_operation"`) {
						t.Errorf("the key after an uncommitted deletion = %d %s, want 404 unknown_operation", status, body)
					}
					return
				}
				done := fmt.Sprintf(`{"id":%q,"action":"delete","total":1,"done":1,"remaining":0,"original":0,"worker":0,"removed_ids":[%d]}`, key, target)
				deadline := time.Now().Add(processTimeout)
				for {
					status, body := operationSnapshot(t, server.baseURL, token, key)
					if status == http.StatusOK && body == done {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("the operation = %d %s, want %s", status, body, done)
					}
					time.Sleep(20 * time.Millisecond)
				}
				if status, body := postDeletion(t, server.baseURL, token, entry.path(target), entry.request(key, target)); status != http.StatusAccepted || body != done {
					t.Errorf("a replay of the key = %d %s, want 202 %s", status, body, done)
				}
				waitForNoDir(t, path)
				if code := server.stop(syscall.SIGTERM); code != 0 {
					t.Fatalf("exit = %d, want 0:\n%s", code, server.stderr())
				}
				items, audit := deletionRecords(t, dir)
				if len(items) != 1 || items[0] != (deletionItem{stage: "done", outcome: sql.NullString{String: "deleted", Valid: true}}) {
					t.Errorf("the finished items are %+v, want one done, deleted, without a hash", items)
				}
				// The first account is 1, and the acceptance time falls
				// between sending and the crash, in Unix milliseconds.
				if len(audit) != 1 || audit[0][0] != 1 || audit[0][1] < sent || audit[0][1] > killed || audit[0][2] != target {
					t.Errorf("the audit rows are %v, want one for account 1, accepted from %d to %d, and message %d", audit, sent, killed, target)
				}
			})
		}
	}
}
