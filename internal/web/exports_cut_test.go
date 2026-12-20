package web

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/exporttest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// A client that leaves partway through gets a file every ZIP tool refuses,
// wherever it leaves. Only a cut inside the central directory leaves a
// complete manifest.json behind, a known gap: the manifest comes before the
// central directory, so a streaming reader could trust it.
func TestCutFileHasNoManifest(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, routes(), harnessOptions{smallBuffers: true})
	h.createAccount(t, "admin@example.test")
	admin := h.signIn(t, "admin@example.test")
	// Enough messages that the manifest and the central directory each hold
	// far more than the small buffers, so the server is still sending when
	// the client leaves in either.
	ids := seedStored(t, h, 1_000)

	reference := h.fetchExport(t, admin, h.startExport(t, admin, ids...))
	reader, err := zip.NewReader(bytes.NewReader(reference), int64(len(reference)))
	if err != nil {
		t.Fatal(err)
	}
	ends := make(map[string]int64, len(reader.File))
	for _, f := range reader.File {
		start, err := f.DataOffset()
		if err != nil {
			t.Fatal(err)
		}
		ends[f.Name] = start + int64(f.CompressedSize64)
	}
	names := make([]string, len(reader.File))
	for i, f := range reader.File {
		names[i] = f.Name
	}
	middle := reader.File[len(reader.File)/2]
	middleStart, _ := middle.DataOffset()
	manifest := reader.File[len(reader.File)-1]
	manifestStart, _ := manifest.DataOffset()
	// Without data descriptors, the central directory follows the last
	// entry's data.
	directoryStart := ends["manifest.json"]
	if manifest.Name != "manifest.json" || manifest.CompressedSize64 <= 32<<10 || int64(len(reference))-directoryStart <= 32<<10 {
		t.Fatalf("the manifest holds %d bytes and the central directory %d; want each over 32 KiB",
			manifest.CompressedSize64, int64(len(reference))-directoryStart)
	}

	cuts := []struct {
		name string
		at   int64
		// entries is what the cut file holds whole.
		entries []string
	}{
		{"inside an .eml", middleStart + int64(middle.CompressedSize64)/2, names[:len(names)/2]},
		{"at an entry's last byte", ends[middle.Name], names[:len(names)/2+1]},
		{"inside manifest.json", manifestStart + int64(manifest.CompressedSize64)/2, names[:len(names)-1]},
		{"inside the central directory", directoryStart + (int64(len(reference))-directoryStart)/4, names},
	}
	for _, cut := range cuts {
		t.Run(cut.name, func(t *testing.T) {
			started := h.startExport(t, admin, ids...)
			response := h.openExport(t, smallBufferClient(), admin, started)

			partial := readSome(t, response.Body, int(cut.at))
			response.Body.Close()

			assertOutcome(t, h.waitForEnd(t, admin, started.ID), "stopped", "transfer_broke")
			result := exporttest.CheckCut(t, partial)
			if !slices.Equal(result.Entries, cut.entries) {
				t.Errorf("the cut file holds %d whole entries, want %d", len(result.Entries), len(cut.entries))
			}
			if wantManifest := cut.name == "inside the central directory"; result.Manifest != wantManifest {
				t.Errorf("the cut file has a complete manifest.json: %t, want %t", result.Manifest, wantManifest)
			}
			h.assertNoFailures(t, admin)
		})
	}
}

// seedStored writes count messages as an import by admin@example.test leaves
// them: the original in blobs/, a message row, and its history entry, with
// all rows in one transaction. Real imports sync each file to disk, which
// takes most of a minute for 1,000 under the race detector.
func seedStored(t *testing.T, h *harness, count int) []int64 {
	t.Helper()
	ids := make([]int64, count)
	at := h.clock.Now().UnixMilli()
	err := sqlitedb.InTx(context.Background(), h.db.Writer, func(tx *sql.Tx) error {
		message, err := tx.Prepare(`INSERT INTO message (id, content_hash, size, first_archived_at, list_date, processing_state)
			VALUES (?, ?, ?, ?, ?, 'not_processed')`)
		if err != nil {
			return err
		}
		defer message.Close()
		entry, err := tx.Prepare(`INSERT INTO source_observation (id, message_id, source_type, observed_at, account_email)
			VALUES (?, ?, 'manual_import', ?, 'admin@example.test')`)
		if err != nil {
			return err
		}
		defer entry.Close()
		for i := range ids {
			body := mail(fmt.Sprintf("cut %d", i))
			hash := testutil.SHA256Hex(body)
			h.writeBlob(t, hash, body)
			ids[i] = int64(i + 1)
			if _, err := message.Exec(ids[i], hash, len(body), at, at); err != nil {
				return err
			}
			if _, err := entry.Exec(ids[i], ids[i], at); err != nil {
				return err
			}
		}
		_, err = tx.Exec("UPDATE message SET latest_observation_id = id")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return ids
}
