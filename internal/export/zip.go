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
	if err := z.add(name, size, crc, body, halfway); err != nil {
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
	return z.addBytes("SHA256SUMS", z.sums.Bytes(), nil)
}

// addManifest writes manifest.json, which must be the last entry.
// halfway runs once half of it is written.
func (z *zipWriter) addManifest(manifest []byte, halfway func() error) error {
	return z.addBytes("manifest.json", manifest, halfway)
}

func (z *zipWriter) addBytes(name string, data []byte, halfway func() error) error {
	return z.add(name, int64(len(data)), crc32.ChecksumIEEE(data), bytes.NewReader(data), halfway)
}

// close writes the central directory and the end records.
func (z *zipWriter) close() error { return z.zip.Close() }

// flush hands what the writer holds to the connection.
func (z *zipWriter) flush() error { return z.zip.Flush() }

// add writes one entry of size bytes from body. A nil halfway is skipped.
func (z *zipWriter) add(name string, size int64, crc uint32, body io.Reader, halfway func() error) error {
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
	if halfway == nil {
		_, err = io.CopyN(w, body, size)
		return err
	}
	if _, err := io.CopyN(w, body, size/2); err != nil {
		return err
	}
	if err := halfway(); err != nil {
		return err
	}
	_, err = io.CopyN(w, body, size-size/2)
	return err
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
