package export

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"time"
)

// zipVersion20 is ZIP version 2.0 made on MS-DOS. A creator system of MS-DOS
// carries no Unix mode, so tools apply the umask.
const zipVersion20 = 20

// zipWriter writes an export file. Every entry is stored, with its CRC-32
// and both sizes in its local header and no data descriptor, so a reader
// that streams from the start needs nothing else. An entry's size and CRC-32
// must be known before its bytes, which the check of each original provides.
type zipWriter struct {
	zip      *zip.Writer
	modified time.Time
	sums     bytes.Buffer
	// entries counts the entries started.
	entries int
}

// newZipWriter dates every entry at startedAt.
func newZipWriter(w io.Writer, startedAt time.Time) *zipWriter {
	return &zipWriter{zip: zip.NewWriter(w), modified: startedAt.UTC()}
}

// addOriginal writes an original as messages/<hash>.eml and adds its line to
// SHA256SUMS. halfway runs once half of the bytes are written.
func (z *zipWriter) addOriginal(hash string, size int64, crc uint32, body io.Reader, halfway func() error) error {
	name := emlPath(hash)
	write := func(w io.Writer) error {
		_, err := io.CopyN(w, body, size)
		return err
	}
	if err := z.add(name, size, crc, write, halfway); err != nil {
		return err
	}
	fmt.Fprintf(&z.sums, "%s  %s\n", hash, name)
	return nil
}

// emlPath is an original's path in the file. The name comes from the content
// hash alone, so no recorded text can form a path.
func emlPath(hash string) string { return "messages/" + hash + ".eml" }

// addSums writes SHA256SUMS, with a line for each original written.
func (z *zipWriter) addSums() error {
	sums := z.sums.Bytes()
	write := func(w io.Writer) error {
		_, err := w.Write(sums)
		return err
	}
	return z.add("SHA256SUMS", int64(len(sums)), crc32.ChecksumIEEE(sums), write, nil)
}

// addManifest writes manifest.json, which must be the last entry. write
// runs twice: once for the size and CRC-32 that the local header holds, and
// once into the entry, so a large manifest is never held whole. halfway runs
// once half of it is written.
func (z *zipWriter) addManifest(write func(io.Writer) error, halfway func() error) error {
	crc := crc32.NewIEEE()
	measured := &entryWriter{w: crc}
	if err := write(measured); err != nil {
		return err
	}
	return z.add("manifest.json", measured.written, crc.Sum32(), write, halfway)
}

// close writes the central directory and the end records.
func (z *zipWriter) close() error { return z.zip.Close() }

// flush hands what the writer holds to the connection.
func (z *zipWriter) flush() error { return z.zip.Flush() }

// add writes one entry of size bytes through write. A nil halfway is
// skipped.
func (z *zipWriter) add(name string, size int64, crc uint32, write func(io.Writer) error, halfway func() error) error {
	z.entries++
	header := &zip.FileHeader{
		Name:               name,
		Method:             zip.Store,
		CreatorVersion:     zipVersion20,
		ReaderVersion:      zipVersion20,
		CRC32:              crc,
		CompressedSize64:   uint64(size),
		UncompressedSize64: uint64(size),
		Extra:              extendedTimestamp(z.modified),
	}
	// CreateHeader would fill these from Modified, but it always adds a data
	// descriptor. CreateRaw writes the header as given.
	//lint:ignore SA1019 CreateRaw ignores Modified, so only these fields reach the header.
	header.ModifiedDate, header.ModifiedTime = msDosTime(z.modified)
	w, err := z.zip.CreateRaw(header)
	if err != nil {
		return err
	}
	entry := &entryWriter{w: w, half: size / 2, halfway: halfway}
	if err := write(entry); err != nil {
		return err
	}
	if err := entry.runHalfway(); err != nil {
		return err
	}
	// The local header already holds the size, so a different count would
	// leave a file that no reader can follow.
	if entry.written != size {
		return fmt.Errorf("wrote %d bytes of %s, whose header says %d", entry.written, name, size)
	}
	return nil
}

// entryWriter passes an entry's bytes on and counts them. halfway, when set,
// runs once the first half bytes have passed.
type entryWriter struct {
	w       io.Writer
	written int64
	half    int64
	halfway func() error
}

func (e *entryWriter) Write(p []byte) (int, error) {
	if e.halfway == nil || e.written+int64(len(p)) < e.half {
		n, err := e.w.Write(p)
		e.written += int64(n)
		return n, err
	}
	first := e.half - e.written
	n, err := e.w.Write(p[:first])
	e.written += int64(n)
	if err != nil {
		return n, err
	}
	if err := e.runHalfway(); err != nil {
		return n, err
	}
	m, err := e.w.Write(p[first:])
	e.written += int64(m)
	return n + m, err
}

// runHalfway runs halfway unless it already ran. An entry too short to reach
// its half, which is only an empty one, runs it after its bytes.
func (e *entryWriter) runHalfway() error {
	if e.halfway == nil {
		return nil
	}
	halfway := e.halfway
	e.halfway = nil
	return halfway()
}

// msDosTime is t in the MS-DOS date and time fields, to two seconds.
func msDosTime(t time.Time) (date, clock uint16) {
	date = uint16(t.Day() + int(t.Month())<<5 + (t.Year()-1980)<<9)
	clock = uint16(t.Second()/2 + t.Minute()<<5 + t.Hour()<<11)
	return date, clock
}

// extendedTimestamp is the Info-ZIP extended timestamp field with only the
// modification time, in seconds since 1970. It reads the same in the local
// and the central header.
func extendedTimestamp(t time.Time) []byte {
	field := []byte{0x55, 0x54, 5, 0, 1}
	return binary.LittleEndian.AppendUint32(field, uint32(t.Unix()))
}
