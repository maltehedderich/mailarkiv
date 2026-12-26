package exporttest

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

var startedAt = time.Date(2026, 12, 6, 14, 3, 22, 418_000_000, time.UTC)

var bodies = [][]byte{
	[]byte("From: one@example.test\r\nSubject: One\r\n\r\nFirst.\r\n"),
	[]byte("From: two@example.test\r\nSubject: Two\r\n\r\nSecond, with\x00a NUL.\r\n"),
}

// part is one ZIP entry. create replaces CreateRaw with the contract's header
// when a case needs a different one.
type part struct {
	name   string
	data   []byte
	create func(w *zip.Writer, header *zip.FileHeader) (io.Writer, error)
}

// draft is an export file before it is written: its .eml entries and its
// manifest. SHA256SUMS and manifest.json are built from them.
type draft struct {
	emls     []part
	manifest map[string]any
}

// newDraft is a complete export of bodies, with one import, one collection,
// one archive import, and one delivery in each message's history.
func newDraft() *draft {
	d := &draft{}
	var messages []any
	for i, body := range bodies {
		hash := testutil.SHA256Hex(body)
		d.emls = append(d.emls, part{name: "messages/" + hash + ".eml", data: body})
		messages = append(messages, map[string]any{
			"path": "messages/" + hash + ".eml", "sha256": hash, "size": len(body), "message_id": i + 1,
			"first_archived_at": "2026-11-02T08:15:01.002Z", "status": "exported",
			"history": []any{
				map[string]any{
					"kind": "import", "recorded_at": "2026-11-02T08:15:01.002Z",
					"account_email": "admin@example.test", "file_name": nil,
				},
				map[string]any{
					"kind": "collection", "recorded_at": "2026-11-03T06:00:12.250Z",
					"source": map[string]any{
						"name": "Anna's mailbox", "server": "imap.example.test", "user_name": "anna", "removed": false,
					},
					"folder": "INBOX", "received_at": nil,
				},
				map[string]any{
					"kind": "archive_import", "recorded_at": "2026-11-04T10:02:03.456Z",
					"source_label": "MailArchiva", "archive_name": "export.tar.gz", "entry_path": "ab/cd/1234.eml",
				},
				map[string]any{
					"kind": "smtp_delivery", "recorded_at": "2026-11-05T07:00:00.001Z",
					"source": map[string]any{"name": "Office Postfix", "removed": true}, "envelope_sender": nil,
				},
			},
		})
	}
	d.manifest = map[string]any{
		"format": "mailarkiv-export", "format_version": 1, "mailarkiv_version": "(devel)",
		"export_id": "5Vq0cXJ3m1o4b2s9n8k7aA", "started_at": "2026-12-06T14:03:22.418Z",
		"exported_by": "admin@example.test", "result": "complete",
		"counts":   map[string]any{"selected": len(bodies), "exported": len(bodies), "left_out": 0},
		"messages": messages,
	}
	return d
}

// leaveOut drops the message at index from the file and marks it left out,
// as an export does when its original fails.
func (d *draft) leaveOut(index int) {
	message := d.message(index)
	d.emls = slices.DeleteFunc(d.emls, func(p part) bool { return p.name == message["path"] })
	message["path"] = nil
	message["status"] = "left_out_original_damaged"
	counts := d.manifest["counts"].(map[string]any)
	counts["exported"] = len(d.emls)
	counts["left_out"] = counts["selected"].(int) - len(d.emls)
	d.manifest["result"] = "incomplete"
}

func (d *draft) message(index int) map[string]any {
	return d.manifest["messages"].([]any)[index].(map[string]any)
}

func (d *draft) historyEntry(message, index int) map[string]any {
	return d.message(message)["history"].([]any)[index].(map[string]any)
}

