package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/search"
	"github.com/maltehedderich/mailarkiv/internal/smtpserver"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// RFC 3339 timestamps, reasoned from testNow: 15:50:52.123 UTC.
const (
	testNowPlus410ms = "2026-11-06T15:50:52.533Z"
	testNowPlus20min = "2026-11-06T16:10:52.123Z"
)

// idleSearch is the search object of a search module that never started, as
// in a harness without a search program: Unavailable with no wait, nothing
// read yet, and the thresholds of 2 GiB and 3 GiB.
const idleSearch = `{
	"state": "unavailable", "next_start_at": null, "needs_rebuild": null, "restarts": 0,
	"indexing": {"state": "stopped", "waiting": 0, "done": null, "to_do": null, "free_bytes": null,
		"pause_below_bytes": 2147483648, "resume_at_bytes": 3221225472},
	"rebuild": null
}`

// notChecked is the integrity object before the first check.
const notChecked = `{
	"state": "not_run", "started_at": null, "checked": null, "total": null,
	"last_finished_at": null, "stopped_at": null, "stop_cause": null,
	"counts": {"missing_original": 0, "damaged_original": 0, "unreferenced_original": 0, "catalog_damaged": 0}
}`

// noFindings are the keys about findings in the status of an archive with
// none, before the first check.
const noFindings = `"integrity": ` + notChecked + `, "unreferenced_total": 0, "unreferenced": [],
	"missing_original_total": 0, "damaged_original_total": 0`

// noDeliveries is the smtp object while intake listens and nothing went wrong.
const noDeliveries = `"smtp": {
	"intake": "listening", "quiet": [], "refused": [], "turned_away": null,
	"certificate_problem": null, "certificate_expiry": null
}`

// noMessages are the keys that count messages in the status of an empty
// archive whose search never started.
var noMessages = messageCounts(0, "null", 0, 0, 0, 0)

// messageCounts are the keys that count messages. indexed is a number, or
// null while search can't tell.
func messageCounts(captured int, indexed string, unreadable, notProcessed, rereads, withProblems int) string {
	return fmt.Sprintf(`"archive": {"captured": %d, "indexed": %s, "unreadable": %d},
	"processing": {"not_processed": %d, "rereads": %d, "processed_with_problems": %d}`,
		captured, indexed, unreadable, notProcessed, rereads, withProblems)
}

