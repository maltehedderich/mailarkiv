package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// sharedWord is in the body of every indexMail message.
const sharedWord = "stichwort"

// indexMail is a small synthetic message holding sharedWord and its own word.
// No word is a prefix of another.
func indexMail(word string) []byte {
	return []byte("From: absender@example.test\r\nTo: admin@example.test\r\nSubject: Notiz " + word +
		"\r\nDate: Fri, 06 Nov 2026 10:00:00 +0100\r\n\r\nStichwort und " + word + ".\r\n")
}

// captureUnprocessed stores contents as imports by adminAddress through the
// archive, while no server runs, so processing hasn't read them. It returns
// their IDs.
func captureUnprocessed(t *testing.T, dataDir string, contents ...[]byte) []int64 {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	originals, err := archive.Open(dataDir, db, opstatus.New(logger, time.Now), logger, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, content := range contents {
		result, err := originals.Import(context.Background(), bytes.NewReader(content), archive.ImportMeta{AccountEmail: adminAddress})
		stored, ok := result.(archive.Stored)
		if err != nil || !ok {
			t.Fatalf("capture gave %+v, %v; want stored", result, err)
		}
		ids = append(ids, stored.Message.ID)
	}
	return ids
}

// processWithoutIndexing lets a server without its search program process
// every message, then stops it.
func processWithoutIndexing(t *testing.T, dataDir string) {
	t.Helper()
	server := startServerWith(t, serverOpts{dataDir: dataDir, withoutSearch: true})
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	deadline := time.Now().Add(processTimeout)
	for {
		items, _ := server.messages(token)
		if !slices.ContainsFunc(items, func(m listedMessage) bool { return m.Processing == "not_processed" }) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("messages still not processed after %s: %+v", processTimeout, items)
		}
		time.Sleep(20 * time.Millisecond)
	}
	stopServer(t, server)
}

// catalogGeneration is a search_generation row.
type catalogGeneration struct {
	id        int64
	role      string
	cursor    int64
	rebuildID sql.NullInt64
}

// indexCatalog is what the catalog says about processing and the indexes.
type indexCatalog struct {
	processed   int
	highest     int64
	generations []catalogGeneration
	// outcomes holds each rebuild's outcome by ID. Invalid means running.
	outcomes map[int64]sql.NullString
}