func (d *draft) parts(t *testing.T) []part {
	t.Helper()
	var sums bytes.Buffer
	for _, eml := range d.emls {
		fmt.Fprintf(&sums, "%s  %s\n", testutil.SHA256Hex(eml.data), eml.name)
	}
	manifest, err := json.MarshalIndent(d.manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(slices.Clone(d.emls),
		part{name: "SHA256SUMS", data: sums.Bytes()},
		part{name: "manifest.json", data: append(manifest, '\n')})
}

// zipOf writes each part as the contract says, unless the part says otherwise.
func zipOf(t *testing.T, parts []part) []byte {
	t.Helper()
	var file bytes.Buffer
	writer := zip.NewWriter(&file)
	for _, p := range parts {
		header := &zip.FileHeader{
			Name: p.name, Method: zip.Store, Modified: startedAt,
			CRC32: crc32.ChecksumIEEE(p.data), CompressedSize64: uint64(len(p.data)), UncompressedSize64: uint64(len(p.data)),
		}
		create := p.create
		if create == nil {
			create = (*zip.Writer).CreateRaw
		}
		w, err := create(writer, header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(p.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

// Files that keep the contract pass every tool.
func TestCheckAcceptsWhatTheContractAllows(t *testing.T) {
	tests := []struct {
		name     string
		change   func(d *draft)
		exported [][]byte
	}{
		{"complete", func(*draft) {}, bodies},
		{"incomplete", func(d *draft) { d.leaveOut(0) }, bodies[1:]},
		{"nothing exported", func(d *draft) { d.leaveOut(0); d.leaveOut(1) }, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDraft()
			tt.change(d)
			result := Check(t, zipOf(t, d.parts(t)))

			if len(result.Messages) != len(tt.exported) {
				t.Fatalf("Messages holds %d entries, want %d", len(result.Messages), len(tt.exported))
			}
			for i, want := range tt.exported {
				if !bytes.Equal(result.Messages[i], want) {
					t.Errorf("Messages[%d] = %q, want %q", i, result.Messages[i], want)
				}
			}
			if !result.Manifest.StartedAt.Equal(startedAt) || len(result.Manifest.Messages) != len(bodies) {
				t.Errorf("Manifest = %+v, want the draft's", result.Manifest)
			}
			collection := result.Manifest.Messages[0].History[1]
			if collection.Source == nil || collection.Source.Name != "Anna's mailbox" || collection.ReceivedAt != nil {
				t.Errorf("collection entry = %+v, want the draft's", collection)
			}
			imported := result.Manifest.Messages[0].History[2]
			if imported.Kind != "archive_import" || imported.SourceLabel != "MailArchiva" ||
				imported.ArchiveName != "export.tar.gz" || imported.EntryPath != "ab/cd/1234.eml" {
				t.Errorf("archive import entry = %+v, want the draft's", imported)
			}
			delivered := result.Manifest.Messages[0].History[3]
			if delivered.Kind != "smtp_delivery" || delivered.Source == nil || delivered.Source.Name != "Office Postfix" ||
				!delivered.Source.Removed || delivered.EnvelopeSender != nil {
				t.Errorf("delivery entry = %+v, want the draft's", delivered)
			}
		})
	}
}

// Each case breaks one rule, and the refusal names it.
func TestCheckRefusesWhatTheContractForbids(t *testing.T) {
	deflate := func(w *zip.Writer, header *zip.FileHeader) (io.Writer, error) {
		var compressed bytes.Buffer
		fw, _ := flate.NewWriter(&compressed, flate.BestCompression)
		fw.Write(bodies[0])
		fw.Close()
		header.Method = zip.Deflate
		header.CompressedSize64 = uint64(compressed.Len())
		raw, err := w.CreateRaw(header)
		if err != nil {
			return nil, err
		}
		_, err = raw.Write(compressed.Bytes())
		return io.Discard, err
	}

	tests := []struct {
		name  string
		draft func(d *draft)
		parts func(p []part) []part
		want  string
	}{
		{
			name:  "an entry with a data descriptor",
			parts: func(p []part) []part { p[0].create = (*zip.Writer).CreateHeader; return p },
			want:  "data descriptor",
		},
		{
			name:  "a compressed entry",
			parts: func(p []part) []part { p[0].create = deflate; return p },
			want:  "method 8",
		},
		{
			name: "a Unix mode",
			parts: func(p []part) []part {
				p[0].create = func(w *zip.Writer, header *zip.FileHeader) (io.Writer, error) {
					header.SetMode(0o644)
					return w.CreateRaw(header)
				}
				return p
			},
			want: "made on system 3",
		},
		{
			name:  "a directory entry",
			parts: func(p []part) []part { return append([]part{{name: "messages/"}}, p...) },
			want:  `"messages/"`,
		},
		{
			name: "SHA256SUMS after the manifest",
			parts: func(p []part) []part {
				n := len(p)
				p[n-2], p[n-1] = p[n-1], p[n-2]
				return p
			},
			want: "SHA256SUMS second to last",
		},
		{
			name:  "an .eml named for other bytes",
			draft: func(d *draft) { d.emls[0].data = bodies[1] },
			want:  "holds bytes whose SHA-256",
		},
		{
			name: "SHA256SUMS without a line",
			parts: func(p []part) []part {
				p[len(p)-2].data, _, _ = bytes.Cut(p[len(p)-2].data, []byte("\n"))
				return p
			},
			want: "one line per .eml entry",
		},
		{
			name:  "a manifest field the version doesn't define",
			draft: func(d *draft) { d.manifest["signature"] = "x" },
			want:  `field "signature"`,
		},
		{
			name:  "a manifest without a field",
			draft: func(d *draft) { delete(d.message(1), "first_archived_at") },
			want:  `messages[1] lacks the field "first_archived_at"`,
		},
		{
			name:  "null where the contract allows none",
			draft: func(d *draft) { d.manifest["exported_by"] = nil },
			want:  "exported_by is null",
		},
		{
			name:  "a time without milliseconds",
			draft: func(d *draft) { d.manifest["started_at"] = "2026-12-06T14:03:22Z" },
			want:  "started_at is",
		},
		{
			name:  "a time with an offset",
			draft: func(d *draft) { d.historyEntry(0, 1)["received_at"] = "2026-11-02T09:14:55.000+01:00" },
			want:  "received_at is",
		},
		{
			name:  "an import entry with a collection's field",
			draft: func(d *draft) { d.historyEntry(0, 0)["folder"] = "INBOX" },
			want:  `history[0] has the field "folder"`,
		},
		{
			name:  "a source without its removed flag",
			draft: func(d *draft) { delete(d.historyEntry(1, 1)["source"].(map[string]any), "removed") },
			want:  `source lacks the field "removed"`,
		},
		{
			name:  "an archive import entry without its entry path",
			draft: func(d *draft) { delete(d.historyEntry(1, 2), "entry_path") },
			want:  `history[2] lacks the field "entry_path"`,
		},
		{
			name:  "a delivery with its source's address",
			draft: func(d *draft) { d.historyEntry(0, 3)["source"].(map[string]any)["address"] = "k7q2" },
			want:  `history[3].source has the field "address"`,
		},
		{
			name:  "a delivery without its envelope sender",
			draft: func(d *draft) { delete(d.historyEntry(1, 3), "envelope_sender") },
			want:  `history[3] lacks the field "envelope_sender"`,
		},
		{
			name:  "an archive import entry with a null label",
			draft: func(d *draft) { d.historyEntry(0, 2)["source_label"] = nil },
			want:  "history[2].source_label is null",
		},
		{
			name:  "an archive import entry with an import's field",
			draft: func(d *draft) { d.historyEntry(0, 2)["file_name"] = "x.eml" },
			want:  `history[2] has the field "file_name"`,
		},
		{
			name:  "a history entry of another kind",
			draft: func(d *draft) { d.historyEntry(0, 0)["kind"] = "forward" },
			want:  `kind "forward"`,
		},
		{
			name:  "a number where the contract has a string",
			draft: func(d *draft) { d.manifest["export_id"] = 5 },
			want:  "decode manifest.json",
		},
		{
			name: "text that isn't UTF-8",
			parts: func(p []part) []part {
				manifest := &p[len(p)-1]
				manifest.data = bytes.Replace(manifest.data, []byte("Anna"), []byte("\xffnna"), 1)
				return p
			},
			want: "isn't valid UTF-8",
		},
		{
			name: "complete with a message left out",
			draft: func(d *draft) {
				d.leaveOut(1)
				d.manifest["result"] = "complete"
			},
			want: "result is complete with 1 left out",
		},
		{
			name:  "incomplete with nothing left out",
			draft: func(d *draft) { d.manifest["result"] = "incomplete" },
			want:  "incomplete with nothing left out",
		},
		{
			name:  "counts that miss an entry",
			draft: func(d *draft) { d.manifest["counts"].(map[string]any)["exported"] = 1 },
			want:  "counts.exported is 1",
		},
		{
			name: "a left-out message with a path",
			draft: func(d *draft) {
				d.leaveOut(1)
				d.message(1)["path"] = "messages/" + testutil.SHA256Hex(bodies[1]) + ".eml"
			},
			want: "was left out but has path",
		},
		{
			name: "an .eml the manifest calls left out",
			draft: func(d *draft) {
				d.message(1)["path"] = nil
				d.message(1)["status"] = "left_out_original_damaged"
			},
			want: "the manifest lists 1 as exported",
		},
		{
			name: "manifest entries in another order than the files",
			draft: func(d *draft) {
				messages := d.manifest["messages"].([]any)
				messages[0], messages[1] = messages[1], messages[0]
			},
			want: "isn't the file's next .eml entry",
		},
		{
			name:  "a size that isn't the file's",
			draft: func(d *draft) { d.message(0)["size"] = len(bodies[0]) + 1 },
			want:  "has size",
		},
		{
			name:  "a status the contract doesn't name",
			draft: func(d *draft) { d.message(0)["status"] = "skipped" },
			want:  `status "skipped"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDraft()
			if tt.draft != nil {
				tt.draft(d)
			}
			parts := d.parts(t)
			if tt.parts != nil {
				parts = tt.parts(parts)
			}
			_, _, err := inspect(zipOf(t, parts))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("inspect = %v, want an error naming %q", err, tt.want)
			}
		})
	}
}

// A file cut at an entry's middle or edge doesn't open, and the walk from the
// start finds only the entries before the cut.
func TestCheckCut(t *testing.T) {
	file := zipOf(t, newDraft().parts(t))
	reader, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	dataOf := func(index int) (start, end int64) {
		f := reader.File[index]
		start, err := f.DataOffset()
		if err != nil {
			t.Fatal(err)
		}
		return start, start + int64(f.UncompressedSize64)
	}
	names := []string{reader.File[0].Name, reader.File[1].Name, "SHA256SUMS", "manifest.json"}

	firstStart, firstEnd := dataOf(0)
	manifestStart, manifestEnd := dataOf(3)
	tests := []struct {
		name string
		cut  int64
		want []string
	}{
		{"inside the first .eml", (firstStart + firstEnd) / 2, nil},
		{"at the first .eml's last byte", firstEnd, names[:1]},
		{"inside manifest.json", (manifestStart + manifestEnd) / 2, names[:3]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := CheckCut(t, file[:tt.cut])
			if !slices.Equal(result.Entries, tt.want) || result.Manifest {
				t.Fatalf("CheckCut = %+v, want entries %v and no manifest", result, tt.want)
			}
		})
	}

	// Only a cut after manifest.json leaves it whole, the known gap. unzip
	// and Go's reader still refuse the file.
	t.Run("inside the central directory", func(t *testing.T) {
		result := CheckCut(t, file[:manifestEnd+10])
		if !slices.Equal(result.Entries, names) || !result.Manifest {
			t.Fatalf("CheckCut = %+v, want every entry and the manifest", result)
		}
	})
}