func TestStatus(t *testing.T) {
	t.Parallel()
	const account = "admin@example.test"

	t.Run("every field in the contract's form", func(t *testing.T) {
		h := newHarness(t, routes())
		h.createAccount(t, account)
		session := h.signIn(t, account)

		hashOne, hashTwo := testutil.SHA256Hex([]byte("unreferenced one")), testutil.SHA256Hex([]byte("unreferenced two"))
		h.status.RecordRecovery(opstatus.RecoveryResult{
			FinishedAt:          testNow.Add(410 * time.Millisecond),
			TempFilesRemoved:    1,
			TempFilesNotRemoved: 3,
			UnreferencedFound:   2,
			Duration:            410 * time.Millisecond,
		})
		h.status.AddUnreferenced(opstatus.UnreferencedOriginal{ContentHash: hashOne, Size: 2048})
		h.status.AddUnreferenced(opstatus.UnreferencedOriginal{ContentHash: hashTwo, Size: 150_000_000})

		h.clock.Advance(20 * time.Minute)
		damaged, missing := int64(17), int64(18)
		hashDamaged, hashMissing, hashCatalog := testutil.SHA256Hex([]byte("damaged")), testutil.SHA256Hex([]byte("missing")), testutil.SHA256Hex([]byte("catalog"))
		h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.StoredOriginalDamaged, MessageID: &damaged, ContentHash: &hashDamaged})
		h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.StoredOriginalMissing, MessageID: &missing, ContentHash: &hashMissing, Restored: true})
		h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.CatalogWriteFailed, ContentHash: &hashCatalog})
		h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.StorageFull})
		h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.StorageWriteFailed})
		h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.TempFileNotRemoved})

		response, body := h.do(t, http.MethodGet, "/api/status", session)

		assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{
			"started_at": %[1]q,
			%[9]s,
			"search": %[10]s,
			"license": null, "recovery": {
				"finished_at": %[2]q,
				"temp_files_removed": 1,
				"temp_files_not_removed": 3,
				"unreferenced_found": 2
			},
			"sources": [], `+noDeliveries+`,
			"integrity": %[11]s,
			"unreferenced_total": 2,
			"unreferenced": [
				{"content_hash": %[4]q, "size": 2048},
				{"content_hash": %[5]q, "size": 150000000}
			],
			"missing_original_total": 0,
			"damaged_original_total": 1,
			"failures": [
				{"at": %[3]q, "category": "stored_original_damaged", "message_id": 17, "content_hash": %[6]q, "restored": false, "repeats": 1, "last_at": %[3]q},
				{"at": %[3]q, "category": "stored_original_missing", "message_id": 18, "content_hash": %[7]q, "restored": true, "repeats": 1, "last_at": %[3]q},
				{"at": %[3]q, "category": "catalog_write_failed", "content_hash": %[8]q, "restored": false, "repeats": 1, "last_at": %[3]q},
				{"at": %[3]q, "category": "storage_full", "restored": false, "repeats": 1, "last_at": %[3]q},
				{"at": %[3]q, "category": "storage_write_failed", "restored": false, "repeats": 1, "last_at": %[3]q},
				{"at": %[3]q, "category": "temp_file_not_removed", "restored": false, "repeats": 1, "last_at": %[3]q}
			]
		}`, testTime, testNowPlus410ms, testNowPlus20min, hashOne, hashTwo, hashDamaged, hashMissing, hashCatalog, noMessages, idleSearch, notChecked))
	})

	// A message event names its source, removed or not, and never the folder.
	t.Run("message events name their source", func(t *testing.T) {
		h := newHarness(t, routes())
		h.createAccount(t, account)
		session := h.signIn(t, account)
		for _, statement := range []string{
			`INSERT INTO imap_source (id, name, host, port, security, user_name, user_key, sealed_password, created_at)
			 VALUES (3, 'Anna', 'imap.example.test', 993, 'tls', 'anna@example.test', 'anna@example.test', x'00', 0)`,
			`INSERT INTO imap_source (id, name, host, port, security, user_name, user_key, sealed_password, created_at, removed_at)
			 VALUES (5, 'Büro <b>', 'imap.example.test', 993, 'tls', 'office@example.test', 'office@example.test', NULL, 0, 1)`,
			`INSERT INTO imap_folder (id, source_id, name, chosen) VALUES (1, 3, 'Geheimordner', 1), (2, 5, 'Geheimordner', 1)`,
		} {
			if _, err := h.db.Writer.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
		anna, office := int64(3), int64(5)
		h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.MessageTooLarge, SourceID: &anna})
		h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.MessageRemoved, SourceID: &office})

		response, body := h.do(t, http.MethodGet, "/api/status", session)

		assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{
			"started_at": %[1]q,
			%[2]s,
			"search": %[3]s,
			"license": null, "recovery": null,
			"sources": [], `+noDeliveries+`,
			`+noFindings+`,
			"failures": [
				{"at": %[1]q, "category": "message_too_large", "source_id": 3, "source_name": "Anna", "restored": false, "repeats": 1, "last_at": %[1]q},
				{"at": %[1]q, "category": "message_removed", "source_id": 5, "source_name": "Büro <b>", "restored": false, "repeats": 1, "last_at": %[1]q}
			]
		}`, testTime, noMessages, idleSearch))
		if strings.Contains(body, "Geheimordner") {
			t.Error("the status names a folder")
		}
	})

	// Contract: each problem source appears once, by name, with its category,
	// when the problem began, and its failed attempts for a sync failure. No
	// entry names a user, a folder, or the server's reply.
	t.Run("problem sources", func(t *testing.T) {
		h := newHarness(t, routes())
		h.createAccount(t, account)
		session := h.signIn(t, account)
		const (
			user   = "MARKER-USER-6b1a@example.test"
			folder = "MARKER-FOLDER-2c7e"
			reply  = "MARKER-REPLY-9d2e"
		)
		failingSince, unavailableSince := testNow.Add(-30*time.Minute), testNow.Add(-50*time.Minute)
		for _, statement := range []string{
			fmt.Sprintf(`INSERT INTO imap_source (id, name, host, port, security, user_name, user_key, sealed_password, created_at,
			             failed_attempts, failing_since, last_failure_category, last_failure_at, last_server_reply)
			 VALUES (3, 'Anna', 'imap.example.test', 993, 'tls', '%[1]s', lower('%[1]s'), x'00', 0, 3, %[2]d, 'timed_out', %[2]d, '%[3]s')`,
				user, failingSince.UnixMilli(), reply),
			fmt.Sprintf(`INSERT INTO imap_source (id, name, host, port, security, user_name, user_key, sealed_password, created_at)
			 VALUES (5, 'Office', 'imap.example.test', 993, 'tls', 'office-%[1]s', lower('office-%[1]s'), x'00', 0),
			        (7, 'Healthy', 'imap.example.test', 993, 'tls', 'ok-%[1]s', lower('ok-%[1]s'), x'00', 0)`, user),
			fmt.Sprintf(`INSERT INTO imap_folder (id, source_id, name, chosen, unavailable_since)
			 VALUES (1, 3, '%[1]s', 1, NULL), (2, 5, '%[1]s', 1, %[2]d), (3, 7, '%[1]s', 1, NULL)`, folder, unavailableSince.UnixMilli()),
		} {
			if _, err := h.db.Writer.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}

		response, body := h.do(t, http.MethodGet, "/api/status", session)

		assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{
			"started_at": %[1]q,
			%[4]s,
			"search": %[5]s,
			"license": null, "recovery": null,
			"sources": [
				{"id": 3, "name": "Anna", "category": "timed_out", "since": %[2]q, "failed_attempts": 3},
				{"id": 5, "name": "Office", "category": "folder_unavailable", "since": %[3]q, "failed_attempts": null}
			],
			`+noDeliveries+`,
			`+noFindings+`,
			"failures": []
		}`, testTime, formatTime(failingSince), formatTime(unavailableSince), noMessages, idleSearch))
		for _, marker := range []string{"MARKER-USER", folder, reply} {
			if strings.Contains(strings.ToUpper(body), marker) {
				t.Errorf("the status holds %s: %s", marker, body)
			}
		}
	})

	t.Run("empty lists are empty arrays", func(t *testing.T) {
		h := newHarness(t, routes())
		h.createAccount(t, account)
		session := h.signIn(t, account)
		h.status.RecordRecovery(opstatus.RecoveryResult{FinishedAt: testNow})

		response, body := h.do(t, http.MethodGet, "/api/status", session)

		assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{
			"started_at": %[1]q,
			%[2]s,
			"search": %[3]s,
			"license": null, "recovery": {"finished_at": %[1]q, "temp_files_removed": 0, "temp_files_not_removed": 0, "unreferenced_found": 0},
			"sources": [], `+noDeliveries+`,
			`+noFindings+`,
			"failures": []
		}`, testTime, noMessages, idleSearch))
	})

	// Contract: recovery holds what startup found, and unreferenced is the
	// current list, which shrinks as files are imported again.
	t.Run("what recovery found stays, and the current list shrinks", func(t *testing.T) {
		h := newHarness(t, routes())
		h.createAccount(t, account)
		session := h.signIn(t, account)

		content := mail("unreferenced")
		hash := testutil.SHA256Hex(content)
		h.writeBlob(t, hash, content)
		if err := os.WriteFile(filepath.Join(h.dataDir, "tmp", "up-left-behind"), []byte("Subject: partial"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := h.archive.Recover(context.Background()); err != nil {
			t.Fatalf("Recover: %v", err)
		}
		recovery := fmt.Sprintf(`{"finished_at": %q, "temp_files_removed": 1, "temp_files_not_removed": 0, "unreferenced_found": 1}`, testTime)

		response, body := h.do(t, http.MethodGet, "/api/status", session)
		assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{
			"started_at": %q,
			%s,
			"search": %s,
			"license": null, "recovery": %s,
			"sources": [], `+noDeliveries+`,
			"integrity": `+notChecked+`,
			"unreferenced_total": 1,
			"unreferenced": [{"content_hash": %q, "size": %d}],
			"missing_original_total": 0,
			"damaged_original_total": 0,
			"failures": []
		}`, testTime, noMessages, idleSearch, recovery, hash, len(content)))
		// The unreferenced original, and search, which never started.
		response, body = h.do(t, http.MethodGet, "/api/session", session)
		assertJSONResponse(t, response, body, http.StatusOK, `{"problem_count":2,"expires_in":43200}`)

		response, body = h.send(t, http.MethodPost, "/api/imports", bytes.NewReader(content), session)
		if response.StatusCode != http.StatusCreated {
			t.Fatalf("import = %d %s, want 201", response.StatusCode, body)
		}

		response, body = h.do(t, http.MethodGet, "/api/status", session)
		assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{
			"started_at": %q,
			%s,
			"search": %s,
			"license": null, "recovery": %s,
			"sources": [], `+noDeliveries+`,
			`+noFindings+`,
			"failures": []
		}`, testTime, messageCounts(1, "null", 0, 1, 0, 0), idleSearch, recovery))
		response, body = h.do(t, http.MethodGet, "/api/session", session)
		assertJSONResponse(t, response, body, http.StatusOK, `{"problem_count":1,"expires_in":43200}`)
	})

	// Messages waiting to be read again keep their results meanwhile, so they
	// aren't a problem.
	t.Run("messages waiting to be read again", func(t *testing.T) {
		h := newHarness(t, routes())
		h.createAccount(t, account)
		session := h.signIn(t, account)
		first := h.importMail(t, session, mail("first"), "first.eml")
		second := h.importMail(t, session, mail("second"), "second.eml")
		h.recordProcessed(t, first, archive.ProcessingResult{State: archive.Processed, ListDate: testNow, Summary: &archive.Summary{}})
		h.recordProcessed(t, second, unreadable())
		if _, err := h.db.Writer.Exec("INSERT INTO reread (message_id) VALUES (?), (?)", first, second); err != nil {
			t.Fatal(err)
		}

		response, body := h.do(t, http.MethodGet, "/api/status", session)
		assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{
			"started_at": %q, %s, "search": %s,
			"license": null, "recovery": null, "sources": [], `+noDeliveries+`, `+noFindings+`, "failures": []
		}`, testTime, messageCounts(2, "null", 1, 0, 2, 0),
			strings.Replace(idleSearch, `"waiting": 0`, `"waiting": 2`, 1)))
		// Search, which never started, is the only problem.
		response, body = h.do(t, http.MethodGet, "/api/session", session)
		assertJSONResponse(t, response, body, http.StatusOK, `{"problem_count":1,"expires_in":43200}`)
	})

	// Contract: a message that couldn't be read counts under archive only,
	// and the number indexed is unknown while search is unavailable.
	t.Run("message counts", func(t *testing.T) {
		h := newHarness(t, routes())
		h.createAccount(t, account)
		session := h.signIn(t, account)
		var ids []int64
		for _, subject := range []string{"unreadable", "read", "waiting"} {
			ids = append(ids, h.importMail(t, session, mail(subject), subject+".eml"))
		}
		h.recordProcessed(t, ids[0], unreadable())
		h.recordProcessed(t, ids[1], archive.ProcessingResult{State: archive.Processed, ListDate: testNow, Summary: &archive.Summary{}})

		response, body := h.do(t, http.MethodGet, "/api/status", session)

		assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{
			"started_at": %q, %s, "search": %s,
			"license": null, "recovery": null, "sources": [], `+noDeliveries+`, `+noFindings+`, "failures": []
		}`, testTime, messageCounts(3, "null", 1, 1, 0, 0),
			strings.Replace(idleSearch, `"waiting": 0`, `"waiting": 2`, 1)))
	})

	// No endpoint here changes the archive.
	t.Run("reading the status changes nothing", func(t *testing.T) {
		h := newHarness(t, routes())
		h.createAccount(t, account)
		session := h.signIn(t, account)
		response, body := h.send(t, http.MethodPost, "/api/imports", bytes.NewReader(mail("kept")), session)
		if response.StatusCode != http.StatusCreated {
			t.Fatalf("import = %d %s, want 201", response.StatusCode, body)
		}
		h.status.AddUnreferenced(opstatus.UnreferencedOriginal{ContentHash: testutil.SHA256Hex([]byte("kept off the list")), Size: 1})
		h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.StorageFull})
		before := h.counts(t)

		response, body = h.do(t, http.MethodGet, "/api/status", session)

		if response.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/status = %d %s, want 200", response.StatusCode, body)
		}
		if after := h.counts(t); after != before {
			t.Errorf("the archive went from %+v to %+v", before, after)
		}
		if got := h.status.ProblemCount(); got != 2 {
			t.Errorf("problem count = %d, want the 2 seeded problems", got)
		}
	})
}

