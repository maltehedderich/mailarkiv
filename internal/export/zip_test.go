package export

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// The start time the contract's examples use.
var startedAt = time.Date(2026, 12, 6, 14, 3, 22, 418_000_000, time.UTC)

// The MS-DOS date and time of startedAt: the date is day + month<<5 +
// (year-1980)<<9, and the time is second/2 + minute<<5 + hour<<11.
const (
	wantDosDate = 6 + 12<<5 + (2026-1980)<<9
	wantDosTime = 22/2 + 3<<5 + 14<<11
)

const (
	localSignature   = 0x04034b50
	centralSignature = 0x02014b50
	endSignature     = 0x06054b50
	zip64EndLocator  = 0x07064b50
	extTimestampID   = 0x5455
	zip64ExtraID     = 0x0001
)

// rawEntry is one entry as its local header and its central directory header
// record it.
type rawEntry struct {
	name                           string
	creator, flags, method         uint16
	dosTime, dosDate               uint16
	crc32                          uint32
	compressedSize, size           uint32
	internalAttrs                  uint16
	externalAttrs                  uint32
	localExtra, centralExtra       []byte
	data                           []byte
	localFlags, localMethod        uint16
	localDosTime, localDosDate     uint16
	localCRC32                     uint32
	localCompressedSize, localSize uint32
}

// readRaw reads a ZIP file without archive/zip, so it sees the bytes a
// streaming reader or another tool sees. It expects no comment and no ZIP64
// end records.
func readRaw(t *testing.T, file []byte) []rawEntry {
	t.Helper()
	le := binary.LittleEndian
	end := len(file) - 22
	if end < 0 || le.Uint32(file[end:]) != endSignature {
		t.Fatalf("the file doesn't end with a 22-byte end of central directory record")
	}
	if end >= 20 && le.Uint32(file[end-20:]) == zip64EndLocator {
		t.Fatal("the file has ZIP64 end records")
	}
	count := int(le.Uint16(file[end+10:]))
	offset := int(le.Uint32(file[end+16:]))

	entries := make([]rawEntry, count)
	for i := range entries {
		c := file[offset:]
		if le.Uint32(c) != centralSignature {
			t.Fatalf("central directory entry %d has no signature", i)
		}
		nameLength, extraLength, commentLength := int(le.Uint16(c[28:])), int(le.Uint16(c[30:])), int(le.Uint16(c[32:]))
		e := rawEntry{
			creator:        le.Uint16(c[4:]),
			flags:          le.Uint16(c[8:]),
			method:         le.Uint16(c[10:]),
			dosTime:        le.Uint16(c[12:]),
			dosDate:        le.Uint16(c[14:]),
			crc32:          le.Uint32(c[16:]),
			compressedSize: le.Uint32(c[20:]),
			size:           le.Uint32(c[24:]),
			internalAttrs:  le.Uint16(c[36:]),
			externalAttrs:  le.Uint32(c[38:]),
			name:           string(c[46 : 46+nameLength]),
			centralExtra:   c[46+nameLength : 46+nameLength+extraLength],
		}
		local := int(le.Uint32(c[42:]))
		offset += 46 + nameLength + extraLength + commentLength

		l := file[local:]
		if le.Uint32(l) != localSignature {
			t.Fatalf("%s's local header has no signature", e.name)
		}
		localName, localExtra := int(le.Uint16(l[26:])), int(le.Uint16(l[28:]))
		if got := string(l[30 : 30+localName]); got != e.name {
			t.Fatalf("the local header names %q, the central directory %q", got, e.name)
		}
		e.localFlags = le.Uint16(l[6:])
		e.localMethod = le.Uint16(l[8:])
		e.localDosTime = le.Uint16(l[10:])
		e.localDosDate = le.Uint16(l[12:])
		e.localCRC32 = le.Uint32(l[14:])
		e.localCompressedSize = le.Uint32(l[18:])
		e.localSize = le.Uint32(l[22:])
		e.localExtra = l[30+localName : 30+localName+localExtra]
		start := local + 30 + localName + localExtra
		e.data = file[start : start+int(e.localSize)]
		entries[i] = e
	}
	return entries
}

