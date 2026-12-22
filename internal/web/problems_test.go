package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

func text(s string) *string { return &s }

// Contract: GET /api/processing-problems answers as GET /api/messages does,
// with only the rows processed with problems or that couldn't be read, in the
// list's order.
func TestListProcessingProblems(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")

	read := mail("Gelesen")
	broken := mail("Kaputt")
	partly := mail("Teilweise")
	waiting := mail("Wartet")
	readID := h.importMail(t, session, read, "gelesen.eml")
	brokenID := h.importMail(t, session, broken, "kaputt.eml")
	partlyID := h.importMail(t, session, partly, "teilweise.eml")
	h.importMail(t, session, waiting, "wartet.eml")

	h.recordProcessed(t, readID, archive.ProcessingResult{
		State: archive.Processed, ListDate: testNow.Add(time.Hour),
		Summary: &archive.Summary{SenderAddress: text("sender@example.test"), Subject: text("Gelesen")},
	})
	h.recordProcessed(t, brokenID, unreadable())
	h.recordProcessed(t, partlyID, archive.ProcessingResult{
		State:    archive.ProcessedWithProblems,
		ListDate: time.Date(2026, 11, 2, 8, 14, 55, 0, time.UTC),
		Summary: &archive.Summary{
			SenderName: text("Anna Schmidt"), SenderAddress: text("anna@example.com"), MoreSenders: 2,
			Subject: text("Teilweise"), DateHeader: text("Mon, 02 Nov 2026 09:14:55 +0100"), HasAttachments: true,
		},
		Problems: []archive.Problem{{Position: "2", DeclaredType: text("application/pdf"), Kind: "invalid_encoding"}},
	})

	// The unreadable message keeps its first archive time, which is newer
	// than the other's Date header.
	firstPage := `{"items":[` +
		summaryLessRow("unreadable", brokenID, broken, testTime, 1, importEntry(testTime, "admin@example.test", `"kaputt.eml"`)) + "," +
		fmt.Sprintf(`{"id":%d,"content_hash":%q,"size":%d,"processing":"processed_with_problems",`+
			`"list_date":"2026-11-02T08:14:55.000Z","list_date_is_archive_time":false,`+
			`"sender":{"name":"Anna Schmidt","address":"anna@example.com","more":2},"subject":"Teilweise",`+
			`"has_attachments":true,"observation_count":1,"latest":%s}`,
			partlyID, testutil.SHA256Hex(partly), len(partly), importEntry(testTime, "admin@example.test", `"teilweise.eml"`)) +
		`],"page":1,"page_size":50,"total":2}`

	for _, tt := range []struct {
		name   string
		query  string
		status int
		want   string
	}{
		{"no page", "", http.StatusOK, firstPage},
		{"page 1", "?page=1", http.StatusOK, firstPage},
		{"page past the end", "?page=2", http.StatusOK, `{"items":[],"page":2,"page_size":50,"total":2}`},
		{"word", "?page=abc", http.StatusBadRequest, `{"error":"bad_page"}`},
		{"page 0", "?page=0", http.StatusBadRequest, `{"error":"bad_page"}`},
		{"two pages", "?page=1&page=2", http.StatusBadRequest, `{"error":"bad_page"}`},
		{"too large for a number", "?page=99999999999999999999", http.StatusBadRequest, `{"error":"bad_page"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			response, body := h.do(t, http.MethodGet, "/api/processing-problems"+tt.query, session)
			assertJSONResponse(t, response, body, tt.status, tt.want)
		})
	}

}

func TestProblemOperations(t *testing.T) {
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	id := h.importMail(t, session, mail("Broken"), "broken.eml")
	h.recordProcessed(t, id, unreadable())
	post := func(action string, want int, ids ...int64) string {
		t.Helper()
		res, body := h.send(t, "POST", "/api/processing-problems/"+action, strings.NewReader(exportBody(ids...)), session)
		if res.StatusCode != want {
			t.Fatalf("%s = %d %s", action, res.StatusCode, body)
		}
		return body
	}
	if body := post("delete", 409, id, 999); !strings.Contains(body, `"removed_ids":[999]`) {
		t.Fatal(body)
	}
	started := h.startExport(t, session, id)
	post("delete", 409, id)
	h.fetchExport(t, session, started)
	body := post("delete", 202, id)
	var op operationJSON
	if err := json.Unmarshal([]byte(body), &op); err != nil || op.ID == "" || op.Total != 1 || op.Action != string(archive.Delete) {
		t.Fatal(body)
	}
	res, snapshot := h.do(t, http.MethodGet, "/api/operations/"+op.ID, session)
	assertJSONResponse(t, res, snapshot, http.StatusOK, body)
	post("retry", 409, id)
}

func TestOperationProgress(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	h.createAccount(t, "other@example.test")
	owner := h.signIn(t, "admin@example.test")
	other := h.signIn(t, "other@example.test")

	for _, action := range []string{"retry", "delete"} {
		t.Run(action, func(t *testing.T) {
			id := h.importMail(t, owner, mail(action), action+".eml")
			h.recordProcessed(t, id, unreadable())
			key := "saved-operation-key-" + action
			request := fmt.Sprintf(`{"request_id":%q,"message_ids":[%d]}`, key, id)
			res, body := h.send(t, http.MethodPost, "/api/processing-problems/"+action, strings.NewReader(request), owner)
			if res.StatusCode != http.StatusAccepted {
				t.Fatalf("start %s = %d %s", action, res.StatusCode, body)
			}

			// Deletion already removed the message. Finish the retry so
			// neither target still appears on Processing problems.
			done := 0
			if action == "retry" {
				result := archive.ProcessingResult{Trusted: true, State: archive.Processed, ListDate: testNow, Summary: &archive.Summary{}}
				if err := h.archive.RecordRetry(t.Context(), id, result); err != nil {
					t.Fatal(err)
				}
				updates, err := h.archive.IndexUpdates(t.Context(), 10)
				if err != nil || len(updates) != 1 || updates[0].Message.ID != id {
					t.Fatalf("index updates %+v, %v; want one for message %d", updates, err, id)
				}
				if err := h.archive.FinishIndexUpdates(t.Context(), []int64{updates[0].ID}); err != nil {
					t.Fatal(err)
				}
				done = 1
			}

			path := "/api/operations/" + key
			want := fmt.Sprintf(`{"id":%q,"action":%q,"total":1,"done":%d,"remaining":0,"original":0,"worker":0,"removed_ids":[%d]}`, key, action, done, id)
			res, body = h.do(t, http.MethodGet, path, owner)
			assertJSONResponse(t, res, body, http.StatusOK, want)
			res, body = h.do(t, http.MethodGet, path, nil)
			assertJSONResponse(t, res, body, http.StatusUnauthorized, noSession)
			res, body = h.do(t, http.MethodGet, path, other)
			assertJSONResponse(t, res, body, http.StatusNotFound, `{"error":"unknown_operation"}`)
		})
	}
	res, body := h.do(t, http.MethodGet, "/api/operations/absent-operation-key", owner)
	assertJSONResponse(t, res, body, http.StatusNotFound, `{"error":"unknown_operation"}`)
}