// The count is failures plus unreferenced originals, plus one here for
// search, which never starts in this harness.
func TestProblemCountAddsFailuresAndUnreferenced(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")

	assertCount := func(t *testing.T, want string) {
		t.Helper()
		response, body := h.do(t, http.MethodGet, "/api/session", session)
		assertJSONResponse(t, response, body, http.StatusOK, want)
	}

	assertCount(t, `{"problem_count":1,"expires_in":43200}`)

	h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.StorageFull})
	h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.TempFileNotRemoved})
	assertCount(t, `{"problem_count":3,"expires_in":43200}`)

	first := testutil.SHA256Hex([]byte("first"))
	for _, hash := range []string{first, testutil.SHA256Hex([]byte("second")), testutil.SHA256Hex([]byte("third"))} {
		h.status.AddUnreferenced(opstatus.UnreferencedOriginal{ContentHash: hash, Size: 1})
	}
	assertCount(t, `{"problem_count":6,"expires_in":43200}`)

	h.status.RemoveUnreferenced(first)
	assertCount(t, `{"problem_count":5,"expires_in":43200}`)
}

// The status says what the program's license is good for, and the problem count
// adds one while someone has to act on it. Days left are 0 on the last day, so
// the field has to be there then.
func TestStatusShowsTheLicense(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		license LicenseStatus
		want    string
		problem bool
	}{
		{"none", LicenseStatus{State: LicenseNone}, `{"state":"none"}`, false},
		{"rejected", LicenseStatus{State: LicenseRejected}, `{"state":"rejected"}`, true},
		{"valid", LicenseStatus{State: LicenseValid, Expires: "2027-12-31"}, `{"state":"valid","expires":"2027-12-31"}`, false},
		{"expiring", LicenseStatus{State: LicenseExpiring, Expires: "2027-12-31", DaysLeft: 18}, `{"state":"expiring","expires":"2027-12-31","days_left":18}`, true},
		{"expiring today", LicenseStatus{State: LicenseExpiring, Expires: "2027-12-31"}, `{"state":"expiring","expires":"2027-12-31","days_left":0}`, true},
		{"expired", LicenseStatus{State: LicenseExpired, Expires: "2027-12-31"}, `{"state":"expired","expires":"2027-12-31"}`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHarnessWith(t, routes(), harnessOptions{license: func() LicenseStatus { return tt.license }})
			h.createAccount(t, "admin@example.test")
			session := h.signIn(t, "admin@example.test")

			response, body := h.do(t, http.MethodGet, "/api/status", session)
			assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{
				"started_at": %q, %s, "search": %s, "license": %s,
				"recovery": null, "sources": [], `+noDeliveries+`, `+noFindings+`, "failures": []
			}`, testTime, noMessages, idleSearch, tt.want))

			// Search, which never starts in this harness, is the other problem.
			count := 1
			if tt.problem {
				count = 2
			}
			response, body = h.do(t, http.MethodGet, "/api/session", session)
			assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{"problem_count":%d,"expires_in":43200}`, count))
		})
	}
}

