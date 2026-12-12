package bulkimport

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/archive"
)

// holeWriter writes to a file and turns each write of zeros into a hole, so
// a tar of 150 MB entries takes next to no space or memory.
type holeWriter struct {
	file *os.File
}

// zeros is the only buffer holeWriter turns into holes, so it needn't read
// what it writes.
var zeros = make([]byte, 1<<20)

func (w holeWriter) Write(p []byte) (int, error) {
	if len(p) > 0 && &p[0] == &zeros[0] {
		if _, err := w.file.Seek(int64(len(p)), io.SeekCurrent); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	return w.file.Write(p)
}

// sparseTar writes tar entries whose bodies are a header line and then
// zeros, into a new file named name.
type sparseTar struct {
	t    *testing.T
	file *os.File
	w    *tar.Writer
}

func newSparseTar(t *testing.T, name string) *sparseTar {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return &sparseTar{t: t, file: file, w: tar.NewWriter(holeWriter{file})}
}

// add writes an entry whose header claims claimed bytes and whose body is
// head and then zeros up to written bytes.
func (s *sparseTar) add(name string, head []byte, claimed, written int64) {
	s.t.Helper()
	if err := s.w.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o600, Size: claimed}); err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.w.Write(head); err != nil {
		s.t.Fatal(err)
	}
	for left := written - int64(len(head)); left > 0; {
		chunk := zeros[:min(left, int64(len(zeros)))]
		if _, err := s.w.Write(chunk); err != nil {
			s.t.Fatal(err)
		}
		left -= int64(len(chunk))
	}
}

// finish ends the file where the last write ended, without the tar's end
// when cut is set.
func (s *sparseTar) finish(cut bool) string {
	s.t.Helper()
	if !cut {
		if err := s.w.Close(); err != nil {
			s.t.Fatal(err)
		}
	}
	// A hole at the end is only part of the file once its length covers it.
	end, err := s.file.Seek(0, io.SeekCurrent)
	if err != nil {
		s.t.Fatal(err)
	}
	if err := s.file.Truncate(end); err != nil {
		s.t.Fatal(err)
	}
	return s.file.Name()
}

