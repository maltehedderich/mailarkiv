package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/exporttest"
)

// exportRecord is the whole export record the API answers with.
type exportRecord struct {
	ID        string          `json:"id"`
	State     string          `json:"state"`
	Reason    *string         `json:"reason"`
	Selected  int             `json:"selected"`
	Done      int             `json:"done"`
	Exported  int             `json:"exported"`
	LeftOut   []leftOutRecord `json:"left_out"`
	BytesSent int64           `json:"bytes_sent"`
}

type leftOutRecord struct {
	ID     int64  `json:"id"`
	Reason string `json:"reason"`
}

// record reads an export's record.
func (h *harness) record(t *testing.T, session func(*http.Request), id string) exportRecord {
	t.Helper()
	response, body := h.do(t, http.MethodGet, "/api/exports/"+id, session)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/exports/%s = %d %s", id, response.StatusCode, body)
	}
	var answer struct {
		Export exportRecord `json:"export"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatalf("body isn't JSON: %q: %v", body, err)
	}
	return answer.Export
}

// waitForEnd waits until the export has its outcome and returns its record.
func (h *harness) waitForEnd(t *testing.T, session func(*http.Request), id string) exportRecord {
	t.Helper()
	var record exportRecord
	waitFor(t, "export "+id+" to end", func() bool {
		record = h.record(t, session, id)
		return record.State != "waiting" && record.State != "sending"
	})
	return record
}

// assertOutcome checks a record's state and reason. An empty reason means
// null.
func assertOutcome(t *testing.T, record exportRecord, state, reason string) {
	t.Helper()
	got := ""
	if record.Reason != nil {
		got = *record.Reason
		if got == "" {
			t.Errorf("reason is an empty string, want null or a word")
		}
	}
	if record.State != state || got != reason {
		t.Errorf("export %s is %s with reason %q, want %s with %q", record.ID, record.State, got, state, reason)
	}
}

// failure is one event on the status screen.
type failure struct {
	Category    string `json:"category"`
	MessageID   *int64 `json:"message_id"`
	ContentHash string `json:"content_hash"`
	Repeats     int    `json:"repeats"`
}

// failures reads the failure events from GET /api/status.
func (h *harness) failures(t *testing.T, session func(*http.Request)) []failure {
	t.Helper()
	response, body := h.do(t, http.MethodGet, "/api/status", session)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/status = %d %s", response.StatusCode, body)
	}
	var answer struct {
		Failures []failure `json:"failures"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatalf("body isn't JSON: %q: %v", body, err)
	}
	return answer.Failures
}

func (h *harness) assertNoFailures(t *testing.T, session func(*http.Request)) {
	t.Helper()
	if failures := h.failures(t, session); len(failures) != 0 {
		t.Errorf("failures = %+v, want none", failures)
	}
}

// assertFailures checks the failure events, in the order recorded.
func assertFailures(t *testing.T, got []failure, want ...failure) {
	t.Helper()
	equal := slices.EqualFunc(got, want, func(a, b failure) bool {
		return a.Category == b.Category && a.MessageID != nil && b.MessageID != nil &&
			*a.MessageID == *b.MessageID && a.ContentHash == b.ContentHash && a.Repeats == b.Repeats
	})
	if !equal {
		t.Errorf("failures = %s, want %s", describeFailures(got), describeFailures(want))
	}
}