// integrityAnswer is the integrity object in the form the contract gives it.
type integrityAnswer struct {
	State          string  `json:"state"`
	StartedAt      *string `json:"started_at"`
	Checked        *int64  `json:"checked"`
	Total          *int64  `json:"total"`
	LastFinishedAt *string `json:"last_finished_at"`
	StoppedAt      *string `json:"stopped_at"`
	StopCause      *string `json:"stop_cause"`
}

// integrity reads the integrity object of GET /api/status.
func (h *harness) integrity(t *testing.T, session func(*http.Request)) integrityAnswer {
	t.Helper()
	response, body := h.do(t, http.MethodGet, "/api/status", session)
	var status struct {
		Integrity integrityAnswer `json:"integrity"`
	}
	if err := json.Unmarshal([]byte(body), &status); err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/status = %d %s", response.StatusCode, body)
	}
	return status.Integrity
}

// The check goes from not run to running, finished, running again, and
// stopped. A start while one runs answers with that one.
func TestIntegrityCheckRoute(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	kept, missing := mail("kept"), mail("missing")
	h.importMail(t, session, kept, "kept.eml")
	id := h.importMail(t, session, missing, "missing.eml")
	hash := testutil.SHA256Hex(missing)
	if err := os.Remove(h.blobFile(hash)); err != nil {
		t.Fatal(err)
	}
	start := func(status int, want string) {
		t.Helper()
		response, body := h.send(t, http.MethodPost, "/api/integrity/check", nil, session)
		assertJSONResponse(t, response, body, status, `{"integrity":`+want+`}`)
	}

	// A download finds the original missing before the check does.
	response, body := h.do(t, http.MethodGet, fmt.Sprintf("/api/messages/%d/original", id), session)
	assertJSONResponse(t, response, body, http.StatusNotFound, `{"error":"stored_original_missing"}`)

	running := fmt.Sprintf(`{
		"state": "running", "started_at": %q, "checked": 0, "total": 2,
		"last_finished_at": null, "stopped_at": null, "stop_cause": null,
		"counts": {"missing_original": 0, "damaged_original": 0, "unreferenced_original": 0, "catalog_damaged": 0}
	}`, testTime)
	// Nothing carries out checks yet, so the first one is still at its start.
	start(http.StatusAccepted, running)
	start(http.StatusOK, running)

	h.clock.Advance(20 * time.Minute)
	stop := background(t, h.archive.RunIntegrityChecks)
	waitFor(t, "the finished check", func() bool { return h.integrity(t, session).State == "finished" })
	stop()
	const counts = `{"missing_original": 1, "damaged_original": 0, "unreferenced_original": 0, "catalog_damaged": 0}`
	response, body = h.do(t, http.MethodGet, "/api/status", session)
	assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{
		"started_at": %[1]q,
		%[8]s,
		"search": %[3]s,
		"integrity": {
			"state": "finished", "started_at": null, "checked": null, "total": null,
			"last_finished_at": %[2]q, "stopped_at": null, "stop_cause": null, "counts": %[4]s
		},
		"license": null, "recovery": null,
		"sources": [], `+noDeliveries+`,
		"unreferenced_total": 0,
		"unreferenced": [],
		"missing_original_total": 1,
		"damaged_original_total": 0,
		"failures": [
			{"at": %[2]q, "category": "stored_original_missing", "message_id": %[5]d, "captured_at": %[1]q, "size": %[6]d,
				"content_hash": %[7]q, "restored": false, "repeats": 1, "last_at": %[2]q}
		]
	}`, testTime, testNowPlus20min, idleSearch, counts, id, len(missing), hash, messageCounts(2, "null", 0, 2, 0, 0)))
	// The message the download and the check both found counts once. Search,
	// which never started, is the other problem.
	response, body = h.do(t, http.MethodGet, "/api/session", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"problem_count":2,"expires_in":42000}`)

	// The next check runs beside the finished one's result, and stops.
	start(http.StatusAccepted, fmt.Sprintf(`{
		"state": "running", "started_at": %[1]q, "checked": 0, "total": 2,
		"last_finished_at": %[1]q, "stopped_at": null, "stop_cause": null, "counts": %[2]s
	}`, testNowPlus20min, counts))
	if err := os.RemoveAll(filepath.Join(h.dataDir, "blobs")); err != nil {
		t.Fatal(err)
	}
	background(t, h.archive.RunIntegrityChecks)
	waitFor(t, "the stopped check", func() bool { return h.integrity(t, session).State == "stopped" })
	got := h.integrity(t, session)
	if got.StartedAt != nil || got.Checked != nil || got.Total != nil {
		t.Errorf("a stopped check shows progress: %+v", got)
	}
	for name, field := range map[string]struct {
		got  *string
		want string
	}{
		"last_finished_at": {got.LastFinishedAt, testNowPlus20min},
		"stopped_at":       {got.StoppedAt, testNowPlus20min},
		"stop_cause":       {got.StopCause, "storage_unreadable"},
	} {
		if field.got == nil || *field.got != field.want {
			t.Errorf("%s = %v, want %s", name, field.got, field.want)
		}
	}
}

