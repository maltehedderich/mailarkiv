package web

import (
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const csvHeader = "\ufeffrecord_id,recorded_at_utc,actor,account_email,action,outcome,message_id,messages," +
	"about_account_email,source_type,source_id,source_name\n"

func TestDownloadingTheAccessLog(t *testing.T) {
	t.Parallel()
	h, session := recordingHarness(t, routes(), harnessOptions{})
	first := h.importMail(t, session, mail("read"), "read.eml")
	second := h.importMail(t, session, mail("other"), "other.eml")
	// A spreadsheet would run this name as a formula.
	h.addSMTPSource(t, session, `{"name":"=1+1, \"Büro\"","networks":["192.0.2.10"]}`)
	h.do(t, http.MethodPost, "/api/sources/4711/sync", session)
	h.fetchExport(t, session, h.startExport(t, session, first, second))
	h.waitForOutcome(t, "export_download", "done")
	h.clock.Advance(time.Minute)

	response, body := h.do(t, http.MethodGet, "/api/access-log/csv", session)
	const at, by = "2026-11-06 15:50:52", "person,admin@example.test"
	want := []string{
		// Each message of an export has a row, so a spreadsheet can filter by
		// message. The download's own record comes after what it holds.
		"8," + at + "," + by + ",export_download,done,1,2,,,,",
		"8," + at + "," + by + ",export_download,done,2,2,,,,",
		"7," + at + "," + by + ",imap_source_sync,refused,,0,,imap,4711,",
		"6," + at + "," + by + `,smtp_source_add,done,,0,,smtp,1,"'=1+1, ""Büro"""`,
		"5," + at + "," + by + ",message_import,done,2,1,,,,",
		"4," + at + "," + by + ",message_import,done,1,1,,,,",
		"3," + at + "," + by + ",sign_in_password,done,,0,,,,",
		"2," + at + ",host,,account_create,done,,0,admin@example.test,,,",
		"1," + at + ",server,,recording_on,done,,0,,,,",
	}
	if want := csvHeader + strings.Join(want, "\n") + "\n"; response.StatusCode != http.StatusOK || body != want {
		t.Errorf("GET = %d\n%s\nwant 200\n%s", response.StatusCode, body, want)
	}
	for name, want := range map[string]string{
		"Content-Type":        "text/csv; charset=utf-8",
		"Content-Disposition": `attachment; filename="mailarkiv-access-log.csv"`,
		"Cache-Control":       "no-store",
	} {
		if got := response.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	h.waitForOutcome(t, "access_log_download", "done")

	// A file about one message says nothing about the others.
	_, body = h.do(t, http.MethodGet, "/api/access-log/csv?message_id=2", session)
	if want := csvHeader + want[1] + "\n" + want[4] + "\n"; body != want {
		t.Errorf("about message 2:\n%s\nwant\n%s", body, want)
	}
	if _, body = h.do(t, http.MethodGet, "/api/access-log/csv?message_id=3", session); body != csvHeader {
		t.Errorf("about no message:\n%s\nwant only the header", body)
	}
}

// fillAccessLog adds records of searches, more than are read at once.
func (h *harness) fillAccessLog(t *testing.T, records int) {
	t.Helper()
	if _, err := h.db.Writer.Exec(
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		 INSERT INTO access_record (recorded_at, actor, account_id, action, outcome) SELECT 0, 'person', 1, 'search', 'done' FROM n`,
		records); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadingALongAccessLog(t *testing.T) {
	t.Parallel()
	h, session := recordingHarness(t, routes(), harnessOptions{})
	const records = 1_234
	h.fillAccessLog(t, records)
	_, body := h.do(t, http.MethodGet, "/api/access-log/csv?action=search", session)
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, row := range rows[1:] {
		seen[row[0]] = true
	}
	if len(rows) != records+1 || len(seen) != records {
		t.Errorf("the file has %d rows with %d records, want a header and %d records", len(rows), len(seen), records)
	}
}

// Once the file has begun, a failure can only break it off, so nobody takes
// what arrived for the whole log.
func TestAccessLogDownloadBreaksOff(t *testing.T) {
	t.Parallel()
	h, session := recordingHarness(t, routes(), harnessOptions{})
	// The oldest record names a source, whose table is gone.
	h.do(t, http.MethodPost, "/api/sources/4711/sync", session)
	h.fillAccessLog(t, 1_000)
	if _, err := h.db.Writer.Exec("ALTER TABLE imap_source RENAME TO gone"); err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, h.server.URL+"/api/access-log/csv", nil)
	if err != nil {
		t.Fatal(err)
	}
	session(request)
	response, err := h.server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if body, err := io.ReadAll(response.Body); err == nil || response.StatusCode != http.StatusOK {
		t.Errorf("GET = %d with %d bytes and no error, want a broken transfer", response.StatusCode, len(body))
	}
	h.waitForOutcome(t, "access_log_download", "cut")
	if lines := h.logLines(t, "request failed"); len(lines) != 1 || !strings.Contains(fmt.Sprint(lines[0]["error"]), "imap_source") {
		t.Errorf("logged %v, want the failed read once", lines)
	}
}