// zeroPaddedHash is the SHA-256 of head followed by zeros, size bytes in all.
func zeroPaddedHash(head []byte, size int64) string {
	hash := sha256.New()
	hash.Write(head)
	for left := size - int64(len(head)); left > 0; {
		n := min(left, int64(len(zeros)))
		hash.Write(zeros[:n])
		left -= n
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// An entry one byte over the limit is rejected after reading one byte past
// it, whatever its header claims, and an entry exactly at the limit is
// stored.
func TestSizeLimit(t *testing.T) {
	overHead := []byte("From: sender@example.test\r\nSubject: Over the limit\r\n\r\n")
	exactHead := []byte("From: sender@example.test\r\nSubject: At the limit\r\n\r\n")
	claimHead := []byte("From: sender@example.test\r\nSubject: Claims more\r\n\r\n")
	sparse := newSparseTar(t, "large.tar")
	sparse.add("over.eml", overHead, archive.MaxSize+1000, archive.MaxSize+1000)
	sparse.add("exact.eml", exactHead, archive.MaxSize, archive.MaxSize)
	sparse.add("after.eml", message(1), int64(len(message(1))), int64(len(message(1))))
	// The file ends one byte past the limit, before the size the header
	// claims. Reading a further byte of this entry would fail and stop the
	// import there, instead of rejecting it.
	sparse.add("claims-more.eml", claimHead, archive.MaxSize+1000, archive.MaxSize+1)
	path := sparse.finish(true)

	f := newFixture(t)
	report := f.importFile(t, path)

	assertCounts(t, report, Counts{Imported: 2, Rejected: 2})
	want := []Rejection{{"over.eml", TooLarge}, {"claims-more.eml", TooLarge}}
	if !slices.Equal(report.Rejected, want) {
		t.Errorf("rejected = %v, want %v", report.Rejected, want)
	}
	// Moving past the last entry finds the file's early end.
	assertStop(t, report, ArchiveDamaged, "")

	messages := f.messages(t)
	f.assertImportedOnce(t, messages, message(1), "large.tar", "after.eml")
	exact, ok := messages[zeroPaddedHash(exactHead, archive.MaxSize)]
	if !ok {
		t.Fatal("the entry at the limit wasn't stored")
	}
	if exact.Size != archive.MaxSize {
		t.Errorf("the entry at the limit is %d bytes, want %d", exact.Size, archive.MaxSize)
	}
	stored, err := os.Open(f.blobPath(exact.ContentHash))
	if err != nil {
		t.Fatal(err)
	}
	defer stored.Close()
	hash := sha256.New()
	if n, err := io.Copy(hash, stored); err != nil || n != archive.MaxSize || hex.EncodeToString(hash.Sum(nil)) != exact.ContentHash {
		t.Errorf("the stored original has %d bytes and hash %x (%v), want %d bytes and hash %s",
			n, hash.Sum(nil), err, archive.MaxSize, exact.ContentHash)
	}
	if n := f.blobCount(t); n != 2 {
		t.Errorf("blobs/ holds %d files, want 2", n)
	}
	f.assertNoTempFiles(t)
}

// A header that claims a large entry decides nothing: the entry is read, and
// its early end stops the import there.
func TestHeaderSizeDecidesNothing(t *testing.T) {
	sparse := newSparseTar(t, "claims.tar")
	sparse.add("one.eml", message(1), int64(len(message(1))), int64(len(message(1))))
	sparse.add("huge-claim.eml", message(2), 1<<40, int64(len(message(2))))
	path := sparse.finish(true)

	f := newFixture(t)
	report := f.importFile(t, path)

	assertCounts(t, report, Counts{Imported: 1})
	assertStop(t, report, ArchiveDamaged, "huge-claim.eml")
	f.assertNoBlob(t, message(2))
	f.assertNoTempFiles(t)
}

// deflatedZeros is a deflate stream of head and then zeros, size bytes in
// all. Each piece is compressed on its own and flushed, so the pieces join
// into one stream, and a 1 MB piece of zeros is compressed once and repeated.
func deflatedZeros(t *testing.T, head []byte, size int64) []byte {
	t.Helper()
	piece := func(data []byte, final bool) []byte {
		var out bytes.Buffer
		w, err := flate.NewWriter(&out, flate.BestSpeed)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
		if final {
			err = w.Close()
		} else {
			err = w.Flush()
		}
		if err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	first := append(slices.Clone(head), zeros[:len(zeros)-len(head)]...)
	stream := piece(first, false)
	repeated := piece(zeros, false)
	left := size - int64(len(first))
	for ; left >= int64(len(zeros)); left -= int64(len(zeros)) {
		stream = append(stream, repeated...)
	}
	stream = append(stream, piece(zeros[:left], false)...)
	return append(stream, piece(nil, true)...)
}

// For ZIP, reading an entry to its end checks its CRC-32, and reading past
// the size its header claims fails. Both entries here have a wrong CRC-32,
// and the second claims exactly MaxSize+1 bytes, so only a read that stops
// at MaxSize+1 bytes rejects them as too large.
func TestZIPSizeLimit(t *testing.T) {
	const wrongCRC = 0xdeadbeef
	overHead := []byte("From: sender@example.test\r\nSubject: Over the limit\r\n\r\n")
	lessHead := []byte("From: sender@example.test\r\nSubject: Claims less\r\n\r\n")
	entry := func(name string, head []byte, claimed int64) zipEntry {
		body := deflatedZeros(t, head, archive.MaxSize+1000)
		return zipEntry{
			header: zip.FileHeader{
				Name: name, Method: zip.Deflate, CRC32: wrongCRC,
				CompressedSize64: uint64(len(body)), UncompressedSize64: uint64(claimed),
			},
			body: body,
			raw:  true,
		}
	}
	content := zipBytes(t,
		entry("over.eml", overHead, archive.MaxSize+1000),
		entry("claims-less.eml", lessHead, archive.MaxSize+1),
		zipped("after.eml", zip.Deflate, message(1)),
	)

	f := newFixture(t)
	report := f.importFile(t, writeArchive(t, "large.zip", content))

	assertNoStop(t, report)
	assertCounts(t, report, Counts{Imported: 1, Rejected: 2})
	want := []Rejection{{"over.eml", TooLarge}, {"claims-less.eml", TooLarge}}
	if !slices.Equal(report.Rejected, want) {
		t.Errorf("rejected = %v, want %v", report.Rejected, want)
	}
	f.assertImportedOnce(t, f.messages(t), message(1), "large.zip", "after.eml")
	if n := f.blobCount(t); n != 1 {
		t.Errorf("blobs/ holds %d files, want 1", n)
	}
	f.assertNoTempFiles(t)
}