// The status lists at most 100 findings and counts all of them. Other
// failures are listed besides.
func TestStatusCapsFindings(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.StorageFull})
	h.status.StartIntegrityCheck(0)
	for i := range 150 {
		h.status.AddIntegrityFinding(opstatus.IntegrityFinding{Category: opstatus.OriginalUnreferenced, Size: 1, ContentHash: fmt.Sprintf("%064d", i)})
	}
	captured := testNow
	for i := range int64(60) {
		id := i + 1
		category := opstatus.StoredOriginalMissing
		if i%2 == 1 {
			category = opstatus.StoredOriginalDamaged
		}
		h.status.AddIntegrityFinding(opstatus.IntegrityFinding{
			Category: category, MessageID: &id, CapturedAt: &captured, Size: 1, ContentHash: fmt.Sprintf("%064d", 1000+i),
		})
	}
	h.status.FinishIntegrityCheck(true)

	response, body := h.do(t, http.MethodGet, "/api/status", session)
	var status struct {
		UnreferencedTotal    int               `json:"unreferenced_total"`
		Unreferenced         []json.RawMessage `json:"unreferenced"`
		MissingOriginalTotal int               `json:"missing_original_total"`
		DamagedOriginalTotal int               `json:"damaged_original_total"`
		Failures             []struct {
			Category string `json:"category"`
		} `json:"failures"`
	}
	if err := json.Unmarshal([]byte(body), &status); err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/status = %d %s", response.StatusCode, body)
	}
	listed := map[string]int{}
	for _, failure := range status.Failures {
		listed[failure.Category]++
	}
	want := map[string]int{"storage_full": 1, "catalog_damaged": 1, "stored_original_missing": 30, "stored_original_damaged": 30}
	if !maps.Equal(listed, want) || len(status.Unreferenced) != 100-61 {
		t.Errorf("the status lists %v and %d unreferenced originals, want %v and 39", listed, len(status.Unreferenced), want)
	}
	if status.UnreferencedTotal != 150 || status.MissingOriginalTotal != 30 || status.DamagedOriginalTotal != 30 {
		t.Errorf("totals = %d unreferenced, %d missing, %d damaged; want 150, 30, 30",
			status.UnreferencedTotal, status.MissingOriginalTotal, status.DamagedOriginalTotal)
	}
	// 210 originals, the catalog, the full storage, and search, which never
	// started.
	response, body = h.do(t, http.MethodGet, "/api/session", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"problem_count":213,"expires_in":43200}`)
}

// Contract: the problem count adds one for each problem source on the status
// screen, however many problems the source has. Search, which never starts
// in this harness, adds one more.
func TestProblemCountAddsProblemSources(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.StorageFull})

	for _, statement := range []string{
		// A failing source with an unavailable folder and a waiting message
		// counts once.
		`INSERT INTO imap_source (id, name, host, port, security, user_name, user_key, sealed_password, created_at,
		                          failed_attempts, failing_since, last_failure_category, last_failure_at)
		 VALUES (3, 'Anna', 'imap.example.test', 993, 'tls', 'anna@example.test', 'anna@example.test', x'00', 0,
		         2, 0, 'server_error', 0)`,
		`INSERT INTO imap_source (id, name, host, port, security, user_name, user_key, sealed_password, created_at)
		 VALUES (5, 'Office', 'imap.example.test', 993, 'tls', 'office@example.test', 'office@example.test', x'00', 0),
		        (7, 'Healthy', 'imap.example.test', 993, 'tls', 'ok@example.test', 'ok@example.test', x'00', 0)`,
		`INSERT INTO imap_folder (id, source_id, name, chosen, uid_validity, unavailable_since)
		 VALUES (1, 3, 'INBOX', 1, 7, 0), (2, 5, 'INBOX', 1, 7, NULL), (3, 7, 'INBOX', 1, 7, NULL)`,
		`INSERT INTO imap_message_problem (folder_id, uid_validity, uid, kind, recorded_at)
		 VALUES (1, 7, 1, 'waiting_for_retry', 0), (2, 7, 1, 'waiting_for_retry', 0), (3, 7, 1, 'too_large', 0)`,
	} {
		if _, err := h.db.Writer.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}

	response, body := h.do(t, http.MethodGet, "/api/session", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"problem_count":4,"expires_in":43200}`)
}