func describeFailures(failures []failure) string {
	parts := make([]string, len(failures))
	for i, f := range failures {
		id := "none"
		if f.MessageID != nil {
			id = fmt.Sprint(*f.MessageID)
		}
		parts[i] = fmt.Sprintf("%s of message %s (%s) ×%d", f.Category, id, f.ContentHash, f.Repeats)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func failureOf(category string, id int64, content []byte) failure {
	return failure{Category: category, MessageID: &id, ContentHash: hashOf(content), Repeats: 1}
}

// importGenerated imports a generated message of size bytes straight into
// the archive and returns its ID and its bytes' hash. Messages of different
// sizes differ.
func (h *harness) importGenerated(t *testing.T, size int64) (int64, string) {
	t.Helper()
	result, err := h.archive.Import(context.Background(), newGenerated(size), archive.ImportMeta{AccountEmail: "admin@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := result.(archive.Stored)
	if !ok {
		t.Fatalf("import of %d bytes = %#v, want stored", size, result)
	}
	return stored.Message.ID, stored.Message.ContentHash
}

// openExport requests a started export's file and returns the answer with
// its body unread. The body is closed when the test ends.
func (h *harness) openExport(t *testing.T, client *http.Client, session func(*http.Request), started exportView) *http.Response {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, h.server.URL+started.FileAddress, nil)
	if err != nil {
		t.Fatal(err)
	}
	session(request)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { response.Body.Close() })
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("GET %s = %d %s, want 200", started.FileAddress, response.StatusCode, body)
	}
	return response
}

// readSome reads n bytes of a body that must hold more.
func readSome(t *testing.T, body io.Reader, n int) []byte {
	t.Helper()
	read := make([]byte, n)
	if _, err := io.ReadFull(body, read); err != nil {
		t.Fatalf("read %d bytes of the file: %v", n, err)
	}
	return read
}

// readCut reads the rest of a body that must end without its last chunk.
func readCut(t *testing.T, body io.Reader) []byte {
	t.Helper()
	rest, err := io.ReadAll(body)
	if err == nil {
		t.Error("the file ended cleanly, want the connection cut before its last chunk")
	}
	return rest
}

// logLines returns the log lines with this message, decoded.
func (h *harness) logLines(t *testing.T, msg string) []map[string]any {
	t.Helper()
	var found []map[string]any
	for line := range strings.Lines(h.log.String()) {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line isn't JSON: %q: %v", line, err)
		}
		if entry["msg"] == msg {
			found = append(found, entry)
		}
	}
	return found
}

