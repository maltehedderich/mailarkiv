package web

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// storeArchiveEntry stores content as the import command does for one entry
// of an archive file, and returns its message ID.
func (h *harness) storeArchiveEntry(t *testing.T, content []byte, meta archive.ArchiveImportMeta) int64 {
	t.Helper()
	result, err := h.archive.StoreArchiveEntry(context.Background(), bytes.NewReader(content), meta)
	stored, ok := result.(archive.Stored)
	if err != nil || !ok {
		t.Fatalf("StoreArchiveEntry(%s) = %#v, %v; want it stored", meta.EntryPath, result, err)
	}
	return stored.Message.ID
}

// archiveImportEntry is an archive import's entry as JSON.
func archiveImportEntry(observedAt, label, archiveName, entryPath string) string {
	return fmt.Sprintf(`{"source_type":"archive_import","observed_at":%q,"source_label":%s,"archive_name":%s,"entry_path":%s}`,
		observedAt, quote(label), quote(archiveName), quote(entryPath))
}

// Contract: an archive import's entry names its label, the archive file's
// name, and the entry's path inside it, as the list's latest entry and in the
// history. Each name comes through exactly as recorded, whatever it holds.
func TestArchiveImportEntries(t *testing.T) {
	t.Parallel()
	h := newHarness(t, routes())
	h.createAccount(t, "admin@example.test")
	session := h.signIn(t, "admin@example.test")
	minute := func(n int) string { return formatTime(testNow.Add(time.Duration(n) * time.Minute)) }

	const hostilePath = "ab/\x1b[2J\u202egpj.eml/../../etc/passwd"
	archived := mail("only in the archive file")
	imported := mail("imported, then found in the archive file")

	importedID := h.importMail(t, session, imported, "imported.eml")
	h.clock.Advance(time.Minute)
	archivedID := h.storeArchiveEntry(t, archived,
		archive.ArchiveImportMeta{SourceLabel: "MailArchiva", ArchiveName: "export.tar.gz", EntryPath: "ab/cd/1234.eml"})
	h.clock.Advance(time.Minute)
	if id := h.storeArchiveEntry(t, imported,
		archive.ArchiveImportMeta{SourceLabel: "MailArchiva", ArchiveName: "export 2.tgz", EntryPath: hostilePath}); id != importedID {
		t.Fatalf("the imported bytes are message %d, want %d", id, importedID)
	}

	t.Run("the list", func(t *testing.T) {
		// The list date is the first archive time until processing reads a
		// message, and the latest entry is the one recorded last.
		response, body := h.do(t, http.MethodGet, "/api/messages", session)
		assertJSONResponse(t, response, body, http.StatusOK, `{"items":[`+
			notProcessedRow(archivedID, archived, minute(1), 1,
				archiveImportEntry(minute(1), "MailArchiva", "export.tar.gz", "ab/cd/1234.eml"))+","+
			notProcessedRow(importedID, imported, minute(0), 2,
				archiveImportEntry(minute(2), "MailArchiva", "export 2.tgz", hostilePath))+
			`],"page":1,"page_size":50,"total":2}`)
	})

	t.Run("the history", func(t *testing.T) {
		response, body := h.do(t, http.MethodGet, "/api/messages/"+strconv.FormatInt(importedID, 10), session)
		assertJSONResponse(t, response, body, http.StatusOK, fmt.Sprintf(
			`{"id":%d,"content_hash":%q,"size":%d,"observations":[%s,%s]}`,
			importedID, testutil.SHA256Hex(imported), len(imported),
			archiveImportEntry(minute(2), "MailArchiva", "export 2.tgz", hostilePath),
			importEntry(minute(0), "admin@example.test", `"imported.eml"`)))
	})
}