// Contract: the status lists the quiet sources, the refusals by reason and
// source, the connections turned away, a certificate that can't be used, and
// one that expires soon. The problem count adds each of them once, except
// connections turned away.
func TestStatusSMTP(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	certFile, keyFile := filepath.Join(t.TempDir(), "cert.pem"), filepath.Join(t.TempDir(), "key.pem")
	// A certificate holds whole seconds.
	expiresAt := testNow.Add(30 * time.Hour).Truncate(time.Second)
	testutil.WriteCertificate(t, certFile, keyFile, testNow, expiresAt)
	h := newHarnessWith(t, routes(), harnessOptions{smtpCertFile: certFile, smtpKeyFile: keyFile})
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	silent := h.addSMTPSource(t, session, `{"name":"Silent","networks":["192.0.2.1"]}`)
	exchange := h.addSMTPSource(t, session, `{"name":"Exchange","networks":["192.0.2.1"]}`)
	h.clock.Advance(time.Hour)
	h.deliver(t, mail("one"), "", exchange)
	h.clock.Advance(day)
	// The session ended meanwhile.
	session = h.signIn(t, "admin@example.test")
	branch := h.addSMTPSource(t, session, `{"name":"Branch <b>","networks":["198.51.100.7"]}`)

	allowed := netip.MustParseAddr("192.0.2.1")
	h.intake.Accepts(strings.Repeat("a", 26), allowed)
	h.intake.Accepts(branch.Address, allowed)
	h.clock.Advance(time.Minute)
	h.intake.Accepts(strings.Repeat("a", 26), allowed)
	h.intake.Refused(smtpserver.TooManyConnections, nil)
	h.intake.Allows(netip.MustParseAddr("203.0.113.9"))
	h.intake.Allows(netip.MustParseAddr("2001:db8::9"))
	if err := os.Remove(certFile); err != nil {
		t.Fatal(err)
	}

	response, body := h.do(t, http.MethodGet, "/api/status", session)
	var status struct {
		SMTP json.RawMessage `json:"smtp"`
	}
	if err := json.Unmarshal([]byte(body), &status); err != nil {
		t.Fatalf("GET /api/status = %d %s", response.StatusCode, body)
	}
	assertJSONResponse(t, response, string(status.SMTP), http.StatusOK, fmt.Sprintf(`{
		"intake": "listening",
		"quiet": [
			{"id": %d, "name": "Exchange", "last_delivery_at": %[2]q, "since": %[2]q},
			{"id": %d, "name": "Silent", "last_delivery_at": null, "since": %[4]q}
		],
		"refused": [
			{"reason": "unknown_address", "source_id": null, "source_name": null, "count": 2, "last_at": %[5]q},
			{"reason": "network_not_allowed", "source_id": %[6]d, "source_name": "Branch <b>", "count": 1, "last_at": %[7]q}
		],
		"turned_away": {"count": 2, "last_at": %[5]q, "last_address": "2001:db8::9"},
		"certificate_problem": {"since": %[5]q},
		"certificate_expiry": {"expires_at": %[8]q, "expired": false}
	}`, exchange.ID, formatTime(testNow.Add(time.Hour)), silent.ID, testTime,
		formatTime(testNow.Add(day+time.Hour+time.Minute)), branch.ID, formatTime(testNow.Add(day+time.Hour)), formatTime(expiresAt)))
	for _, source := range []smtpSource{silent, exchange, branch} {
		if strings.Contains(body, source.Address) {
			t.Errorf("the status holds the address of source %d", source.ID)
		}
	}
	// Two quiet sources, two refusals, the certificate's files and its expiry,
	// and search, which never started. The session is a minute old.
	response, body = h.do(t, http.MethodGet, "/api/session", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"problem_count":7,"expires_in":43140}`)
}

// Mail stops while intake is off too, so its sources still turn quiet.
func TestStatusSMTPWhileOff(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{smtpOff: true})
	h.createAccount(t, "admin@example.test")
	if _, err := h.db.Writer.Exec("INSERT INTO smtp_source (id, name, address_key, created_at) VALUES (4, 'Postfix', 'abcdefghijklmnopqrstuvwxyz', ?)",
		testNow.Add(-24*time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	session := h.signIn(t, "admin@example.test")

	response, body := h.do(t, http.MethodGet, "/api/status", session)
	assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{
		"started_at": %q, %s, "search": %s, "license": null, "recovery": null, "sources": [],
		"smtp": {
			"intake": "off",
			"quiet": [{"id": 4, "name": "Postfix", "last_delivery_at": null, "since": %q}],
			"refused": [], "turned_away": null, "certificate_problem": null, "certificate_expiry": null
		},
		`+noFindings+`, "failures": []
	}`, testTime, noMessages, idleSearch, formatTime(testNow.Add(-24*time.Hour))))
	response, body = h.do(t, http.MethodGet, "/api/session", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"problem_count":2,"expires_in":43200}`)
}

// Search failures carry their detail. One that follows another of its
// category repeats it, and each repeat counts as a problem.
func TestStatusSearchFailures(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	signal, exitStatus := 9, 0
	generation, rebuild, first, last, free := int64(3), int64(4), int64(17), int64(40), int64(1536)<<20

	h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.SearchProcessStopped, Detail: &opstatus.Detail{Signal: &signal}})
	h.clock.Advance(20 * time.Minute)
	h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.SearchProcessStopped, Detail: &opstatus.Detail{Signal: &signal}})
	h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.SearchProcessDidNotStart, Detail: &opstatus.Detail{Cause: opstatus.CauseMissing}})
	h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.SearchProcessDidNotAnswer, Detail: &opstatus.Detail{Operation: opstatus.OperationSearch}})
	h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.IndexWriteFailed, Detail: &opstatus.Detail{
		GenerationID: &generation, FirstMessageID: &first, LastMessageID: &last, Cause: opstatus.CauseNoSpace,
	}})
	h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.IndexMaintenanceFailed, Detail: &opstatus.Detail{GenerationID: &generation}})
	h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.IndexNeedsRebuild, Detail: &opstatus.Detail{Cause: opstatus.CauseIndexMaintenanceFailed}})
	h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.LowDiskSpace, Detail: &opstatus.Detail{FreeBytes: &free}})
	h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.RebuildFailed, Detail: &opstatus.Detail{RebuildID: &rebuild, GenerationID: &generation}})
	h.status.RecordFailure(opstatus.FailureEvent{Category: opstatus.SearchProcessStopped, Detail: &opstatus.Detail{ExitStatus: &exitStatus}})

	response, body := h.do(t, http.MethodGet, "/api/status", session)
	assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{
		"started_at": %[1]q,
		%[3]s,
		"search": %[4]s,
		"license": null, "recovery": null,
		"sources": [], `+noDeliveries+`,
		`+noFindings+`,
		"failures": [
			{"at": %[1]q, "category": "search_process_stopped", "restored": false, "repeats": 2, "last_at": %[2]q, "detail": {"signal": 9}},
			{"at": %[2]q, "category": "search_process_did_not_start", "restored": false, "repeats": 1, "last_at": %[2]q, "detail": {"cause": "missing"}},
			{"at": %[2]q, "category": "search_process_did_not_answer", "restored": false, "repeats": 1, "last_at": %[2]q, "detail": {"operation": "search"}},
			{"at": %[2]q, "category": "index_write_failed", "restored": false, "repeats": 1, "last_at": %[2]q,
				"detail": {"generation_id": 3, "first_message_id": 17, "last_message_id": 40, "cause": "no_space"}},
			{"at": %[2]q, "category": "index_maintenance_failed", "restored": false, "repeats": 1, "last_at": %[2]q, "detail": {"generation_id": 3}},
			{"at": %[2]q, "category": "index_needs_rebuild", "restored": false, "repeats": 1, "last_at": %[2]q, "detail": {"cause": "index_maintenance_failed"}},
			{"at": %[2]q, "category": "low_disk_space", "restored": false, "repeats": 1, "last_at": %[2]q, "detail": {"free_bytes": 1610612736}},
			{"at": %[2]q, "category": "rebuild_failed", "restored": false, "repeats": 1, "last_at": %[2]q, "detail": {"rebuild_id": 4, "generation_id": 3}},
			{"at": %[2]q, "category": "search_process_stopped", "restored": false, "repeats": 1, "last_at": %[2]q, "detail": {"exit_status": 0}}
		]
	}`, testTime, testNowPlus20min, noMessages, idleSearch))

	// Ten failures, and search, which never started. The clock moved 20 minutes.
	response, body = h.do(t, http.MethodGet, "/api/session", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"problem_count":11,"expires_in":42000}`)
}

// The processing counts and the search object follow the archive and a real
// search module as it starts, pauses for low disk space, and rebuilds.
// Messages with processing problems never count as problems.
func TestStatusFollowsSearchAndProcessing(t *testing.T) {
	t.Parallel()
	const roomy = int64(41_234_567_890)
	disk := &fakeDisk{free: roomy}
	h := newHarnessWith(t, routes(), harnessOptions{search: testutil.SearchBinary(t), freeSpace: disk.read, holdSearch: true})
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	assertCount := func(t *testing.T, want int) {
		t.Helper()
		response, body := h.do(t, http.MethodGet, "/api/session", session)
		assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{"problem_count":%d,"expires_in":43200}`, want))
	}
	assertStatus := func(t *testing.T, messages, search, failures string) {
		t.Helper()
		response, body := h.do(t, http.MethodGet, "/api/status", session)
		assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(`{
			"started_at": %q, %s, "search": %s,
			"license": null, "recovery": null, "sources": [], `+noDeliveries+`, `+noFindings+`, "failures": %s
		}`, testTime, messages, search, failures))
	}
	processed := func(t *testing.T, n int64) {
		t.Helper()
		waitFor(t, fmt.Sprintf("%d messages processed", n), func() bool {
			highest, err := h.archive.HighestProcessedSeq(context.Background())
			return err == nil && highest == n
		})
	}
	indexing := func(t *testing.T, want search.IndexingState) {
		t.Helper()
		waitFor(t, "indexing "+string(want), func() bool { return h.search.State().Indexing == want })
	}

	// Before the first start, every processed message waits.
	h.importMail(t, session, plainFixture(t, "plain-text.eml"), "plan.eml")
	processed(t, 1)
	assertStatus(t, messageCounts(1, "null", 0, 0, 0, 0), `{
		"state": "unavailable", "next_start_at": null, "needs_rebuild": null, "restarts": 0,
		"indexing": {"state": "stopped", "waiting": 1, "done": null, "to_do": null, "free_bytes": null,
			"pause_below_bytes": 2147483648, "resume_at_bytes": 3221225472},
		"rebuild": null
	}`, `[]`)
	assertCount(t, 1)

	h.startSearch()
	indexing(t, search.IndexingUpToDate)
	h.importMail(t, session, brokenMail(), "broken.eml")
	processed(t, 2)
	waitFor(t, "the broken message indexed", func() bool {
		report, err := h.search.Report(context.Background())
		return err == nil && report.Waiting == 0 && report.State.Indexing == search.IndexingUpToDate
	})
	assertStatus(t, messageCounts(2, "2", 0, 0, 0, 1), `{
		"state": "available", "next_start_at": null, "needs_rebuild": null, "restarts": 0,
		"indexing": {"state": "up_to_date", "waiting": 0, "done": null, "to_do": null, "free_bytes": 41234567890,
			"pause_below_bytes": 2147483648, "resume_at_bytes": 3221225472},
		"rebuild": null
	}`, `[]`)
	assertCount(t, 0)

	// Low disk space pauses indexing, which counts besides its event.
	disk.set(1*gib, 1*gib)
	h.importMail(t, session, mail("Pause"), "pause.eml")
	processed(t, 3)
	indexing(t, search.IndexingPaused)
	lowDisk := fmt.Sprintf(`{"at": %q, "category": "low_disk_space", "restored": false, "repeats": 1, "last_at": %[1]q,
		"detail": {"free_bytes": 1073741824}}`, testTime)
	assertStatus(t, messageCounts(3, "2", 0, 0, 0, 1), `{
		"state": "available", "next_start_at": null, "needs_rebuild": null, "restarts": 0,
		"indexing": {"state": "paused", "waiting": 1, "done": null, "to_do": null, "free_bytes": 1073741824,
			"pause_below_bytes": 2147483648, "resume_at_bytes": 3221225472},
		"rebuild": null
	}`, "["+lowDisk+"]")
	assertCount(t, 2)

	disk.set(roomy, roomy)
	h.importMail(t, session, mail("Weiter"), "resume.eml")
	processed(t, 4)
	waitFor(t, "everything indexed", func() bool {
		report, err := h.search.Report(context.Background())
		return err == nil && report.Waiting == 0 && report.State.Indexing == search.IndexingUpToDate
	})
	assertCount(t, 1)

	// The rebuild's check reads plenty of space, and indexing then reads
	// too little, so the rebuild pauses before its first batch. Searches
	// still use the old index, so Indexed counts what that one holds.
	disk.set(roomy, 1*gib)
	response, body := h.send(t, http.MethodPost, "/api/search/rebuild", nil, session)
	assertJSONResponse(t, response, body, http.StatusAccepted,
		`{"rebuild":{"id":1,"started_at":`+quote(testTime)+`,"started_by":"admin@example.test"}}`)
	indexing(t, search.IndexingPaused)
	assertStatus(t, messageCounts(4, "4", 0, 0, 0, 1), fmt.Sprintf(`{
		"state": "available", "next_start_at": null, "needs_rebuild": null, "restarts": 0,
		"indexing": {"state": "paused", "waiting": 0, "done": 0, "to_do": 4, "free_bytes": 1073741824,
			"pause_below_bytes": 2147483648, "resume_at_bytes": 3221225472},
		"rebuild": {"id": 1, "started_at": %q, "started_by": "admin@example.test"}
	}`, testTime), "["+lowDisk+","+lowDisk+"]")
	assertCount(t, 3)
}