func readIndexCatalog(t *testing.T, dataDir string) indexCatalog {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(dataDir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := indexCatalog{outcomes: map[int64]sql.NullString{}}
	if err := db.Reader.QueryRow(
		"SELECT count(processed_seq), coalesce(max(processed_seq), 0) FROM message").Scan(&c.processed, &c.highest); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Reader.Query("SELECT id, role, cursor, rebuild_id FROM search_generation ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var g catalogGeneration
		if err := rows.Scan(&g.id, &g.role, &g.cursor, &g.rebuildID); err != nil {
			t.Fatal(err)
		}
		c.generations = append(c.generations, g)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rebuilds, err := db.Reader.Query("SELECT id, outcome FROM search_rebuild")
	if err != nil {
		t.Fatal(err)
	}
	defer rebuilds.Close()
	for rebuilds.Next() {
		var id int64
		var outcome sql.NullString
		if err := rebuilds.Scan(&id, &outcome); err != nil {
			t.Fatal(err)
		}
		c.outcomes[id] = outcome
	}
	if err := rebuilds.Err(); err != nil {
		t.Fatal(err)
	}
	return c
}

// withRole is the generation with role, or fails the test.
func (c indexCatalog) withRole(t *testing.T, role string) catalogGeneration {
	t.Helper()
	for _, g := range c.generations {
		if g.role == role {
			return g
		}
	}
	t.Fatalf("no %s generation in %+v", role, c.generations)
	return catalogGeneration{}
}

// indexSegment is a segment in an index's meta.json.
type indexSegment struct {
	ID      string `json:"segment_id"`
	MaxDoc  int    `json:"max_doc"`
	Deletes *struct {
		Count int `json:"num_deleted_docs"`
	} `json:"deletes"`
}

// indexDir is the directory of one generation's index.
func indexDir(dataDir string, generation int64) string {
	return filepath.Join(dataDir, "index", strconv.FormatInt(generation, 10))
}

// indexSegments reads the committed segments of a generation's index.
func indexSegments(t *testing.T, dataDir string, generation int64) []indexSegment {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(indexDir(dataDir, generation), "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		Segments []indexSegment `json:"segments"`
	}
	if err := json.Unmarshal(content, &meta); err != nil {
		t.Fatalf("meta.json isn't JSON: %v", err)
	}
	return meta.Segments
}

// documents counts the live documents in segments.
func documents(segments []indexSegment) int {
	n := 0
	for _, s := range segments {
		n += s.MaxDoc
		if s.Deletes != nil {
			n -= s.Deletes.Count
		}
	}
	return n
}

// waitForCommit waits until a generation's index holds a committed segment.
func waitForCommit(t *testing.T, dataDir string, generation int64) {
	t.Helper()
	deadline := time.Now().Add(processTimeout)
	for {
		content, err := os.ReadFile(filepath.Join(indexDir(dataDir, generation), "meta.json"))
		var meta struct {
			Segments []json.RawMessage `json:"segments"`
		}
		if err == nil && json.Unmarshal(content, &meta) == nil && len(meta.Segments) > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("index %d committed nothing within %s", generation, processTimeout)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// startRebuild asks for a rebuild, and fails unless the server accepts it or
// dies before it answers.
func (p *serverProcess) startRebuild(token string) {
	p.t.Helper()
	request, err := http.NewRequest(http.MethodPost, p.baseURL+"/api/search/rebuild", nil)
	if err != nil {
		p.t.Fatal(err)
	}
	request.Header.Set("Cookie", "__Host-mailarkiv_session="+token)
	response, err := (&http.Client{Timeout: 10 * time.Second}).Do(request)
	if err != nil {
		return
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusAccepted {
		p.t.Fatalf("POST /api/search/rebuild = %d %s, want 202", response.StatusCode, body)
	}
}

// killSearchProcess sends SIGKILL to the search process and returns when.
func (p *serverProcess) killSearchProcess() time.Time {
	p.t.Helper()
	if err := syscall.Kill(p.searchProcess(), syscall.SIGKILL); err != nil {
		p.t.Fatal(err)
	}
	return time.Now()
}

// searchedRow is the part of a search result row these tests check.
type searchedRow struct {
	ID     int64 `json:"id"`
	Sender *struct {
		Name    *string `json:"name"`
		Address *string `json:"address"`
	} `json:"sender"`
	Subject *string `json:"subject"`
}

type searchAnswer struct {
	Items []searchedRow `json:"items"`
	Total int           `json:"total"`
}

// search sends a words-only search, the way the interface does.
func (p *serverProcess) search(token, words string) (*http.Response, string) {
	p.t.Helper()
	body := fmt.Sprintf(`{"words":%q,"from":"","to":"","subject":"","attachment":"",`+
		`"list_date_from":null,"list_date_before":null,"has_attachments":false,"page":1}`, words)
	return p.request(http.MethodPost, "/api/search", body, token)
}

// waitForSearch searches every 50 ms until the answer finds something, and
// fails the test after 60 s. Until the search process has started, searches
// answer 503.
func (p *serverProcess) waitForSearch(token, words string) searchAnswer {
	p.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		response, body := p.search(token, words)
		var answer searchAnswer
		if response.StatusCode == http.StatusOK {
			if err := json.Unmarshal([]byte(body), &answer); err != nil {
				p.t.Fatalf("the search answer isn't JSON: %q: %v", body, err)
			}
			if answer.Total > 0 {
				return answer
			}
		} else if response.StatusCode != http.StatusServiceUnavailable {
			p.t.Fatalf("search = %d %s, want 200 or, while the search process starts, 503", response.StatusCode, body)
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("search found nothing within 60 s; last answer %d %s", response.StatusCode, body)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitForAllIndexed searches every 50 ms until words find count messages
// and none is left out, so every message is processed and the index's cursor
// is saved past them. It fails the test after 60 s.
func (p *serverProcess) waitForAllIndexed(token, words string, count int) {
	p.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		response, body := p.search(token, words)
		var answer struct {
			Total       int `json:"total"`
			NotIncluded int `json:"not_included"`
		}
		if response.StatusCode == http.StatusOK && json.Unmarshal([]byte(body), &answer) == nil &&
			answer.Total == count && answer.NotIncluded == 0 {
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("search didn't find all %d messages within 60 s; last answer %d %s", count, response.StatusCode, body)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// searchIDs runs a search that must answer, and returns the IDs it found
// and how many messages it left out.
func (p *serverProcess) searchIDs(token, words string) (ids []int64, notIncluded int) {
	p.t.Helper()
	response, body := p.search(token, words)
	if response.StatusCode != http.StatusOK {
		p.t.Fatalf("search = %d %s, want 200", response.StatusCode, body)
	}
	var answer struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
		NotIncluded int `json:"not_included"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		p.t.Fatalf("the search answer isn't JSON: %q: %v", body, err)
	}
	for _, item := range answer.Items {
		ids = append(ids, item.ID)
	}
	slices.Sort(ids)
	return ids, answer.NotIncluded
}

// assertEachFoundOnce checks that words finds each message in ids once,
// and that each message's own word finds it alone.
func (p *serverProcess) assertEachFoundOnce(token string, words map[int64]string) {
	p.t.Helper()
	var all []int64
	for id, word := range words {
		all = append(all, id)
		if found, _ := p.searchIDs(token, word); !slices.Equal(found, []int64{id}) {
			p.t.Errorf("%s found %v, want message %d once", word, found, id)
		}
	}
	slices.Sort(all)
	if found, _ := p.searchIDs(token, sharedWord); !slices.Equal(found, all) {
		p.t.Errorf("%s found %v, want %v", sharedWord, found, all)
	}
}

func assertFoundOnce(t *testing.T, answer searchAnswer, id int64) {
	t.Helper()
	if answer.Total != 1 || len(answer.Items) != 1 || answer.Items[0].ID != id {
		t.Fatalf("search found %+v with total %d, want message %d once", answer.Items, answer.Total, id)
	}
	row := answer.Items[0]
	if row.Sender == nil || row.Sender.Name == nil || *row.Sender.Name != "Bernd Weber" ||
		row.Sender.Address == nil || *row.Sender.Address != "bernd@example.test" ||
		row.Subject == nil || *row.Subject != "Bericht" {
		t.Errorf("row %+v, want Bernd Weber <bernd@example.test> with subject Bericht", row)
	}
}

// A message is found by a word from its body, with the sender and subject
// processing read, and again after a restart.
func TestSearchFirstMessage(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	// Its body says "Der <b>Quartals</b>bericht", so the word is split by
	// markup.
	id := server.importMail(token, plainFixture(t, "html-only.eml"))

	assertFoundOnce(t, server.waitForSearch(token, "quartals"), id)
	stopServer(t, server)

	next := startServer(t, dataDir)
	assertFoundOnce(t, next.waitForSearch(token, "quartals"), id)
	if strings.Contains(strings.ToLower(next.stderr()+server.stderr()), "quartals") {
		t.Error("the log holds the search word")
	}
}

// Without mailarkiv-search beside it, the server still captures, lists, and
// downloads. Searches answer 503.
func TestServeWithoutSearchProgram(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServerWith(t, serverOpts{dataDir: dataDir, withoutSearch: true})
	token := signInOverHTTP(t, server.baseURL, adminAddress)

	content := plainFixture(t, "html-only.eml")
	id := server.importMail(token, content)
	server.assertListedOnce(token, content, 1)
	response, original := server.request(http.MethodGet, "/api/messages/"+strconv.FormatInt(id, 10)+"/original", "", token)
	if response.StatusCode != http.StatusOK || original != string(content) {
		t.Errorf("download = %d with %d bytes, want 200 with the %d imported bytes", response.StatusCode, len(original), len(content))
	}

	response, body := server.search(token, "quartals")
	var answer struct {
		Error string `json:"error"`
		Cause string `json:"cause"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil || response.StatusCode != http.StatusServiceUnavailable ||
		answer.Error != "search_unavailable" || answer.Cause != "search_process_did_not_start" {
		t.Errorf("search = %d %s, want 503 search_unavailable for search_process_did_not_start", response.StatusCode, body)
	}
}

// A new message is searchable within 60 s of its import, with nothing else
// waiting, in each of 10 trials.
func TestSearchableWithin60s(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	server.waitForAllIndexed(token, "pruefwort", 0)

	for trial := range 10 {
		// Each word is a prefix of no other.
		word := "pruefwort" + string(rune('a'+trial))
		message := fmt.Sprintf("From: versuch@example.test\r\nSubject: Versuch %d\r\n"+
			"Date: Fri, 06 Nov 2026 10:00:00 +0100\r\n\r\nDas Merkwort ist %s.\r\n", trial, word)
		id := server.importMail(token, []byte(message))
		started := time.Now()
		answer := server.waitForSearch(token, word)
		if answer.Total != 1 || answer.Items[0].ID != id {
			t.Fatalf("trial %d found %+v, want message %d", trial, answer.Items, id)
		}
		t.Logf("trial %d: found after %s", trial, time.Since(started).Round(time.Millisecond))
	}
}

// searchBackWithin is how soon after a kill search must answer again.
const searchBackWithin = 70 * time.Second

// waitForSearchBack searches every 200 ms until search answers 200, and fails
// once searchBackWithin has passed since killed.
func (p *serverProcess) waitForSearchBack(token string, killed time.Time) {
	p.t.Helper()
	for {
		response, _ := p.search(token, sharedWord)
		if response.StatusCode == http.StatusOK {
			p.t.Logf("search answered again %s after the kill", time.Since(killed).Round(time.Millisecond))
			return
		}
		if time.Since(killed) > searchBackWithin {
			p.t.Fatalf("search didn't answer within %s of the kill:\n%s", searchBackWithin, p.stderr())
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// waitForStopLogged waits for the failure line of a search process stop.
func (p *serverProcess) waitForStopLogged() time.Time {
	p.t.Helper()
	deadline := time.Now().Add(processTimeout)
	for {
		for _, entry := range p.logLines("search failure") {
			if entry["category"] == "search_process_stopped" {
				return time.Now()
			}
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("no search_process_stopped line within %s:\n%s", processTimeout, p.stderr())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// idOf finds the listed message with content's hash.
func (p *serverProcess) idOf(token string, content []byte) int64 {
	p.t.Helper()
	items, _ := p.messages(token)
	want := testutil.SHA256Hex(content)
	for _, item := range items {
		if item.ContentHash == want {
			return item.ID
		}
	}
	p.t.Fatalf("no listed message has hash %s: %+v", want, items)
	return 0
}

// searchKill is one way the search process dies.
type searchKill struct {
	name string
	// searchFaults goes to the first search process the server starts.
	searchFaults string
	// indexedFirst has the first message indexed before the faults binary
	// starts, so the faults binary can start a rebuild at once.
	indexedFirst bool
	// kill ends the search process once the first message is captured, and
	// returns when it ended.
	kill func(t *testing.T, server *serverProcess, token, dataDir string) time.Time
}

var searchKills = []searchKill{
	{
		name:         "after-commit=exit",
		searchFaults: "after-commit=exit",
		kill: func(t *testing.T, server *serverProcess, token, dataDir string) time.Time {
			return server.waitForStopLogged()
		},
	},
	{
		name:         "during-search=exit",
		searchFaults: "during-search=exit",
		kill: func(t *testing.T, server *serverProcess, token, dataDir string) time.Time {
			server.waitForState("available", "up_to_date")
			response, body := server.search(token, sharedWord)
			var answer struct {
				Error string `json:"error"`
				Cause string `json:"cause"`
			}
			if err := json.Unmarshal([]byte(body), &answer); err != nil || response.StatusCode != http.StatusServiceUnavailable ||
				answer.Error != "search_unavailable" || answer.Cause != "search_process_stopped" {
				t.Errorf("the search that ended the process = %d %s, want 503 search_unavailable for search_process_stopped",
					response.StatusCode, body)
			}
			return server.waitForStopLogged()
		},
	},
	{
		// The first commit hangs, so the batch never gets its answer.
		name:         "SIGKILL during a batch",
		searchFaults: "after-commit=hang",
		kill: func(t *testing.T, server *serverProcess, token, dataDir string) time.Time {
			var building int64
			deadline := time.Now().Add(processTimeout)
			for building == 0 {
				for _, g := range readIndexCatalog(t, dataDir).generations {
					building = g.id
				}
				if time.Now().After(deadline) {
					t.Fatalf("no generation within %s", processTimeout)
				}
				time.Sleep(20 * time.Millisecond)
			}
			waitForCommit(t, dataDir, building)
			return server.killSearchProcess()
		},
	},
	{
		// The rebuild's first commit hangs, so the rebuild can't finish
		// before the kill.
		name:         "SIGKILL during a rebuild",
		searchFaults: "after-commit=hang",
		indexedFirst: true,
		kill: func(t *testing.T, server *serverProcess, token, dataDir string) time.Time {
			server.waitForState("available", "up_to_date")
			server.startRebuild(token)
			started := server.waitForLogLine("rebuild started")
			waitForCommit(t, dataDir, int64(started["generation_id"].(float64)))
			return server.killSearchProcess()
		},
	},
}

// Whatever ends the search process, captures go on, search answers again
// within 70 s, and every message is then found once.
func TestSearchProcessKilled(t *testing.T) {
	for _, kill := range searchKills {
		t.Run(kill.name, func(t *testing.T) {
			t.Parallel()
			double, caFile := newProcessDouble(t)
			dataDir := filepath.Join(t.TempDir(), "data")
			keyPath := createKey(t, dataDir)
			createAdmin(t, dataDir)
			words := map[int64]string{}

			first := indexMail("eintraga")
			if kill.indexedFirst {
				server := startServerWith(t, serverOpts{dataDir: dataDir, keyFile: keyPath, caFile: caFile})
				token := signInOverHTTP(t, server.baseURL, adminAddress)
				words[server.importMail(token, first)] = "eintraga"
				server.waitForAllIndexed(token, sharedWord, 1)
				stopServer(t, server)
			}
			server := startServerWith(t, serverOpts{
				dataDir:      dataDir,
				keyFile:      keyPath,
				caFile:       caFile,
				searchFaults: kill.searchFaults,
			})
			token := signInOverHTTP(t, server.baseURL, adminAddress)
			source := server.addSource(token, sourceRequest(t, double, "INBOX"))
			synced := server.waitForSuccessAfter(token, source, "")
			if !kill.indexedFirst {
				words[server.importMail(token, first)] = "eintraga"
			}

			killed := kill.kill(t, server, token, dataDir)

			// While search is down or restarting, an import and a sync work.
			words[server.importMail(token, indexMail("eintragb"))] = "eintragb"
			collected := indexMail("eintragc")
			if _, err := double.AddMessage("INBOX", collected, time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC)); err != nil {
				t.Fatal(err)
			}
			server.syncNow(token, source)
			if after := server.waitForSuccessAfter(token, source, synced.LastSuccess.At); after.LastSuccess.Archived != 1 {
				t.Errorf("the sync archived %d, want 1", after.LastSuccess.Archived)
			}
			words[server.idOf(token, collected)] = "eintragc"

			server.waitForSearchBack(token, killed)
			server.waitForAllIndexed(token, sharedWord, 3)
			server.assertEachFoundOnce(token, words)
			if kill.indexedFirst {
				server.waitForLogLine("rebuild finished")
			}
		})
	}
}

// While search is unavailable, the list, a message's view, its preview, and
// the original and attachment downloads all work.
func TestCaptureWhileSearchKilled(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "mailarkiv")
	program := filepath.Join(dir, "mailarkiv-search")
	if err := placeBinary(serverBinary, binary); err != nil {
		t.Fatal(err)
	}
	if err := placeBinary(filepath.Join(filepath.Dir(serverBinary), "mailarkiv-search"), program); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServerWith(t, serverOpts{dataDir: dataDir, binary: binary})
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	htmlOnly := server.importMail(token, plainFixture(t, "html-only.eml"))
	attachment := plainFixture(t, "attachment.eml")
	attached := server.importMail(token, attachment)
	server.waitForSearch(token, "quartals")
	server.waitForSearch(token, "vertrag")

	// Without its program, the search process can't start again.
	if err := os.Rename(program, program+".away"); err != nil {
		t.Fatal(err)
	}
	server.killSearchProcess()
	server.waitForStopLogged()
	assertSearchUnavailable(t, server, token)

	if items, total := server.messages(token); total != 2 || len(items) != 2 {
		t.Errorf("the list holds %+v with total %d, want both messages", items, total)
	}
	response, body := server.request(http.MethodGet, fmt.Sprintf("/api/messages/%d/content", attached), "", token)
	var content struct {
		Attachments []struct {
			Position string `json:"position"`
		} `json:"attachments"`
	}
	if err := json.Unmarshal([]byte(body), &content); err != nil || response.StatusCode != http.StatusOK || len(content.Attachments) != 1 {
		t.Fatalf("the view = %d %s, want 200 with one attachment", response.StatusCode, body)
	}
	if response, body := server.request(http.MethodGet, fmt.Sprintf("/api/messages/%d/html", htmlOnly), "", token); response.StatusCode != http.StatusOK ||
		response.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("the preview = %d %s with %s, want 200 HTML", response.StatusCode, body, response.Header.Get("Content-Type"))
	}
	if response, body := server.request(http.MethodGet, fmt.Sprintf("/api/messages/%d/original", attached), "", token); response.StatusCode != http.StatusOK ||
		body != string(attachment) {
		t.Errorf("the original download = %d with %d bytes, want 200 with the %d imported bytes", response.StatusCode, len(body), len(attachment))
	}
	path := fmt.Sprintf("/api/messages/%d/attachments/%s", attached, content.Attachments[0].Position)
	if response, body := server.request(http.MethodGet, path, "", token); response.StatusCode != http.StatusOK ||
		response.Header.Get("Content-Length") != strconv.Itoa(len(body)) || len(body) == 0 {
		t.Errorf("the attachment download = %d with %d bytes, want 200 with its bytes", response.StatusCode, len(body))
	}
	assertSearchUnavailable(t, server, token)

	if err := os.Rename(program+".away", program); err != nil {
		t.Fatal(err)
	}
	found := server.waitForSearch(token, "vertrag")
	if found.Total != 1 || found.Items[0].ID != attached {
		t.Errorf("after the program came back search found %+v, want message %d", found.Items, attached)
	}
}

// assertSearchUnavailable checks that a search answers 503.
func assertSearchUnavailable(t *testing.T, server *serverProcess, token string) {
	t.Helper()
	response, body := server.search(token, sharedWord)
	var answer struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil || response.StatusCode != http.StatusServiceUnavailable ||
		answer.Error != "search_unavailable" {
		t.Errorf("search = %d %s, want 503 search_unavailable", response.StatusCode, body)
	}
}

// fixtureSearches are three searches over the plain fixtures, each finding
// one of them.
var fixtureSearches = map[string]string{
	"plain-text.eml": "wochenplan",
	"html-only.eml":  "quartals",
	"attachment.eml": "vertrag",
}

// importFixtures imports the fixtures fixtureSearches names, waits until
// each search finds its message, and returns each search's IDs.
func importFixtures(t *testing.T, server *serverProcess, token string) map[string][]int64 {
	t.Helper()
	for name := range fixtureSearches {
		server.importMail(token, plainFixture(t, name))
	}
	results := map[string][]int64{}
	for _, words := range fixtureSearches {
		server.waitForSearch(token, words)
		results[words], _ = server.searchIDs(token, words)
	}
	return results
}

// assertResults checks that each search finds what it found before.
func assertResults(t *testing.T, server *serverProcess, token string, want map[string][]int64) {
	t.Helper()
	for words, ids := range want {
		if found, _ := server.searchIDs(token, words); !slices.Equal(found, ids) {
			t.Errorf("%s found %v, want %v", words, found, ids)
		}
	}
}

// With index/ deleted, the server builds a new index while searches answer
// from it with a notice, and then they find what they found before.
func TestDeletedIndexBuilds(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	before := importFixtures(t, server, token)
	stopServer(t, server)

	if err := os.RemoveAll(filepath.Join(dataDir, "index")); err != nil {
		t.Fatal(err)
	}
	// The first commit hangs, which holds the build until the test kills
	// the search process.
	server = startServerWith(t, serverOpts{dataDir: dataDir, searchFaults: "after-commit=hang"})
	server.waitForState("available", "building")
	c := readIndexCatalog(t, dataDir)
	if building := c.withRole(t, "building"); len(c.generations) != 1 || building.cursor >= c.highest {
		t.Errorf("generations %+v with highest %d, want one building, short of it", c.generations, c.highest)
	}
	for words := range before {
		if _, notIncluded := server.searchIDs(token, words); notIncluded == 0 {
			t.Errorf("%s left nothing out while building, want messages not included", words)
		}
	}

	server.killSearchProcess()
	server.waitForAllIndexed(token, "wochenplan", 1)
	server.waitForState("available", "up_to_date")
	assertResults(t, server, token, before)
}

// A rebuild stopped at each step continues from where it stopped. Searches
// during it find what they found before it, and after it they also find a
// message imported during it.
func TestRebuildInterrupted(t *testing.T) {
	dataDir := t.TempDir()
	createAdmin(t, dataDir)
	server := startServer(t, dataDir)
	token := signInOverHTTP(t, server.baseURL, adminAddress)
	before := importFixtures(t, server, token)
	stopServer(t, server)

	// The first search process hangs at the rebuild's first commit. Once the
	// test kills it, the next one commits, and the server stops after it
	// saves the rebuild's cursor.
	server = startServerWith(t, serverOpts{
		dataDir:      dataDir,
		faults:       "rebuild-after-cursor-commit=kill",
		searchFaults: "after-commit=hang",
	})
	server.waitForState("available", "up_to_date")
	server.startRebuild(token)
	started := server.waitForLogLine("rebuild started")
	waitForCommit(t, dataDir, int64(started["generation_id"].(float64)))
	assertResults(t, server, token, before)
	during := server.importMail(token, indexMail("eintraga"))
	assertResults(t, server, token, before)
	server.killSearchProcess()
	server.waitForKill()

	cursor := readIndexCatalog(t, dataDir).withRole(t, "building").cursor
	for _, point := range []string{"before-swap-commit", "after-swap-commit"} {
		server = startServerWith(t, serverOpts{dataDir: dataDir, faults: point + "=kill"})
		server.waitForKill()
		// The swap makes the rebuild's generation active.
		role := map[string]string{"before-swap-commit": "building", "after-swap-commit": "active"}[point]
		rebuilt := readIndexCatalog(t, dataDir).withRole(t, role)
		if !rebuilt.rebuildID.Valid {
			t.Errorf("after %s the %s generation is %+v, want the rebuild's", point, role, rebuilt)
		}
		if rebuilt.cursor < cursor {
			t.Errorf("after %s the rebuild's cursor is %d, want at least %d", point, rebuilt.cursor, cursor)
		}
		cursor = rebuilt.cursor
	}

	server = startServer(t, dataDir)
	server.waitForAllIndexed(token, "eintraga", 1)
	assertResults(t, server, token, before)
	if found, _ := server.searchIDs(token, "eintraga"); !slices.Equal(found, []int64{during}) {
		t.Errorf("eintraga found %v, want the message imported during the rebuild, %d", found, during)
	}
	c := readIndexCatalog(t, dataDir)
	if len(c.generations) != 1 || c.generations[0].role != "active" || len(c.outcomes) != 1 {
		t.Errorf("generations %+v with rebuilds %v, want one active and one rebuild", c.generations, c.outcomes)
	}
	for id, outcome := range c.outcomes {
		if outcome.String != "finished" {
			t.Errorf("rebuild %d ended %+v, want finished", id, outcome)
		}
	}
}
