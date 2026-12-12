package bulkimport

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

var (
	// ErrNotArchive means the file isn't a regular file, or its content is
	// none of tar, tar.gz, and ZIP.
	ErrNotArchive = errors.New("not a tar, tar.gz, or ZIP file")
	// ErrZIPEndDamaged means a ZIP file's central directory, which locates
	// its entries, can't be read.
	ErrZIPEndDamaged = errors.New("the ZIP file's end is missing or damaged")
	// ErrDamaged means Check found a tar.gz file cut short or damaged.
	ErrDamaged = errors.New("the archive ends early or is damaged")
)

// streamBufferSize is how much of a tar stream is read ahead.
const streamBufferSize = 64 << 10

// tarBlockSize is the size of a tar header, which holds "ustar" at offset 257.
const tarBlockSize = 512

var (
	gzipMagic      = []byte{0x1f, 0x8b}
	zipLocalHeader = []byte("PK\x03\x04")
	// An empty ZIP file holds only its end record.
	zipEndRecord = []byte("PK\x05\x06")
	ustarMagic   = []byte("ustar")
)

// File is an archive file whose format is known. Exactly one of stream and
// zip is set.
type File struct {
	// name is the file's name, without its folder, in its recorded form.
	name string
	// stream is the tar stream of a tar or tar.gz file.
	stream io.Reader
	// gzip decompresses a tar.gz file. It is read to its end after the tar's
	// end, so its checksum is checked.
	gzip *gzip.Reader
	// source is the file under a tar.gz, which Check rewinds.
	source io.ReadSeeker
	// checked is set once a tar.gz has passed Check.
	checked bool
	zip     *zip.Reader
	file    io.Closer
}

// Open opens the regular file at path and detects its format from its
// content, never its name. It returns ErrNotArchive or ErrZIPEndDamaged for a
// file it can't import, and any other error when the file can't be opened or
// read.
func Open(path string) (*File, error) {
	// Before opening, because opening a FIFO waits for a writer.
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrNotArchive
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	opened, err := openFile(recordedName(filepath.Base(path)), file)
	if err != nil {
		// Opened for reading only, so closing it can't lose anything.
		file.Close()
		return nil, err
	}
	return opened, nil
}

func openFile(name string, file *os.File) (*File, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	head := bufio.NewReaderSize(file, streamBufferSize)
	magic, err := head.Peek(tarBlockSize)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if !bytes.HasPrefix(magic, zipLocalHeader) && !bytes.HasPrefix(magic, zipEndRecord) {
		opened, err := openStream(name, head, file)
		if err == nil {
			opened.source = file
		}
		return opened, err
	}

	// ZIP reads its central directory from the file's end, so it reads the
	// file directly rather than as a stream.
	entries, err := zip.NewReader(file, info.Size())
	// Names are only recorded, so a name that leaves its folder is harmless.
	if errors.Is(err, zip.ErrInsecurePath) {
		err = nil
	}
	if err != nil && !isReadError(err) {
		return nil, ErrZIPEndDamaged
	}
	if err != nil {
		return nil, err
	}
	return &File{name: name, zip: entries, file: file}, nil
}

// openStream detects a tar or tar.gz stream in r. file is closed with the
// File.
func openStream(name string, r io.Reader, file io.Closer) (*File, error) {
	head := bufio.NewReaderSize(r, streamBufferSize)
	magic, err := head.Peek(tarBlockSize)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if isTarHeader(magic) {
		return &File{name: name, stream: head, file: file}, nil
	}
	if !bytes.HasPrefix(magic, gzipMagic) {
		return nil, ErrNotArchive
	}

	decompressed, err := gzip.NewReader(head)
	if err != nil {
		return nil, notArchiveUnlessRead(err)
	}
	stream := bufio.NewReaderSize(decompressed, streamBufferSize)
	// Only a tar inside counts. A gzip of a single message would otherwise
	// fail later as a damaged tar.
	if magic, err := stream.Peek(tarBlockSize); !isTarHeader(magic) {
		return nil, notArchiveUnlessRead(err)
	}
	return &File{name: name, stream: stream, gzip: decompressed, file: file}, nil
}

func isTarHeader(block []byte) bool {
	return len(block) >= 257+len(ustarMagic) && bytes.Equal(block[257:257+len(ustarMagic)], ustarMagic)
}

// notArchiveUnlessRead keeps an error reading the file and turns anything
// else, including no error, into ErrNotArchive.
func notArchiveUnlessRead(err error) error {
	if isReadError(err) {
		return err
	}
	return ErrNotArchive
}

// isReadError reports whether reading the archive file itself failed, as
// opposed to its content being damaged.
func isReadError(err error) bool {
	var pathErr *fs.PathError
	return errors.As(err, &pathErr)
}

// NeedsCheck reports whether Run needs a successful Check first, which only
// a tar.gz file does. Its checksum covers the whole stream, so damage would
// otherwise show only after entries were stored from the damaged data.
func (f *File) NeedsCheck() bool { return f.gzip != nil }

// Check reads a tar.gz file to its end through the readers Run uses, every
// tar header, every entry's stored bytes, and the gzip checksum included,
// then rewinds it for Run. It returns an error wrapping ErrDamaged, or the
// error reading the file. For other formats it does nothing.
func (f *File) Check() error {
	if f.gzip == nil || f.checked {
		return nil
	}
	stream := &tarStream{r: f.stream}
	entries := tar.NewReader(stream)
	for {
		// Next reads past the previous entry's stored bytes and fails if
		// they end early. Reading an entry through the tar reader instead
		// could take years: Go reads a sparse file back at its claimed size,
		// up to 2^63 bytes, with zeros for the holes.
		_, err := entries.Next()
		if errors.Is(err, io.EOF) && stream.cutInBlock() {
			return damagedUnlessRead(io.ErrUnexpectedEOF)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil && !errors.Is(err, tar.ErrInsecurePath) {
			return damagedUnlessRead(err)
		}
	}
	if _, err := io.Copy(io.Discard, f.gzip); err != nil {
		return damagedUnlessRead(err)
	}

	if _, err := f.source.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := f.gzip.Reset(bufio.NewReaderSize(f.source, streamBufferSize)); err != nil {
		return damagedUnlessRead(err)
	}
	f.stream = bufio.NewReaderSize(f.gzip, streamBufferSize)
	f.checked = true
	return nil
}

// tarStream counts the bytes a tar reader takes. Go's tar reader reports
// io.EOF, the archive's end, for a stream that ends inside the padding after
// an entry's data, which only a cut file does. A stream that ends where a
// header would start counts as the end: some writers leave out the zero
// blocks that end a tar, and GNU tar and libarchive accept that too.
type tarStream struct {
	r      io.Reader
	offset int64
	ended  bool
}

func (s *tarStream) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.offset += int64(n)
	if errors.Is(err, io.EOF) {
		s.ended = true
	}
	return n, err
}

// cutInBlock reports whether the stream ended partway through a tar block.
func (s *tarStream) cutInBlock() bool {
	return s.ended && s.offset%tarBlockSize != 0
}

// damagedUnlessRead keeps an error reading the file and wraps anything else
// in ErrDamaged.
func damagedUnlessRead(err error) error {
	if isReadError(err) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrDamaged, err)
}

// Close closes the file.
func (f *File) Close() error { return f.file.Close() }