// Needs rebuild shows its cause and since when, and counts as a problem.
// Low disk space holds the first build, whose end would clear the mark.
func TestStatusNeedsRebuild(t *testing.T) {
	t.Parallel()
	disk := &fakeDisk{free: 1 * gib}
	h := newHarnessWith(t, routes(), harnessOptions{search: testutil.SearchBinary(t), freeSpace: disk.read, holdSearch: true})
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	h.importMail(t, session, plainFixture(t, "plain-text.eml"), "plan.eml")
	waitFor(t, "the message processed", func() bool {
		highest, err := h.archive.HighestProcessedSeq(context.Background())
		return err == nil && highest == 1
	})
	since := testNow.Add(-time.Hour)
	if _, err := h.db.Writer.Exec("INSERT INTO search_needs_rebuild (id, category, since) VALUES (1, 'index_damaged', ?)", since.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	h.startSearch()
	waitFor(t, "needs rebuild with low disk space", func() bool {
		return h.search.State().Search == search.SearchNeedsRebuild && len(h.status.Snapshot().Failures) == 1
	})

	response, body := h.do(t, http.MethodGet, "/api/status", session)
	var status struct {
		Archive json.RawMessage `json:"archive"`
		Search  struct {
			State        string          `json:"state"`
			NeedsRebuild json.RawMessage `json:"needs_rebuild"`
			Indexing     struct {
				State string `json:"state"`
			} `json:"indexing"`
		} `json:"search"`
	}
	if err := json.Unmarshal([]byte(body), &status); err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/status = %d %s", response.StatusCode, body)
	}
	if status.Search.State != "needs_rebuild" || status.Search.Indexing.State != "stopped" {
		t.Errorf("search %+v, want needs_rebuild with indexing stopped", status.Search)
	}
	if want := `{"captured":1,"indexed":null,"unreadable":0}`; string(status.Archive) != want {
		t.Errorf("archive = %s, want %s", status.Archive, want)
	}
	want := fmt.Sprintf(`{"cause":"index_damaged","since":%q}`, formatTime(since))
	if string(status.Search.NeedsRebuild) != want {
		t.Errorf("needs_rebuild = %s, want %s", status.Search.NeedsRebuild, want)
	}
	// Needs rebuild, and the low disk space event. Indexing shows Stopped,
	// not Paused, so the pause adds nothing.
	response, body = h.do(t, http.MethodGet, "/api/session", session)
	assertJSONResponse(t, response, body, http.StatusOK, `{"problem_count":2,"expires_in":43200}`)
}