func (h *harness) accountID(t *testing.T, token string) int64 {
	t.Helper()
	session, err := h.identity.LookupSession(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	return session.Account.ID
}

// The check before the download finds a missing and a resized original. The
// POST names both as list rows, in list order, records a failure event for
// each, and logs an export that didn't start. The other messages still
// export.
func TestCheckBeforeDownload(t *testing.T) {
	h := newHarness(t, Routes())
	h.createAccount(t, "admin@example.test")
	token := h.signInToken(t, "admin@example.test")
	admin := withSession(token)
	kept, removed, grown := mail("kept"), mail("removed"), mail("grown")
	keptID := h.importMail(t, admin, kept, "kept.eml")
	removedID := h.importMail(t, admin, removed, "removed.eml")
	grownID := h.importMail(t, admin, grown, "grown.eml")
	if err := os.Remove(h.blobFile(hashOf(removed))); err != nil {
		t.Fatal(err)
	}
	h.writeBlob(t, hashOf(grown), append(slices.Clone(grown), '\n'))

	response, body := h.send(t, http.MethodPost, "/api/exports", strings.NewReader(exportBody(removedID, keptID, grownID)), admin)

	assertJSONResponse(t, response, body, http.StatusConflict, fmt.Sprintf(
		`{"error":"originals_unavailable","messages":[{"reason":"stored_original_damaged","row":%s},{"reason":"stored_original_missing","row":%s}]}`,
		notProcessedRow(grownID, grown, testTime, 1, importEntry(testTime, "admin@example.test", `"grown.eml"`)),
		notProcessedRow(removedID, removed, testTime, 1, importEntry(testTime, "admin@example.test", `"removed.eml"`)),
	))
	assertFailures(t, h.failures(t, admin),
		failureOf("stored_original_damaged", grownID, grown),
		failureOf("stored_original_missing", removedID, removed))
	// Search, which never starts in this harness, is the first problem.
	response, body = h.do(t, http.MethodGet, "/api/session", admin)
	assertJSONResponse(t, response, body, http.StatusOK, `{"problem_count":3,"expires_in":43200}`)
	started, ended := h.logLines(t, "export started"), h.logLines(t, "export ended")
	if len(started) != 1 || len(ended) != 1 {
		t.Fatalf("%d export started and %d export ended lines, want 1 each", len(started), len(ended))
	}
	if started[0]["export_id"] != ended[0]["export_id"] {
		t.Errorf("the lines name exports %v and %v, want the same", started[0]["export_id"], ended[0]["export_id"])
	}
	assertExportLine(t, ended[0], exportLine{
		accountID: h.accountID(t, token), selected: 3, leftOut: 2,
		outcome: "not_started", reason: "originals_unavailable", leftOutIDs: []int64{grownID, removedID},
	})

	response, body = h.send(t, http.MethodPost, "/api/exports", strings.NewReader(exportBody(keptID)), admin)
	if response.StatusCode != http.StatusCreated {
		t.Errorf("POST of the other message = %d %s, want 201", response.StatusCode, body)
	}
}

// An original that fails its check after the POST is left out of the file.
// The file is complete, and its manifest names the message and why. Its
// failure event is recorded.
func TestLeftOutDuringExport(t *testing.T) {
	h := newHarness(t, Routes())
	h.createAccount(t, "admin@example.test")
	admin := h.signIn(t, "admin@example.test")
	kept, damaged, removed := mail("kept"), mail("damaged"), mail("removed")
	keptID := h.importMail(t, admin, kept, "kept.eml")
	damagedID := h.importMail(t, admin, damaged, "damaged.eml")
	removedID := h.importMail(t, admin, removed, "removed.eml")
	started := h.startExport(t, admin, keptID, damagedID, removedID)
	// The same size with other bytes, so only the check of the hash finds it.
	h.writeBlob(t, hashOf(damaged), bytes.ToUpper(damaged))
	if err := os.Remove(h.blobFile(hashOf(removed))); err != nil {
		t.Fatal(err)
	}

	file := h.fetchExport(t, admin, started)

	result := exporttest.Check(t, file)
	manifest := result.Manifest
	if manifest.Result != "incomplete" || manifest.Counts != (exporttest.Counts{Selected: 3, Exported: 1, LeftOut: 2}) {
		t.Errorf("manifest says %s with %+v, want incomplete with 3 selected, 1 exported, 2 left out", manifest.Result, manifest.Counts)
	}
	keptPath := "messages/" + hashOf(kept) + ".eml"
	type entry struct {
		id     int64
		path   string
		status string
	}
	var got []entry
	for _, message := range manifest.Messages {
		path := "null"
		if message.Path != nil {
			path = *message.Path
		}
		got = append(got, entry{message.MessageID, path, message.Status})
	}
	want := []entry{
		{removedID, "null", "left_out_original_missing"},
		{damagedID, "null", "left_out_original_damaged"},
		{keptID, keptPath, "exported"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("manifest messages = %+v, want %+v", got, want)
	}
	if len(result.Messages) != 1 || !bytes.Equal(result.Messages[0], kept) {
		t.Errorf("the file holds %d originals, want only the kept one", len(result.Messages))
	}
	if sums := string(zipEntry(t, file, "SHA256SUMS")); sums != hashOf(kept)+"  "+keptPath+"\n" {
		t.Errorf("SHA256SUMS = %q, want only the kept message's line", sums)
	}
	record := h.waitForEnd(t, admin, started.ID)
	assertOutcome(t, record, "incomplete", "")
	wantLeftOut := []leftOutRecord{{removedID, "stored_original_missing"}, {damagedID, "stored_original_damaged"}}
	if !slices.Equal(record.LeftOut, wantLeftOut) || record.Exported != 1 || record.Done != 3 || record.BytesSent != int64(len(file)) {
		t.Errorf("record = %+v, want 1 exported, 3 done, %d bytes sent, and left out %+v", record, len(file), wantLeftOut)
	}
	assertFailures(t, h.failures(t, admin),
		failureOf("stored_original_missing", removedID, removed),
		failureOf("stored_original_damaged", damagedID, damaged))
}

// Only an archive failure records a failure event. An export that stops
// because of the reader, the network, the session, or a shutdown records
// none. An export that makes no progress for 60 seconds, and one the browser
// doesn't fetch within 60 seconds, record none either; package export checks
// both with a fake clock, in TestExportStalls and TestNotStartedAfter60s.
func TestExportFailureEvents(t *testing.T) {
	// Each message is far larger than what the small buffers hold, so a
	// reader that stops holds the export inside the first.
	setup := func(t *testing.T) (*harness, func(*http.Request), []int64, []string) {
		t.Helper()
		h := newHarnessWith(t, Routes(), harnessOptions{smallBuffers: true})
		h.createAccount(t, "admin@example.test")
		admin := h.signIn(t, "admin@example.test")
		ids, hashes := make([]int64, 3), make([]string, 3)
		for i := range ids {
			ids[i], hashes[i] = h.importGenerated(t, 1<<20+int64(i))
		}
		return h, admin, ids, hashes
	}

	t.Run("transfer broken", func(t *testing.T) {
		h, admin, ids, _ := setup(t)
		started := h.startExport(t, admin, ids...)
		response := h.openExport(t, smallBufferClient(), admin, started)
		readSome(t, response.Body, 64<<10)
		response.Body.Close()

		assertOutcome(t, h.waitForEnd(t, admin, started.ID), "stopped", "transfer_broke")
		h.assertNoFailures(t, admin)
	})

	t.Run("session ended", func(t *testing.T) {
		h, admin, ids, _ := setup(t)
		token := h.signInToken(t, "admin@example.test")
		started := h.startExport(t, withSession(token), ids...)
		response := h.openExport(t, smallBufferClient(), withSession(token), started)
		partial := readSome(t, response.Body, 64<<10)

		if response, body := h.do(t, http.MethodDelete, "/api/session", withSession(token)); response.StatusCode != http.StatusNoContent {
			t.Fatalf("sign-out = %d %s, want 204", response.StatusCode, body)
		}
		partial = append(partial, readCut(t, response.Body)...)

		assertOutcome(t, h.waitForEnd(t, admin, started.ID), "stopped", "session_ended")
		cut := exporttest.CheckCut(t, partial)
		if len(cut.Entries) == 0 || cut.Manifest {
			t.Errorf("the cut file holds %v, manifest %t; want whole entries and no manifest", cut.Entries, cut.Manifest)
		}
		h.assertNoFailures(t, admin)
	})

	t.Run("server stopped", func(t *testing.T) {
		h, admin, ids, _ := setup(t)
		started := h.startExport(t, admin, ids...)
		response := h.openExport(t, smallBufferClient(), admin, started)
		readSome(t, response.Body, 64<<10)

		h.exports.Stop()

		readCut(t, response.Body)
		assertOutcome(t, h.waitForEnd(t, admin, started.ID), "stopped", "server_stopped")
		h.assertNoFailures(t, admin)
	})

	t.Run("left out", func(t *testing.T) {
		h, admin, ids, hashes := setup(t)
		started := h.startExport(t, admin, ids...)
		if err := os.Remove(h.blobFile(hashes[1])); err != nil {
			t.Fatal(err)
		}

		exporttest.Check(t, h.fetchExport(t, admin, started))

		assertOutcome(t, h.waitForEnd(t, admin, started.ID), "incomplete", "")
		assertFailures(t, h.failures(t, admin),
			failure{Category: "stored_original_missing", MessageID: &ids[1], ContentHash: hashes[1], Repeats: 1})
	})
}

// Exports run side by side, each with its own record, from different
// sessions and from one. The client reads their files in turns, so every
// export is held mid-file while the others send.
func TestTwoExportsAtOnce(t *testing.T) {
	h := newHarnessWith(t, Routes(), harnessOptions{smallBuffers: true})
	h.createAccount(t, "admin@example.test")
	h.createAccount(t, "second@example.test")
	sessions := []func(*http.Request){
		h.signIn(t, "admin@example.test"),
		h.signIn(t, "second@example.test"),
		h.signIn(t, "admin@example.test"),
	}
	ids := make([]int64, 3)
	for i := range ids {
		ids[i], _ = h.importGenerated(t, 300_000+int64(i))
	}
	exports := []struct {
		session int
		ids     []int64
	}{
		{0, ids[:1]},
		{1, ids[:2]},
		{2, ids[1:]},
		{2, ids},
	}
	started := make([]exportView, len(exports))
	responses := make([]*http.Response, len(exports))
	client := smallBufferClient()
	for i, e := range exports {
		started[i] = h.startExport(t, sessions[e.session], e.ids...)
		responses[i] = h.openExport(t, client, sessions[e.session], started[i])
	}

	files := make([][]byte, len(exports))
	for running := len(exports); running > 0; {
		for i, response := range responses {
			if response == nil {
				continue
			}
			chunk := make([]byte, 16<<10)
			n, err := io.ReadFull(response.Body, chunk)
			files[i] = append(files[i], chunk[:n]...)
			switch {
			case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
				responses[i] = nil
				running--
			case err != nil:
				t.Fatalf("read export %d: %v", i, err)
			}
		}
	}

	for i, e := range exports {
		manifest := exporttest.Check(t, files[i]).Manifest
		if manifest.ExportID != started[i].ID || manifest.Counts.Selected != len(e.ids) || manifest.Counts.Exported != len(e.ids) {
			t.Errorf("export %d's manifest is %s with %+v, want %s with %d exported", i, manifest.ExportID, manifest.Counts, started[i].ID, len(e.ids))
		}
		record := h.waitForEnd(t, sessions[0], started[i].ID)
		assertOutcome(t, record, "sent", "")
		if record.Selected != len(e.ids) || record.Exported != len(e.ids) || record.BytesSent != int64(len(files[i])) {
			t.Errorf("export %d's record = %+v, want %d selected and exported, %d bytes sent", i, record, len(e.ids), len(files[i]))
		}
	}
}

// exportLine is what an export ended line holds besides its export ID.
type exportLine struct {
	accountID                   int64
	selected, exported, leftOut int
	bytesSent                   int64
	outcome, reason             string
	leftOutIDs                  []int64
}

// assertExportLine checks every field of an export ended line, and that it
// holds nothing else. JSON numbers decode as float64.
func assertExportLine(t *testing.T, line map[string]any, want exportLine) {
	t.Helper()
	keys := slices.Sorted(maps.Keys(line))
	wantKeys := []string{"account_id", "bytes_sent", "export_id", "exported", "left_out", "left_out_ids", "level", "msg", "outcome", "reason", "selected", "time"}
	if !slices.Equal(keys, wantKeys) {
		t.Errorf("export ended line has %v, want %v", keys, wantKeys)
	}
	var ids []int64
	list, ok := line["left_out_ids"].([]any)
	for _, id := range list {
		number, isNumber := id.(float64)
		ok = ok && isNumber
		ids = append(ids, int64(number))
	}
	if !ok || line["account_id"] != float64(want.accountID) || line["selected"] != float64(want.selected) ||
		line["exported"] != float64(want.exported) || line["left_out"] != float64(want.leftOut) ||
		line["bytes_sent"] != float64(want.bytesSent) || line["outcome"] != want.outcome ||
		line["reason"] != want.reason || !slices.Equal(ids, want.leftOutIDs) || line["level"] != "INFO" {
		t.Errorf("export ended line = %v, want %+v", line, want)
	}
}

// Each export logs one line when it starts and one when it ends, with IDs,
// counts, and closed words only. A refused body and an unknown ID log
// nothing. An export the browser didn't fetch logs not_started with
// browser_did_not_fetch after 60 seconds, which package export checks with a
// fake clock in TestNotStartedAfter60s.
func TestExportLogLines(t *testing.T) {
	h := newHarnessWith(t, Routes(), harnessOptions{smallBuffers: true})
	h.createAccount(t, "admin@example.test")
	token := h.signInToken(t, "admin@example.test")
	admin := withSession(token)
	accountID := h.accountID(t, token)
	marked := mail("MARKER-EXP-4c1a")
	markedID := h.importMail(t, admin, marked, "MARKER-EXP-4c1a.eml")
	lost := mail("lost")
	lostID := h.importMail(t, admin, lost, "lost.eml")
	unavailable := mail("unavailable")
	unavailableID := h.importMail(t, admin, unavailable, "unavailable.eml")
	large := make([]int64, 3)
	for i := range large {
		large[i], _ = h.importGenerated(t, 1<<20+int64(i))
	}

	logBefore := h.log.String()
	for _, body := range []string{`{}`, exportBody(markedID, unavailableID+1_000)} {
		if response, answer := h.send(t, http.MethodPost, "/api/exports", strings.NewReader(body), admin); response.StatusCode == http.StatusCreated {
			t.Fatalf("POST %s = 201 %s, want a refusal", body, answer)
		}
	}
	if got := h.log.String(); got != logBefore {
		t.Errorf("the refusals logged %q", strings.TrimPrefix(got, logBefore))
	}

	sent := h.startExport(t, admin, markedID)
	sentFile := h.fetchExport(t, admin, sent)

	incomplete := h.startExport(t, admin, markedID, lostID)
	if err := os.Remove(h.blobFile(hashOf(lost))); err != nil {
		t.Fatal(err)
	}
	incompleteFile := h.fetchExport(t, admin, incomplete)

	stopped := h.startExport(t, admin, large...)
	response := h.openExport(t, smallBufferClient(), admin, stopped)
	readSome(t, response.Body, 64<<10)
	response.Body.Close()
	stoppedRecord := h.waitForEnd(t, admin, stopped.ID)

	if err := os.Remove(h.blobFile(hashOf(unavailable))); err != nil {
		t.Fatal(err)
	}
	if response, body := h.send(t, http.MethodPost, "/api/exports", strings.NewReader(exportBody(markedID, unavailableID)), admin); response.StatusCode != http.StatusConflict {
		t.Fatalf("POST with a missing original = %d %s, want 409", response.StatusCode, body)
	}

	want := map[string]exportLine{
		sent.ID: {
			selected: 1, exported: 1, bytesSent: int64(len(sentFile)), outcome: "sent", leftOutIDs: []int64{},
		},
		incomplete.ID: {
			selected: 2, exported: 1, leftOut: 1, bytesSent: int64(len(incompleteFile)), outcome: "incomplete",
			leftOutIDs: []int64{lostID},
		},
		stopped.ID: {
			selected: 3, exported: stoppedRecord.Exported, bytesSent: stoppedRecord.BytesSent, outcome: "stopped",
			reason: "transfer_broke", leftOutIDs: []int64{},
		},
	}
	started, ended := h.logLines(t, "export started"), h.logLines(t, "export ended")
	if len(started) != len(want)+1 || len(ended) != len(want)+1 {
		t.Fatalf("%d export started and %d export ended lines, want %d each", len(started), len(ended), len(want)+1)
	}
	for i, line := range started {
		id, _ := line["export_id"].(string)
		if _, ok := want[id]; !ok && i != len(started)-1 {
			t.Errorf("export started line %d names %q, which isn't an export started here", i, id)
		}
		keys := slices.Sorted(maps.Keys(line))
		if !slices.Equal(keys, []string{"account_id", "export_id", "level", "msg", "selected", "time"}) ||
			line["account_id"] != float64(accountID) || line["level"] != "INFO" {
			t.Errorf("export started line = %v", line)
		}
		var endedLines []map[string]any
		for _, end := range ended {
			if end["export_id"] == id {
				endedLines = append(endedLines, end)
			}
		}
		if len(endedLines) != 1 {
			t.Errorf("export %q has %d end lines, want 1", id, len(endedLines))
			continue
		}
		line := want[id]
		if _, ok := want[id]; !ok {
			line = exportLine{selected: 2, leftOut: 1, outcome: "not_started", reason: "originals_unavailable", leftOutIDs: []int64{unavailableID}}
		}
		line.accountID = accountID
		assertExportLine(t, endedLines[0], line)
		if started[i]["selected"] != float64(line.selected) {
			t.Errorf("export %q started with %v selected, want %d", id, started[i]["selected"], line.selected)
		}
	}
	for _, line := range append(started, ended...) {
		if encoded, _ := json.Marshal(line); bytes.Contains(encoded, []byte("MARKER-EXP-4c1a")) || bytes.Contains(encoded, []byte("example.test")) {
			t.Errorf("an export line holds mail content, a file name, or an address: %s", encoded)
		}
	}
}
