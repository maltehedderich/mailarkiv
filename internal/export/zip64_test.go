package export

import (
	"archive/zip"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

const mib = 1 << 20

const zip64EndSignature = 0x06064b50

// fieldCheck is one header field's value and the value it should have.
type fieldCheck struct {
	what      string
	got, want uint64
}

// window is a stretch of the file that bigSink keeps, starting at start.
type window struct {
	start int64
	data  []byte
}

// bigSink stands in for a connection that takes a file too large to keep. It
// counts the bytes and keeps the last MiB and each window. It reads back
// only what it kept, so a reader that wants more fails.
type bigSink struct {
	written int64
	tail    []byte
	windows []window
}

func (s *bigSink) Write(p []byte) (int, error) {
	for _, w := range s.windows {
		from := max(w.start, s.written)
		to := min(w.start+int64(len(w.data)), s.written+int64(len(p)))
		if from < to {
			copy(w.data[from-w.start:], p[from-s.written:to-s.written])
		}
	}
	s.tail = append(s.tail, p...)
	if len(s.tail) > 2*mib {
		s.tail = append(s.tail[:0], s.tail[len(s.tail)-mib:]...)
	}
	s.written += int64(len(p))
	return len(p), nil
}

// last is the file's last MiB and the offset it starts at.
func (s *bigSink) last() ([]byte, int64) {
	tail := s.tail[max(0, len(s.tail)-mib):]
	return tail, s.written - int64(len(tail))
}

func (s *bigSink) ReadAt(p []byte, off int64) (int, error) {
	tail, tailStart := s.last()
	kept := append([]window{{start: tailStart, data: tail}}, s.windows...)
	for _, w := range kept {
		if off >= w.start && off+int64(len(p)) <= w.start+int64(len(w.data)) {
			return copy(p, w.data[off-w.start:]), nil
		}
	}
	return 0, fmt.Errorf("bytes %d to %d weren't kept", off, off+int64(len(p)))
}

// A file past 4 GiB uses ZIP64 only where 32 bits can't hold a value: in the
// central directory, for each entry that starts past 4 GiB, and in the end
// records. Every local header stays as it is in a small file, with its CRC-32
// and sizes and no ZIP64 field, so a reader that streams from the start
// needs nothing else. About 4.65 GB pass through the export's writer, made
// as they are written, so none of it sits in memory or on disk.
func TestZip64Layout(t *testing.T) {
	const (
		originals = 31
		size      = 150_000_000
		// A local header is 30 bytes, the name, and the 9-byte extended
		// timestamp field. The central header is 46 bytes, the name, the
		// same timestamp field, and the ZIP64 field when it needs one.
		localFixed   = 30 + 9
		centralFixed = 46 + 9
		// A ZIP64 extra field holding only the offset: its ID, its size, and
		// 8 bytes.
		zip64Offset = 4 + 8
		endRecords  = 56 + 20 + 22
	)
	le := binary.LittleEndian

	// Each original starts with its own line, so no two share a CRC-32. The
	// writer takes each hash as given, so stand-ins spare hashing 4.65 GB.
	body := func(i int) io.Reader {
		first := fmt.Sprintf("X-Original: %02d\r\n", i)
		return io.MultiReader(strings.NewReader(first), testutil.NewGenerated(size-int64(len(first))))
	}
	hashes := make([]string, originals)
	var sums strings.Builder
	for i := range hashes {
		hashes[i] = fmt.Sprintf("%064x", i+1)
		fmt.Fprintf(&sums, "%s  messages/%s.eml\n", hashes[i], hashes[i])
	}
	manifest := []byte("{\n  \"format\": \"mailarkiv-export\"\n}\n")

	type entry struct {
		name        string
		size, start int64
		crc         uint32
	}
	var want []entry
	var offset, centralSize int64
	add := func(name string, size int64, crc uint32) {
		want = append(want, entry{name: name, size: size, start: offset, crc: crc})
		centralSize += centralFixed + int64(len(name))
		if offset >= math.MaxUint32 {
			centralSize += zip64Offset
		}
		offset += localFixed + int64(len(name)) + size
	}
	for i, hash := range hashes {
		crc := crc32.NewIEEE()
		if _, err := io.Copy(crc, body(i)); err != nil {
			t.Fatal(err)
		}
		add("messages/"+hash+".eml", size, crc.Sum32())
	}
	add("SHA256SUMS", int64(sums.Len()), crc32.ChecksumIEEE([]byte(sums.String())))
	add("manifest.json", int64(len(manifest)), crc32.ChecksumIEEE(manifest))
	centralStart := offset

	// The last two originals and both closing entries start past 4 GiB.
	if want[28].start >= math.MaxUint32 || want[29].start < math.MaxUint32 {
		t.Fatalf("the 29th original starts at %d and the 30th at %d; the test needs 4 GiB between them", want[28].start, want[29].start)
	}

	sink := &bigSink{}
	for _, e := range want {
		sink.windows = append(sink.windows, window{start: e.start, data: make([]byte, localFixed+len(e.name))})
	}
	z := newZipWriter(sink, startedAt)
	for i, hash := range hashes {
		if err := z.addOriginal(hash, size, want[i].crc, body(i), nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := finishZip(z, manifest); err != nil {
		t.Fatal(err)
	}

	if wantSize := centralStart + centralSize + endRecords; sink.written != wantSize {
		t.Fatalf("the file has %d bytes, want %d", sink.written, wantSize)
	}

	for i, e := range want {
		l := sink.windows[i].data
		if le.Uint32(l) != localSignature {
			t.Fatalf("no local header at %d, where %s should start", e.start, e.name)
		}
		fields := extraFields(t, l[30+len(e.name):])
		checks := []fieldCheck{
			{"version needed", uint64(le.Uint16(l[4:])), zipVersion20},
			// Flag bit 3 would announce a data descriptor after the data.
			{"flag bit 3", uint64(le.Uint16(l[6:]) & 8), 0},
			{"method", uint64(le.Uint16(l[8:])), 0},
			{"CRC-32", uint64(le.Uint32(l[14:])), uint64(e.crc)},
			{"compressed size", uint64(le.Uint32(l[18:])), uint64(e.size)},
			{"size", uint64(le.Uint32(l[22:])), uint64(e.size)},
			{"name length", uint64(le.Uint16(l[26:])), uint64(len(e.name))},
			{"extra length", uint64(le.Uint16(l[28:])), 9},
		}
		for _, check := range checks {
			if check.got != check.want {
				t.Errorf("%s's local header: %s = %d, want %d", e.name, check.what, check.got, check.want)
			}
		}
		if name := string(l[30 : 30+len(e.name)]); name != e.name {
			t.Errorf("the local header at %d names %q, want %q", e.start, name, e.name)
		}
		if _, ok := fields[zip64ExtraID]; ok {
			t.Errorf("%s's local header has a ZIP64 field", e.name)
		}
	}

	tail, tailStart := sink.last()
	at := func(offset int64, length int) []byte {
		t.Helper()
		if offset < tailStart || offset+int64(length) > sink.written {
			t.Fatalf("bytes %d to %d aren't in the last MiB", offset, offset+int64(length))
		}
		return tail[offset-tailStart : offset-tailStart+int64(length)]
	}

	end := at(sink.written-22, 22)
	locator := at(sink.written-22-20, 20)
	end64Start := centralStart + centralSize
	end64 := at(end64Start, 56)
	ends := []fieldCheck{
		{"ZIP64 end record signature", uint64(le.Uint32(end64)), zip64EndSignature},
		{"ZIP64 end record size after its first 12 bytes", le.Uint64(end64[4:]), 44},
		{"ZIP64 end record disk", uint64(le.Uint32(end64[16:])), 0},
		{"ZIP64 end record central directory disk", uint64(le.Uint32(end64[20:])), 0},
		{"ZIP64 end record entries on this disk", le.Uint64(end64[24:]), uint64(len(want))},
		{"ZIP64 end record entries", le.Uint64(end64[32:]), uint64(len(want))},
		{"ZIP64 end record central directory size", le.Uint64(end64[40:]), uint64(centralSize)},
		{"ZIP64 end record central directory offset", le.Uint64(end64[48:]), uint64(centralStart)},
		{"locator signature", uint64(le.Uint32(locator)), zip64EndLocator},
		{"locator disk", uint64(le.Uint32(locator[4:])), 0},
		{"locator offset of the ZIP64 end record", le.Uint64(locator[8:]), uint64(end64Start)},
		{"locator disks", uint64(le.Uint32(locator[16:])), 1},
		{"end record signature", uint64(le.Uint32(end)), endSignature},
		// 0xFFFFFFFF sends readers to the ZIP64 record for the offset.
		{"end record central directory offset", uint64(le.Uint32(end[16:])), math.MaxUint32},
		{"end record comment length", uint64(le.Uint16(end[20:])), 0},
	}
	for _, check := range ends {
		if check.got != check.want {
			t.Errorf("%s = %d, want %d", check.what, check.got, check.want)
		}
	}
	// The count fits in 16 bits. It may stand there, or 0xFFFF may send
	// readers to the ZIP64 record.
	if count := le.Uint16(end[10:]); count != uint16(len(want)) && count != math.MaxUint16 {
		t.Errorf("end record entries = %d, want %d or 0xFFFF", count, len(want))
	}

	central := at(centralStart, int(centralSize))
	for _, e := range want {
		c := central
		nameLength, extraLength := int(le.Uint16(c[28:])), int(le.Uint16(c[30:]))
		central = c[46+nameLength+extraLength+int(le.Uint16(c[32:])):]
		if le.Uint32(c) != centralSignature || string(c[46:46+nameLength]) != e.name {
			t.Fatalf("the central directory has no entry for %s where it should be", e.name)
		}
		fields := extraFields(t, c[46+nameLength:46+nameLength+extraLength])
		zip64, hasZip64 := fields[zip64ExtraID]
		pastLimit := e.start >= math.MaxUint32
		if hasZip64 != pastLimit {
			t.Errorf("%s starts at %d; it has a ZIP64 field: %t, want %t", e.name, e.start, hasZip64, pastLimit)
		}
		checks := []fieldCheck{
			{"flag bit 3", uint64(le.Uint16(c[8:]) & 8), 0},
			{"method", uint64(le.Uint16(c[10:])), 0},
			{"CRC-32", uint64(le.Uint32(c[16:])), uint64(e.crc)},
			{"compressed size", uint64(le.Uint32(c[20:])), uint64(e.size)},
			{"size", uint64(le.Uint32(c[24:])), uint64(e.size)},
		}
		if pastLimit {
			checks = append(checks,
				// A ZIP64 field holds only the values whose 32-bit field is
				// 0xFFFFFFFF, here the offset alone.
				fieldCheck{"offset field", uint64(le.Uint32(c[42:])), math.MaxUint32},
				fieldCheck{"ZIP64 field length", uint64(len(zip64)), 8},
				// APPNOTE 4.4.3.2: 4.5 marks ZIP64 extensions.
				fieldCheck{"version needed is at least 45", uint64(min(le.Uint16(c[6:]), 45)), 45},
			)
			if len(zip64) == 8 {
				checks = append(checks, fieldCheck{"ZIP64 offset", le.Uint64(zip64), uint64(e.start)})
			}
		} else {
			checks = append(checks, fieldCheck{"offset", uint64(le.Uint32(c[42:])), uint64(e.start)})
		}
		for _, check := range checks {
			if check.got != check.want {
				t.Errorf("%s's central header: %s = %d, want %d", e.name, check.what, check.got, check.want)
			}
		}
	}

	// Go's own reader finds every entry from the kept bytes alone: the end
	// records, the central directory, and each local header.
	reader, err := zip.NewReader(sink, sink.written)
	if err != nil {
		t.Fatalf("archive/zip can't open the file: %v", err)
	}
	if len(reader.File) != len(want) {
		t.Fatalf("archive/zip finds %d entries, want %d", len(reader.File), len(want))
	}
	for i, f := range reader.File {
		e := want[i]
		dataStart, err := f.DataOffset()
		if err != nil {
			t.Fatalf("archive/zip can't read %s's local header: %v", e.name, err)
		}
		if f.Name != e.name || f.CRC32 != e.crc || f.UncompressedSize64 != uint64(e.size) ||
			dataStart != e.start+localFixed+int64(len(e.name)) {
			t.Errorf("archive/zip reads entry %d as %s, CRC-32 %08x, %d bytes from %d; want %s, %08x, %d bytes from %d",
				i, f.Name, f.CRC32, f.UncompressedSize64, dataStart,
				e.name, e.crc, e.size, e.start+localFixed+int64(len(e.name)))
		}
	}
}