// While the program can't start, the status says when the next start is, and
// each failed start counts.
func TestStatusNextStart(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{search: filepath.Join(t.TempDir(), "mailarkiv-search")})
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	waitFor(t, "a next start", func() bool {
		report, err := h.search.Report(context.Background())
		return err == nil && report.NextStartAt != nil
	})

	response, body := h.do(t, http.MethodGet, "/api/status", session)
	var status struct {
		Search struct {
			State       string  `json:"state"`
			NextStartAt *string `json:"next_start_at"`
		} `json:"search"`
		Failures []struct {
			Category string            `json:"category"`
			Repeats  int               `json:"repeats"`
			Detail   map[string]string `json:"detail"`
		} `json:"failures"`
	}
	if err := json.Unmarshal([]byte(body), &status); err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/status = %d %s", response.StatusCode, body)
	}
	if status.Search.State != "unavailable" || status.Search.NextStartAt == nil {
		t.Fatalf("search %+v, want unavailable with a next start", status.Search)
	}
	// The harness clock stands still, so each wait starts at testNow.
	if next, err := time.Parse(time.RFC3339Nano, *status.Search.NextStartAt); err != nil || !next.After(testNow) {
		t.Errorf("next_start_at %s, want a time after %s", *status.Search.NextStartAt, testTime)
	}
	if len(status.Failures) != 1 || status.Failures[0].Category != "search_process_did_not_start" ||
		status.Failures[0].Detail["cause"] != "missing" {
		t.Fatalf("failures %+v, want one search_process_did_not_start with cause missing", status.Failures)
	}
	response, body = h.do(t, http.MethodGet, "/api/session", session)
	var count struct {
		ProblemCount int `json:"problem_count"`
	}
	if err := json.Unmarshal([]byte(body), &count); err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/session = %d %s", response.StatusCode, body)
	}
	// Repeats can grow between the two reads, never shrink.
	if count.ProblemCount < status.Failures[0].Repeats+1 {
		t.Errorf("problem_count %d, want at least the %d failed starts and 1 for Unavailable", count.ProblemCount, status.Failures[0].Repeats)
	}
}

// From the deletion on, neither the log nor Status discloses the message's
// subject, body, sender, file name, content hash or the path of its
// original, nor a request key: not for a rolled-back attempt, not while
// cleanup fails and waits, and not once it finishes.
func TestDeletionDisclosesNothing(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{search: testutil.SearchBinary(t)})
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	const (
		subject    = "MARKER-SUBJECT-7a1"
		word       = "markerbody7a1"
		address    = "marker-7a1@example.test"
		fileName   = "MARKER-FILE-7a1.eml"
		key        = "MARKER-KEY-7a1-accepted"
		rolledBack = "MARKER-KEY-7a1-rolled-back"
	)
	content := []byte("From: Marker <" + address + ">\r\nTo: admin@example.test\r\nSubject: " + subject + "\r\n\r\n" + word + "\r\n")
	_, body := h.send(t, http.MethodPost, "/api/imports", bytes.NewReader(content), both(session, withFileName(fileName)))
	id := messageID(t, body)
	waitFor(t, "the message in the index", func() bool {
		response, body := h.send(t, http.MethodPost, "/api/search", strings.NewReader(searchBody(word, 1)), session)
		return response.StatusCode == http.StatusOK && strings.Contains(body, `"total":1,"not_included":0`)
	})
	hash := testutil.SHA256Hex(content)
	original := h.blobFile(hash)
	private := []string{subject, word, address, fileName, key, rolledBack, hash, hash[:12], original, filepath.Dir(original), h.dataDir}
	logBefore := len(h.log.String())
	assertPrivate := func(what, text string) {
		t.Helper()
		for _, value := range private {
			if strings.Contains(text, value) {
				t.Errorf("%s holds %q:\n%s", what, value, text)
			}
		}
	}

	if _, err := h.db.Writer.Exec("CREATE TRIGGER hold BEFORE DELETE ON message BEGIN SELECT RAISE(ABORT, 'held'); END"); err != nil {
		t.Fatal(err)
	}
	response, body := h.send(t, http.MethodPost, deletePath(id), strings.NewReader(deleteBody(rolledBack)), session)
	assertJSONResponse(t, response, body, http.StatusInternalServerError, `{"error":"catalog_write_failed"}`)
	if _, err := h.db.Writer.Exec("DROP TRIGGER hold"); err != nil {
		t.Fatal(err)
	}

	// A directory at the original's path can't be unlinked, by root either.
	saved := filepath.Join(t.TempDir(), "saved")
	if err := os.Rename(original, saved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(original, 0o700); err != nil {
		t.Fatal(err)
	}
	response, body = h.send(t, http.MethodPost, deletePath(id), strings.NewReader(deleteBody(key)), session)
	assertJSONResponse(t, response, body, http.StatusAccepted, deletedSnapshot(key, id))
	var status string
	waitFor(t, "a failed cleanup in Status", func() bool {
		_, status = h.do(t, http.MethodGet, "/api/status", session)
		return strings.Contains(status, `"cleanup_failures":1,"pending_deletions":1`)
	})
	assertPrivate("Status while cleanup fails", status)
	assertPrivate("the log while cleanup fails", h.log.String()[logBefore:])

	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, original); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(time.Minute)
	// A capture wakes processing, which runs the cleanup again.
	h.importMail(t, session, mail("Wake"), "wake.eml")
	waitFor(t, "the finished deletion", func() bool {
		_, body := h.do(t, http.MethodGet, "/api/operations/"+key, session)
		return strings.Contains(body, `"done":1`)
	})
	_, status = h.do(t, http.MethodGet, "/api/status", session)
	if strings.Contains(status, "pending_deletions") || strings.Contains(status, "cleanup_failures") {
		t.Errorf("Status after the deletion = %s, want no deletion counts", status)
	}
	assertPrivate("Status after the deletion", status)
	assertPrivate("the log of the deletion", h.log.String()[logBefore:])
}