// extraFields splits a header's extra field into its blocks by ID.
func extraFields(t *testing.T, extra []byte) map[uint16][]byte {
	t.Helper()
	fields := map[uint16][]byte{}
	for len(extra) > 0 {
		if len(extra) < 4 {
			t.Fatalf("extra field ends inside a block header: %x", extra)
		}
		id, size := binary.LittleEndian.Uint16(extra), int(binary.LittleEndian.Uint16(extra[2:]))
		fields[id] = extra[4 : 4+size]
		extra = extra[4+size:]
	}
	return fields
}

// The writer alone, with originals made here: every property in the export
// file contract's ZIP table.
func TestZipProperties(t *testing.T) {
	originals := [][]byte{
		[]byte("Subject: first\r\n\r\nBody\r\n"),
		[]byte("Subject: second\n\nline\rline\r\n\x00\xff"),
		bytes.Repeat([]byte("0123456789abcdef"), 10_000),
	}
	manifest := []byte("{\n  \"format\": \"mailarkiv-export\"\n}\n")

	var file bytes.Buffer
	z := newZipWriter(&file, startedAt.In(time.FixedZone("CET", 3600)))
	for _, original := range originals {
		err := z.addOriginal(testutil.SHA256Hex(original), int64(len(original)), crc32.ChecksumIEEE(original), bytes.NewReader(original), nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := finishZip(z, manifest); err != nil {
		t.Fatal(err)
	}

	var sums strings.Builder
	for _, original := range originals {
		fmt.Fprintf(&sums, "%s  messages/%s.eml\n", testutil.SHA256Hex(original), testutil.SHA256Hex(original))
	}
	want := []struct {
		name string
		data []byte
	}{
		{"messages/" + testutil.SHA256Hex(originals[0]) + ".eml", originals[0]},
		{"messages/" + testutil.SHA256Hex(originals[1]) + ".eml", originals[1]},
		{"messages/" + testutil.SHA256Hex(originals[2]) + ".eml", originals[2]},
		{"SHA256SUMS", []byte(sums.String())},
		{"manifest.json", manifest},
	}

	entries := readRaw(t, file.Bytes())
	if len(entries) != len(want) {
		t.Fatalf("the file has %d entries, want %d", len(entries), len(want))
	}
	for i, e := range entries {
		w := want[i]
		if e.name != w.name {
			t.Fatalf("entry %d is %q, want %q", i, e.name, w.name)
		}
		if !bytes.Equal(e.data, w.data) {
			t.Errorf("%s holds %q, want %q", e.name, e.data, w.data)
		}
		crc, size := crc32.ChecksumIEEE(w.data), uint32(len(w.data))
		checks := []struct {
			what      string
			got, want uint64
		}{
			{"method", uint64(e.method), 0},
			{"local method", uint64(e.localMethod), 0},
			// Flag bit 3 would announce a data descriptor, and bit 11 a UTF-8
			// name. Neither applies.
			{"flags", uint64(e.flags), 0},
			{"local flags", uint64(e.localFlags), 0},
			{"local CRC-32", uint64(e.localCRC32), uint64(crc)},
			{"local compressed size", uint64(e.localCompressedSize), uint64(size)},
			{"local size", uint64(e.localSize), uint64(size)},
			{"CRC-32", uint64(e.crc32), uint64(crc)},
			{"compressed size", uint64(e.compressedSize), uint64(size)},
			{"size", uint64(e.size), uint64(size)},
			// The high byte of the creator version names the system. 0 is
			// MS-DOS, so no tool applies a Unix mode.
			{"creator system", uint64(e.creator >> 8), 0},
			// Internal attributes 0 mark the entry as binary.
			{"internal attributes", uint64(e.internalAttrs), 0},
			{"Unix mode", uint64(e.externalAttrs >> 16), 0},
			{"MS-DOS date", uint64(e.dosDate), wantDosDate},
			{"MS-DOS time", uint64(e.dosTime), wantDosTime},
			{"local MS-DOS date", uint64(e.localDosDate), wantDosDate},
			{"local MS-DOS time", uint64(e.localDosTime), wantDosTime},
		}
		for _, check := range checks {
			if check.got != check.want {
				t.Errorf("%s: %s = %d, want %d", e.name, check.what, check.got, check.want)
			}
		}
		for _, extra := range []struct {
			where string
			data  []byte
		}{{"local", e.localExtra}, {"central", e.centralExtra}} {
			fields := extraFields(t, extra.data)
			if _, ok := fields[zip64ExtraID]; ok {
				t.Errorf("%s: the %s header has a ZIP64 field in a file under 4 GiB", e.name, extra.where)
			}
			// Flags 1 says only the modification time follows, as seconds
			// since 1970 in UTC.
			wantTime := binary.LittleEndian.AppendUint32([]byte{1}, uint32(startedAt.Unix()))
			if got := fields[extTimestampID]; !bytes.Equal(got, wantTime) {
				t.Errorf("%s: the %s extended timestamp is %x, want %x", e.name, extra.where, got, wantTime)
			}
		}
	}
}

// SHA256SUMS is plain text for sha256sum -c: no byte order mark, and one line
// per original, in the order written.
func TestZipChecksumLines(t *testing.T) {
	var file bytes.Buffer
	z := newZipWriter(&file, startedAt)
	original := []byte("Subject: only\r\n\r\nBody\r\n")
	if err := z.addOriginal(testutil.SHA256Hex(original), int64(len(original)), crc32.ChecksumIEEE(original), bytes.NewReader(original), nil); err != nil {
		t.Fatal(err)
	}
	if err := finishZip(z, []byte("{}\n")); err != nil {
		t.Fatal(err)
	}

	entries := readRaw(t, file.Bytes())
	sums := entries[len(entries)-2]
	want := testutil.SHA256Hex(original) + "  messages/" + testutil.SHA256Hex(original) + ".eml\n"
	if sums.name != "SHA256SUMS" || string(sums.data) != want {
		t.Fatalf("%s holds %q, want SHA256SUMS holding %q", sums.name, sums.data, want)
	}
}

// The manifest is JSON for people as well as programs: two-space indentation,
// a final line feed, names exactly as recorded, and times in UTC with
// milliseconds.
func TestManifestEncoding(t *testing.T) {
	path := "messages/" + strings.Repeat("ab", 32) + ".eml"
	m := manifest{
		Format:           "mailarkiv-export",
		FormatVersion:    1,
		MailarkivVersion: "v0.4.0",
		ExportID:         "5Vq0cXJ3m1o4b2s9n8k7aA",
		StartedAt:        manifestTime(startedAt.In(time.FixedZone("CET", 3600))),
		ExportedBy:       "<b>&co@example.test",
		Result:           "complete",
		Counts:           manifestCounts{Selected: 1, Exported: 1, LeftOut: 0},
		Messages: []manifestMessage{{
			Path:            &path,
			SHA256:          strings.Repeat("ab", 32),
			Size:            18234,
			MessageID:       17,
			FirstArchivedAt: manifestTime(time.Date(2026, 11, 2, 8, 15, 1, 0, time.UTC)),
			Status:          "exported",
			History:         []historyEntry{},
		}},
	}

	var written bytes.Buffer
	if err := writeManifest(&written, m); err != nil {
		t.Fatal(err)
	}
	got := written.Bytes()

	want := `{
  "format": "mailarkiv-export",
  "format_version": 1,
  "mailarkiv_version": "v0.4.0",
  "export_id": "5Vq0cXJ3m1o4b2s9n8k7aA",
  "started_at": "2026-12-06T14:03:22.418Z",
  "exported_by": "<b>&co@example.test",
  "result": "complete",
  "counts": {
    "selected": 1,
    "exported": 1,
    "left_out": 0
  },
  "messages": [
    {
      "path": "` + path + `",
      "sha256": "` + strings.Repeat("ab", 32) + `",
      "size": 18234,
      "message_id": 17,
      "first_archived_at": "2026-11-02T08:15:01.000Z",
      "status": "exported",
      "history": []
    }
  ]
}
`
	if string(got) != want {
		t.Fatalf("manifest =\n%s\nwant\n%s", got, want)
	}
}

// Written one message at a time, the manifest has the bytes encoding/json
// gives the whole document with the same settings: separators, nesting, a
// left-out message's null path, every kind of history entry, and no messages.
func TestManifestStreamsAsOneDocument(t *testing.T) {
	path := "messages/" + strings.Repeat("cd", 32) + ".eml"
	fileName := "<b>&amp;</b>\x07\u202e../../etc/passwd"
	receivedAt := manifestTime(time.Date(2026, 11, 2, 8, 14, 55, 0, time.UTC))
	at := manifestTime(time.Date(2026, 11, 3, 6, 0, 12, 250_000_000, time.UTC))
	messages := []manifestMessage{
		{Path: &path, SHA256: strings.Repeat("cd", 32), Size: 18234, MessageID: 17, FirstArchivedAt: at, Status: "exported",
			History: []historyEntry{
				importHistory{Kind: "import", RecordedAt: at, AccountEmail: "admin@example.test", FileName: &fileName},
				importHistory{Kind: "import", RecordedAt: at, AccountEmail: "admin@example.test"},
				collectionHistory{Kind: "collection", RecordedAt: at, Folder: "INBOX", ReceivedAt: &receivedAt,
					Source: historySource{Name: "Anna's <mailbox>", Server: "imap.example.test", UserName: "anna"}},
				collectionHistory{Kind: "collection", RecordedAt: at, Folder: "Sent & old",
					Source: historySource{Name: "gone", Server: "imap.example.test", UserName: "bo", Removed: true}},
				archiveImportHistory{Kind: "archive_import", RecordedAt: at, SourceLabel: "Mail<Archiva>",
					ArchiveName: "export & old.tar.gz", EntryPath: "ab/" + fileName},
			}},
		{SHA256: strings.Repeat("ef", 32), Size: 9001, MessageID: 12, FirstArchivedAt: at, Status: "left_out_original_damaged",
			History: []historyEntry{}},
		{Path: &path, SHA256: strings.Repeat("01", 32), Size: 1, MessageID: 3, FirstArchivedAt: at, Status: "exported",
			History: []historyEntry{importHistory{Kind: "import", RecordedAt: at, AccountEmail: "x@example.test"}}},
	}
	for _, count := range []int{0, 1, len(messages)} {
		m := manifest{
			Format: "mailarkiv-export", FormatVersion: 1, MailarkivVersion: "(devel)", ExportID: "5Vq0cXJ3m1o4b2s9n8k7aA",
			StartedAt: manifestTime(startedAt), ExportedBy: "admin@example.test", Result: "incomplete",
			Counts: manifestCounts{Selected: count}, Messages: messages[:count],
		}
		var want bytes.Buffer
		encoder := json.NewEncoder(&want)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(m); err != nil {
			t.Fatal(err)
		}

		var got bytes.Buffer
		if err := writeManifest(&got, m); err != nil {
			t.Fatalf("%d messages: %v", count, err)
		}
		if got.String() != want.String() {
			t.Errorf("%d messages: manifest =\n%s\nwant\n%s", count, got.String(), want.String())
		}
	}
}

// finishZip writes the closing entries and the central directory, as Send
// does without its checks between them.
func finishZip(z *zipWriter, manifest []byte) error {
	if err := z.addSums(); err != nil {
		return err
	}
	write := func(w io.Writer) error {
		_, err := w.Write(manifest)
		return err
	}
	if err := z.addManifest(write, nil); err != nil {
		return err
	}
	return z.close()
}
