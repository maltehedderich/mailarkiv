package web

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/testkit/exporttest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// drawerEntry is a history entry as GET /api/messages/{id} writes it.
type drawerEntry struct {
	SourceType   string  `json:"source_type"`
	ObservedAt   string  `json:"observed_at"`
	AccountEmail string  `json:"account_email"`
	FileName     *string `json:"file_name"`
	Source       *struct {
		Name     string `json:"name"`
		Host     string `json:"host"`
		UserName string `json:"user_name"`
		Removed  bool   `json:"removed"`
	} `json:"source"`
	Folder      string  `json:"folder"`
	ReceivedAt  *string `json:"received_at"`
	SourceLabel string  `json:"source_label"`
	ArchiveName string  `json:"archive_name"`
	EntryPath   string  `json:"entry_path"`

	EnvelopeSender *string `json:"envelope_sender"`
}

// drawerHistory reads a message's history as the drawer shows it, newest
// first.
func (h *harness) drawerHistory(t *testing.T, session func(*http.Request), id int64) []drawerEntry {
	t.Helper()
	response, body := h.do(t, http.MethodGet, "/api/messages/"+strconv.FormatInt(id, 10), session)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/messages/%d = %d %s", id, response.StatusCode, body)
	}
	var answer struct {
		Observations []drawerEntry `json:"observations"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatal(err)
	}
	return answer.Observations
}

func quoted(s *string) string {
	if s == nil {
		return "null"
	}
	return strconv.Quote(*s)
}

// orNull writes a time the drawer sent, or null.
func orNull(s *string) string {
	if s == nil {
		return "null"
	}
	return *s
}

func timeOrNull(t *time.Time) string {
	if t == nil {
		return "null"
	}
	return formatTime(*t)
}

// manifestLine writes every field of a manifest history entry, in the
// drawer's spelling of times.
func manifestLine(entry exporttest.HistoryEntry) string {
	switch {
	case entry.Kind == "import":
		return fmt.Sprintf("import recorded_at=%s account_email=%q file_name=%s",
			formatTime(entry.RecordedAt), entry.AccountEmail, quoted(entry.FileName))
	case entry.Kind == "collection" && entry.Source != nil:
		return fmt.Sprintf("collection recorded_at=%s source.name=%q source.server=%q source.user_name=%q source.removed=%t folder=%q received_at=%s",
			formatTime(entry.RecordedAt), entry.Source.Name, entry.Source.Server, entry.Source.UserName, entry.Source.Removed,
			entry.Folder, timeOrNull(entry.ReceivedAt))
	case entry.Kind == "archive_import":
		return fmt.Sprintf("archive_import recorded_at=%s source_label=%q archive_name=%q entry_path=%q",
			formatTime(entry.RecordedAt), entry.SourceLabel, entry.ArchiveName, entry.EntryPath)
	case entry.Kind == "smtp_delivery" && entry.Source != nil:
		return fmt.Sprintf("smtp_delivery recorded_at=%s source.name=%q source.removed=%t envelope_sender=%s",
			formatTime(entry.RecordedAt), entry.Source.Name, entry.Source.Removed, quoted(entry.EnvelopeSender))
	default:
		return fmt.Sprintf("an entry of kind %q", entry.Kind)
	}
}

// drawerLine writes a drawer entry as manifestLine writes the manifest's.
func drawerLine(entry drawerEntry) string {
	switch {
	case entry.SourceType == "manual_import":
		return fmt.Sprintf("import recorded_at=%s account_email=%q file_name=%s",
			entry.ObservedAt, entry.AccountEmail, quoted(entry.FileName))
	case entry.SourceType == "imap_collection" && entry.Source != nil:
		return fmt.Sprintf("collection recorded_at=%s source.name=%q source.server=%q source.user_name=%q source.removed=%t folder=%q received_at=%s",
			entry.ObservedAt, entry.Source.Name, entry.Source.Host, entry.Source.UserName, entry.Source.Removed,
			entry.Folder, orNull(entry.ReceivedAt))
	case entry.SourceType == "archive_import":
		return fmt.Sprintf("archive_import recorded_at=%s source_label=%q archive_name=%q entry_path=%q",
			entry.ObservedAt, entry.SourceLabel, entry.ArchiveName, entry.EntryPath)
	case entry.SourceType == "smtp_delivery" && entry.Source != nil:
		return fmt.Sprintf("smtp_delivery recorded_at=%s source.name=%q source.removed=%t envelope_sender=%s",
			entry.ObservedAt, entry.Source.Name, entry.Source.Removed, quoted(entry.EnvelopeSender))
	default:
		return fmt.Sprintf("an entry of source type %q", entry.SourceType)
	}
}

// summary names an entry by what the test did to make it.
func summary(entry exporttest.HistoryEntry) string {
	if entry.Kind == "import" {
		return fmt.Sprintf("%s import by %s as %s", formatTime(entry.RecordedAt), entry.AccountEmail, quoted(entry.FileName))
	}
	if entry.Kind == "archive_import" {
		return fmt.Sprintf("%s archive import from %s, %s, %q", formatTime(entry.RecordedAt),
			entry.SourceLabel, entry.ArchiveName, entry.EntryPath)
	}
	if entry.Source == nil {
		return "an entry of kind " + entry.Kind + " without a source"
	}
	removed := ""
	if entry.Source.Removed {
		removed = " (removed)"
	}
	if entry.Kind == "smtp_delivery" {
		return fmt.Sprintf("%s delivery from %s%s by %s", formatTime(entry.RecordedAt),
			entry.Source.Name, removed, quoted(entry.EnvelopeSender))
	}
	return fmt.Sprintf("%s collection from %s%s, %s, %s, received %s", formatTime(entry.RecordedAt),
		entry.Source.Name, removed, entry.Source.UserName, entry.Folder, timeOrNull(entry.ReceivedAt))
}

func manifestByID(t *testing.T, manifest exporttest.Manifest) map[int64]exporttest.Message {
	t.Helper()
	byID := map[int64]exporttest.Message{}
	for _, message := range manifest.Messages {
		byID[message.MessageID] = message
	}
	return byID
}

// The manifest lists every import, collection, archive import, and delivery of
// each message, oldest first, with the values the history drawer shows.
func TestManifestHistory(t *testing.T) {
	t.Parallel()
	const officeUser = "office@example.test"
	anna := newMailbox(t)
	if err := anna.AddFolder("Archiv"); err != nil {
		t.Fatal(err)
	}
	office, err := imaptest.New(imaptest.Options{Security: imaptest.ImplicitTLS, User: officeUser, Password: mailboxPassword})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := office.Close(); err != nil {
			t.Errorf("close the double: %v", err)
		}
	})
	roots := x509.NewCertPool()
	for _, double := range []*imaptest.Server{anna, office} {
		if !roots.AppendCertsFromPEM(double.CAPEM()) {
			t.Fatal("the double's CA isn't PEM")
		}
	}
	h := newHarnessWith(t, routes(), harnessOptions{key: true, roots: roots, start: true})
	h.createAccount(t, "admin@example.test")
	h.createAccount(t, "second@example.test")
	admin := h.signIn(t, "admin@example.test")
	second := h.signIn(t, "second@example.test")

	repeated := mail("imported twice and collected")
	nameless := mail("imported without a file name")
	importedOnly := mail("imported only")
	spread := mail("collected from two sources and two folders")
	undated := mail("collected without a received time")
	archivedOnly := mail("only in an archive file")
	deliveredOnly := mail("only delivered")
	// INTERNALDATE carries whole seconds.
	day := testNow.Truncate(time.Second)
	inboxAt, archivAt, officeAt := day.Add(-72*time.Hour), day.Add(-48*time.Hour), day.Add(-24*time.Hour)

	repeatedID := h.importMail(t, admin, repeated, "q3.eml")
	h.clock.Advance(time.Minute)
	response, body := h.send(t, http.MethodPost, "/api/imports", bytes.NewReader(nameless), second)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("import without a name = %d %s", response.StatusCode, body)
	}
	namelessID := messageID(t, body)
	h.clock.Advance(time.Minute)
	importedOnlyID := h.importMail(t, second, importedOnly, "only.eml")

	for _, message := range []struct {
		double   *imaptest.Server
		folder   string
		content  []byte
		received time.Time
	}{
		{anna, "INBOX", repeated, inboxAt},
		{anna, "INBOX", spread, inboxAt},
		{anna, "Archiv", spread, archivAt},
		{office, "INBOX", spread, officeAt},
	} {
		if _, err := message.double.AddMessage(message.folder, message.content, message.received); err != nil {
			t.Fatal(err)
		}
	}
	uid, err := anna.AddMessage("INBOX", undated, inboxAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := anna.SetFault("INBOX", uid, imaptest.Fault{NoInternalDate: true}); err != nil {
		t.Fatal(err)
	}

	h.clock.Advance(time.Minute)
	h.addOverHTTP(t, admin, sourceBody(t, anna))
	h.clock.Advance(time.Minute)
	officeBody := sourceBody(t, office)
	officeBody["name"] = "Office"
	officeBody["user_name"] = officeUser
	officeBody["folders"] = []string{"INBOX"}
	officeID := h.addOverHTTP(t, admin, officeBody)
	h.clock.Advance(time.Minute)
	h.importMail(t, admin, repeated, "q3 final.eml")
	h.clock.Advance(time.Minute)
	response, body = h.do(t, http.MethodDelete, "/api/sources/"+strconv.FormatInt(officeID, 10), admin)
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("remove the office source = %d %s", response.StatusCode, body)
	}
	h.clock.Advance(time.Minute)
	h.storeArchiveEntry(t, importedOnly,
		archive.ArchiveImportMeta{SourceLabel: "MailArchiva", ArchiveName: "export.tar.gz", EntryPath: "ab/cd/1234.eml"})
	archivedOnlyID := h.storeArchiveEntry(t, archivedOnly,
		archive.ArchiveImportMeta{SourceLabel: "MailArchiva", ArchiveName: "export.tar.gz", EntryPath: "ef/01/5678.eml"})

	h.clock.Advance(time.Minute)
	postfix := h.addSMTPSource(t, admin, `{"name":"Office Postfix","networks":["192.0.2.1","2001:db8::/64"]}`)
	exchange := h.addSMTPSource(t, admin, `{"name":"Exchange","networks":["192.0.2.1"]}`)
	h.deliver(t, importedOnly, "anna@example.test", postfix)
	h.clock.Advance(time.Minute)
	deliveredOnlyID := h.deliver(t, deliveredOnly, "", exchange, postfix)
	h.removeSMTPSource(t, exchange.ID)

	byHash := h.messageIDs(t, admin)
	spreadID, undatedID := byHash[testutil.SHA256Hex(spread)], byHash[testutil.SHA256Hex(undated)]
	ids := []int64{repeatedID, namelessID, importedOnlyID, spreadID, undatedID, archivedOnlyID, deliveredOnlyID}
	file := h.fetchExport(t, admin, h.startExport(t, admin, ids...))
	result := exporttest.Check(t, file)
	byID := manifestByID(t, result.Manifest)
	// The entries aren't compressed, so the file's bytes show every value.
	for _, private := range []string{postfix.Address, exchange.Address, "192.0.2.1", "2001:db8"} {
		if bytes.Contains(file, []byte(private)) {
			t.Errorf("the export holds %q, a source's address or network", private)
		}
	}

	// What the steps above recorded, oldest first.
	minute := func(n int) string { return formatTime(testNow.Add(time.Duration(n) * time.Minute)) }
	anna1 := fmt.Sprintf("collection from Anna, %s", mailboxUser)
	want := map[int64][]string{
		repeatedID: {
			minute(0) + ` import by admin@example.test as "q3.eml"`,
			minute(3) + " " + anna1 + ", INBOX, received " + formatTime(inboxAt),
			minute(5) + ` import by admin@example.test as "q3 final.eml"`,
		},
		namelessID: {minute(1) + " import by second@example.test as null"},
		importedOnlyID: {
			minute(2) + ` import by second@example.test as "only.eml"`,
			minute(7) + ` archive import from MailArchiva, export.tar.gz, "ab/cd/1234.eml"`,
			minute(8) + ` delivery from Office Postfix by "anna@example.test"`,
		},
		deliveredOnlyID: {
			minute(9) + " delivery from Exchange (removed) by null",
			minute(9) + " delivery from Office Postfix by null",
		},
		spreadID: {
			// Collection takes INBOX and Archiv in an order the contract
			// doesn't fix, so these two are compared sorted.
			minute(3) + " " + anna1 + ", Archiv, received " + formatTime(archivAt),
			minute(3) + " " + anna1 + ", INBOX, received " + formatTime(inboxAt),
			minute(4) + " collection from Office (removed), " + officeUser + ", INBOX, received " + formatTime(officeAt),
		},
		undatedID:      {minute(3) + " " + anna1 + ", INBOX, received null"},
		archivedOnlyID: {minute(7) + ` archive import from MailArchiva, export.tar.gz, "ef/01/5678.eml"`},
	}

	for _, id := range ids {
		message, ok := byID[id]
		if !ok {
			t.Errorf("the manifest has no entry for message %d", id)
			continue
		}
		got := make([]string, len(message.History))
		for i, entry := range message.History {
			got[i] = summary(entry)
		}
		if id == spreadID && len(got) == 3 {
			slices.Sort(got[:2])
		}
		if !slices.Equal(got, want[id]) {
			t.Errorf("message %d's history is\n%s\nwant\n%s", id, strings.Join(got, "\n"), strings.Join(want[id], "\n"))
		}

		drawer := h.drawerHistory(t, admin, id)
		slices.Reverse(drawer)
		fromDrawer := make([]string, len(drawer))
		for i, entry := range drawer {
			fromDrawer[i] = drawerLine(entry)
		}
		fromManifest := make([]string, len(message.History))
		for i, entry := range message.History {
			fromManifest[i] = manifestLine(entry)
		}
		if !slices.Equal(fromManifest, fromDrawer) {
			t.Errorf("message %d's manifest history is\n%s\nwant the drawer's, oldest first\n%s",
				id, strings.Join(fromManifest, "\n"), strings.Join(fromDrawer, "\n"))
		}
	}
}

// The manifest describes the archive as it was when the export started. An
// import and a rename between the start and the file request don't reach it.
func TestManifestSnapshot(t *testing.T) {
	t.Parallel()
	double := newMailbox(t)
	content := mail("collected before the export")
	// INTERNALDATE carries whole seconds.
	received := testNow.Add(-time.Hour).Truncate(time.Second)
	if _, err := double.AddMessage("INBOX", content, received); err != nil {
		t.Fatal(err)
	}
	h, admin := started(t, double)
	body := sourceBody(t, double)
	body["folders"] = []string{"INBOX"}
	sourceID := h.addOverHTTP(t, admin, body)
	id := h.messageIDs(t, admin)[testutil.SHA256Hex(content)]

	export := h.startExport(t, admin, id)
	// Less than the window for the file request.
	h.clock.Advance(10 * time.Second)
	h.importMail(t, admin, content, "after the start.eml")
	response, answer := h.send(t, http.MethodPatch, "/api/sources/"+strconv.FormatInt(sourceID, 10),
		strings.NewReader(`{"name":"Anna renamed"}`), admin)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("rename = %d %s", response.StatusCode, answer)
	}
	if drawer := h.drawerHistory(t, admin, id); len(drawer) != 2 || drawer[1].Source == nil || drawer[1].Source.Name != "Anna renamed" {
		t.Fatalf("the drawer shows %+v, want the new import and the new name", drawer)
	}

	result := exporttest.Check(t, h.fetchExport(t, admin, export))

	history := result.Manifest.Messages[0].History
	want := fmt.Sprintf("%s collection from Anna, %s, INBOX, received %s",
		formatTime(testNow), mailboxUser, formatTime(received))
	if len(history) != 1 || summary(history[0]) != want {
		got := make([]string, len(history))
		for i, entry := range history {
			got[i] = summary(entry)
		}
		t.Errorf("history is\n%s\nwant only\n%s", strings.Join(got, "\n"), want)
	}
}

// Names come from importers, mail servers, folders, and archive files, and
// may hold anything. The manifest keeps each recorded value exactly, leaves
// HTML characters unescaped, and never makes a path from one.
func TestManifestExactValues(t *testing.T) {
	t.Parallel()
	const hostile = "\x1b[31m\u202e<b>&amp;</b>../../etc/passwd"
	fileName := "q3 " + hostile + ".eml"
	sourceName := "Anna " + hostile
	userName := "anna" + hostile
	folder := "INBOX/" + hostile
	// A label holds no control characters.
	label := "MailArchiva " + strings.TrimPrefix(hostile, "\x1b")
	archiveName := "export " + hostile + ".tar.gz"
	entryPath := "ab/" + hostile + ".eml"

	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	admin := h.signIn(t, "admin@example.test")
	content := mail("hostile names")
	id := h.importMail(t, admin, content, url.PathEscape(fileName))

	inserted, err := h.db.Writer.Exec(`
INSERT INTO imap_source (name, host, port, security, user_name, user_key, sealed_password, created_at)
VALUES (?, 'imap.example.test', 993, 'tls', ?, ?, X'00', ?)`, sourceName, userName, userName, testNow.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	sourceID, err := inserted.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	inserted, err = h.db.Writer.Exec("INSERT INTO imap_folder (source_id, name, chosen) VALUES (?, ?, 1)", sourceID, folder)
	if err != nil {
		t.Fatal(err)
	}
	folderID, err := inserted.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	result, err := h.archive.StoreCollected(context.Background(), bytes.NewReader(content),
		archive.CollectedMeta{SourceID: sourceID, FolderID: folderID})
	if stored, ok := result.(archive.Stored); err != nil || !ok || stored.Message.ID != id {
		t.Fatalf("StoreCollected = %#v, %v; want message %d stored", result, err, id)
	}
	h.storeArchiveEntry(t, content, archive.ArchiveImportMeta{SourceLabel: label, ArchiveName: archiveName, EntryPath: entryPath})

	file := h.fetchExport(t, admin, h.startExport(t, admin, id))
	checked := exporttest.Check(t, file)

	history := checked.Manifest.Messages[0].History
	if len(history) != 3 || history[0].Kind != "import" || history[1].Kind != "collection" || history[1].Source == nil ||
		history[2].Kind != "archive_import" {
		t.Fatalf("history = %+v, want an import, a collection, then an archive import", history)
	}
	values := []struct{ field, got, want string }{
		{"file_name", quoted(history[0].FileName), strconv.Quote(fileName)},
		{"source.name", history[1].Source.Name, sourceName},
		{"source.user_name", history[1].Source.UserName, userName},
		{"folder", history[1].Folder, folder},
		{"source_label", history[2].SourceLabel, label},
		{"archive_name", history[2].ArchiveName, archiveName},
		{"entry_path", history[2].EntryPath, entryPath},
	}
	for _, value := range values {
		if value.got != value.want {
			t.Errorf("%s = %q, want %q", value.field, value.got, value.want)
		}
	}

	raw := string(zipEntry(t, file, "manifest.json"))
	if !strings.Contains(raw, "<b>&amp;</b>") {
		t.Errorf("manifest.json doesn't hold <b>&amp;</b> as written:\n%s", raw)
	}
	for _, escaped := range []string{`\u003c`, `\u003e`, `\u0026`} {
		if strings.Contains(raw, escaped) {
			t.Errorf("manifest.json escapes an HTML character as %s", escaped)
		}
	}
	reader, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range reader.File {
		for _, part := range []string{"\x1b", "\u202e", "<", "&", "..", "passwd", "q3", "Anna", "INBOX", "MailArchiva", "tar.gz", "ab/"} {
			if strings.Contains(f.Name, part) {
				t.Errorf("the entry %q holds %q from a recorded name", f.Name, part)
			}
		}
	}
}
