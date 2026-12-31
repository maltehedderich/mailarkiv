package bulkimport

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// The format comes from the content alone, so a misleading extension
// changes nothing.
func TestOpenDetectsTheFormatByContent(t *testing.T) {
	plain := testutil.NewTar(t).Dir("a/").File("a/one.eml", message(1)).File("a/two.eml", message(2)).Bytes()
	zipOf := func(method uint16) []byte {
		return zipBytes(t, zipped("a/one.eml", method, message(1)), zipped("a/two.eml", method, message(2)))
	}
	tests := []struct {
		name     string
		fileName string
		content  []byte
	}{
		{"tar", "mail.tar", plain},
		{"tar named as nothing", "mail", plain},
		{"tar.gz", "mail.tar.gz", testutil.Gzip(t, plain)},
		{"tgz", "mail.tgz", testutil.Gzip(t, plain)},
		{"tar.gz named as a ZIP", "mail.zip", testutil.Gzip(t, plain)},
		{"deflated ZIP", "mail.zip", zipOf(zip.Deflate)},
		{"stored ZIP", "mail.zip", zipOf(zip.Store)},
		{"ZIP named as a tar.gz", "mail.tar.gz", zipOf(zip.Deflate)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			report := f.importFile(t, writeArchive(t, tt.fileName, tt.content))

			assertNoStop(t, report)
			assertCounts(t, report, Counts{Imported: 2})
			messages := f.messages(t)
			f.assertImportedOnce(t, messages, message(1), tt.fileName, "a/one.eml")
			f.assertImportedOnce(t, messages, message(2), tt.fileName, "a/two.eml")
		})
	}

	t.Run("empty ZIP", func(t *testing.T) {
		f := newFixture(t)
		report := f.importFile(t, writeArchive(t, "empty.zip", zipBytes(t)))
		assertNoStop(t, report)
		assertCounts(t, report, Counts{})
		if messages := f.messages(t); len(messages) != 0 {
			t.Errorf("the catalog holds %d messages, want none", len(messages))
		}
	})

	// MailArkiv's own export stores messages/<hash>.eml with no data
	// descriptor, then SHA256SUMS and manifest.json last.
	t.Run("MailArkiv export", func(t *testing.T) {
		exported := func(name string, body []byte) zipEntry {
			entry := storedRaw(name, body, crc32.ChecksumIEEE(body), uint64(len(body)))
			entry.header.CreatorVersion, entry.header.ReaderVersion = 20, 20
			return entry
		}
		first, second := message(1), message(2)
		sums := fmt.Sprintf("%s  messages/%s.eml\n%s  messages/%s.eml\n", testutil.SHA256Hex(first), testutil.SHA256Hex(first), testutil.SHA256Hex(second), testutil.SHA256Hex(second))
		content := zipBytes(t,
			exported("messages/"+testutil.SHA256Hex(first)+".eml", first),
			exported("messages/"+testutil.SHA256Hex(second)+".eml", second),
			exported("SHA256SUMS", []byte(sums)),
			exported("manifest.json", []byte(`{"format_version":1,"messages":[]}`)),
		)
		f := newFixture(t)
		report := f.importFile(t, writeArchive(t, "mailarkiv-export.zip", content))

		assertNoStop(t, report)
		assertCounts(t, report, Counts{Imported: 2, Ignored: 2})
		messages := f.messages(t)
		f.assertImportedOnce(t, messages, first, "mailarkiv-export.zip", "messages/"+testutil.SHA256Hex(first)+".eml")
		f.assertImportedOnce(t, messages, second, "mailarkiv-export.zip", "messages/"+testutil.SHA256Hex(second)+".eml")
	})
}

func TestOpenRefusesWhatItCantImport(t *testing.T) {
	random := make([]byte, 4096)
	source := rand.New(rand.NewPCG(31, 5))
	for i := range random {
		random[i] = byte(source.Uint32())
	}
	whole := zipBytes(t, zipped("a/one.eml", zip.Deflate, message(1)))
	withoutEnd := whole[:bytes.Index(whole, []byte("PK\x01\x02"))]

	tests := []struct {
		name    string
		content []byte
		want    error
	}{
		{"gzip of one message", testutil.Gzip(t, message(1)), ErrNotArchive},
		{"gzip header and then garbage", append([]byte{0x1f, 0x8b}, random...), ErrNotArchive},
		{"random bytes", random, ErrNotArchive},
		{"empty file", nil, ErrNotArchive},
		{"one message", message(1), ErrNotArchive},
		{"ZIP without its central directory and end", withoutEnd, ErrZIPEndDamaged},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Open(writeArchive(t, "archive.tar.gz", tt.content)); !errors.Is(err, tt.want) {
				t.Errorf("Open = %v, want %v", err, tt.want)
			}
		})
	}

	t.Run("directory", func(t *testing.T) {
		if _, err := Open(t.TempDir()); !errors.Is(err, ErrNotArchive) {
			t.Errorf("Open = %v, want %v", err, ErrNotArchive)
		}
	})
	// Opening a FIFO for reading waits for a writer, so this would hang if
	// Open opened it.
	t.Run("FIFO", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "fifo.tar")
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(path); !errors.Is(err, ErrNotArchive) {
			t.Errorf("Open = %v, want %v", err, ErrNotArchive)
		}
	})
	t.Run("missing", func(t *testing.T) {
		_, err := Open(filepath.Join(t.TempDir(), "missing.tar"))
		if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNotArchive) {
			t.Errorf("Open = %v, want an error for the missing file", err)
		}
	})
}

// hashPath is the xx/yy/<hash>.eml layout of a MailArchiva export.
func hashPath(content []byte) string {
	hash := testutil.SHA256Hex(content)
	return hash[0:2] + "/" + hash[2:4] + "/" + hash + ".eml"
}

// Every entry is stored byte for byte, once. Bytes stored before, by any
// source or earlier in the same file, count as duplicates, and each message
// gets one entry for the label: the first.
func TestRoundTrip(t *testing.T) {
	const count = 20
	f := newFixture(t)
	builder := testutil.NewTar(t)
	for i := range count {
		hash := testutil.SHA256Hex(message(i))
		builder.Dir(hash[0:2]+"/").Dir(hash[0:2]+"/"+hash[2:4]+"/").File(hashPath(message(i)), message(i))
	}
	builder.File("copies/"+testutil.SHA256Hex(message(0))+".eml", message(0))
	builder.File("upper/MESSAGE.EML", message(count))
	content := testutil.Gzip(t, builder.Bytes())

	const imported = 5
	result, err := f.archive.Import(context.Background(), bytes.NewReader(message(imported)), archive.ImportMeta{AccountEmail: "admin@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if stored, ok := result.(archive.Stored); !ok || stored.Outcome != archive.Archived {
		t.Fatalf("Import = %#v, want archived", result)
	}

	report := f.importFile(t, writeArchive(t, "export.tar.gz", content))

	assertNoStop(t, report)
	assertCounts(t, report, Counts{Imported: count, Duplicates: 2})
	messages := f.messages(t)
	if len(messages) != count+1 {
		t.Errorf("the catalog holds %d messages, want %d", len(messages), count+1)
	}
	for i := range count {
		f.assertImportedOnce(t, messages, message(i), "export.tar.gz", hashPath(message(i)))
	}
	f.assertImportedOnce(t, messages, message(count), "export.tar.gz", "upper/MESSAGE.EML")
	if got := messages[testutil.SHA256Hex(message(imported))].ObservationCount; got != 2 {
		t.Errorf("the message imported before has %d history entries, want the import and the archive import", got)
	}
	if n := f.blobCount(t); n != count+1 {
		t.Errorf("blobs/ holds %d files, want %d", n, count+1)
	}
	f.assertNoTempFiles(t)

	again := f.importFile(t, writeArchive(t, "export.tar.gz", content))

	assertNoStop(t, again)
	assertCounts(t, again, Counts{Duplicates: count + 2})
	if after := f.messages(t); len(after) != len(messages) {
		t.Errorf("a rerun changed the catalog from %d messages to %d", len(messages), len(after))
	}
	for i := range count + 1 {
		if got := len(f.archiveImports(t, messages[testutil.SHA256Hex(message(i))].ID)); got != 1 {
			t.Errorf("after a rerun message %d has %d archive import entries, want 1", i, got)
		}
	}
}

func TestEntriesThatArentRegularFilesAreIgnored(t *testing.T) {
	t.Run("tar", func(t *testing.T) {
		builder := testutil.NewTar(t).
			File("real.eml", message(1)).
			Add(&tar.Header{Name: "link.eml", Typeflag: tar.TypeSymlink, Linkname: "real.eml"}, nil).
			Add(&tar.Header{Name: "hard.eml", Typeflag: tar.TypeLink, Linkname: "real.eml"}, nil).
			Add(&tar.Header{Name: "char.eml", Typeflag: tar.TypeChar, Devmajor: 1, Devminor: 3}, nil).
			Add(&tar.Header{Name: "block.eml", Typeflag: tar.TypeBlock, Devmajor: 8}, nil).
			Add(&tar.Header{Name: "fifo.eml", Typeflag: tar.TypeFifo}, nil).
			Add(&tar.Header{Name: "global.eml", Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "x"}}, nil).
			File("notes.txt", message(2)).
			File("message.eml.txt", message(3)).
			File("eml", message(4)).
			Dir("folder.eml/").
			File("legacy.eml", message(5))
		content := builder.Bytes()
		// The last entry gets the pre-POSIX regular type, a NUL byte.
		legacyType(t, content[builder.Offsets()[len(builder.Offsets())-1]:])

		f := newFixture(t)
		report := f.importFile(t, writeArchive(t, "links.tar", content))

		assertNoStop(t, report)
		assertCounts(t, report, Counts{Imported: 2, Ignored: 9})
		messages := f.messages(t)
		f.assertImportedOnce(t, messages, message(1), "links.tar", "real.eml")
		f.assertImportedOnce(t, messages, message(5), "links.tar", "legacy.eml")
		if n := f.blobCount(t); n != 2 {
			t.Errorf("blobs/ holds %d files, want 2", n)
		}
	})

	t.Run("ZIP", func(t *testing.T) {
		link := zip.FileHeader{Name: "link.eml", Method: zip.Store}
		link.SetMode(fs.ModeSymlink | 0o777)
		device := zip.FileHeader{Name: "device.eml", Method: zip.Store}
		device.SetMode(fs.ModeDevice | 0o600)
		content := zipBytes(t,
			zipped("real.eml", zip.Deflate, message(1)),
			zipEntry{header: link, body: []byte("real.eml")},
			zipEntry{header: device},
			zipped("notes.txt", zip.Deflate, message(2)),
			zipEntry{header: zip.FileHeader{Name: "folder.eml/"}},
		)

		f := newFixture(t)
		report := f.importFile(t, writeArchive(t, "links.zip", content))

		assertNoStop(t, report)
		assertCounts(t, report, Counts{Imported: 1, Ignored: 3})
		f.assertImportedOnce(t, f.messages(t), message(1), "links.zip", "real.eml")
	})
}

// legacyType gives the tar header at the start of block the type flag NUL
// and a matching checksum.
func legacyType(t *testing.T, block []byte) {
	t.Helper()
	block[156] = 0
	setChecksum(block)
}

// setChecksum writes the checksum of the tar header at the start of block.
func setChecksum(block []byte) {
	copy(block[148:156], "        ")
	sum := 0
	for _, b := range block[:tarBlockSize] {
		sum += int(b)
	}
	copy(block[148:156], fmt.Sprintf("%06o\x00 ", sum))
}

// Go reads a sparse file back at the size its header claims, with zeros for
// the holes, so a file of a few hundred bytes can claim 2^62 bytes. Check
// must not read that, and Run ignores sparse files.
func TestSparseFilesAreIgnored(t *testing.T) {
	const huge = 1 << 62
	for name, sparse := range map[string][]byte{
		"PAX":     paxSparse("a.eml", huge),
		"old GNU": oldGNUSparse("a.eml", huge),
	} {
		plain := testutil.NewTar(t).Raw(sparse).File("b.eml", message(1)).Bytes()
		for fileName, content := range map[string][]byte{
			"mail.tar":    plain,
			"mail.tar.gz": testutil.Gzip(t, plain),
		} {
			t.Run(name+" "+fileName, func(t *testing.T) {
				file, err := Open(writeArchive(t, fileName, content))
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				defer file.Close()
				checked := make(chan error, 1)
				go func() { checked <- file.Check() }()
				select {
				case err := <-checked:
					if err != nil {
						t.Fatalf("Check: %v", err)
					}
				case <-time.After(30 * time.Second):
					t.Fatal("Check didn't return within 30 seconds")
				}

				f := newFixture(t)
				report := f.run(t, context.Background(), file)

				assertNoStop(t, report)
				assertCounts(t, report, Counts{Imported: 1, Ignored: 1})
				f.assertImportedOnce(t, f.messages(t), message(1), fileName, "b.eml")
				if n := f.blobCount(t); n != 1 {
					t.Errorf("blobs/ holds %d files, want 1", n)
				}
				f.assertNoTempFiles(t)
			})
		}
	}
}

// rawHeader is a tar header block. magic is "ustar\x0000" for POSIX or
// "ustar  \x00" for GNU.
func rawHeader(name string, typeflag byte, size int64, magic string) []byte {
	block := make([]byte, tarBlockSize)
	copy(block, name)
	copy(block[100:], "0000600\x00")
	copy(block[108:], "0000000\x00")
	copy(block[116:], "0000000\x00")
	copy(block[124:], fmt.Sprintf("%011o\x00", size))
	copy(block[136:], "00000000000\x00")
	block[156] = typeflag
	copy(block[257:], magic)
	setChecksum(block)
	return block
}

// paxSparse is a sparse file in GNU's PAX format 1.0, as GNU tar writes it:
// PAX records naming the file and giving its size, then a header with a
// stand-in name whose data starts with the map of data blocks. The map is
// empty, so the whole file is a hole.
func paxSparse(name string, realSize int64) []byte {
	records := paxRecord("GNU.sparse.major", "1") + paxRecord("GNU.sparse.minor", "0") +
		paxRecord("GNU.sparse.name", name) + paxRecord("GNU.sparse.realsize", strconv.FormatInt(realSize, 10))
	content := rawHeader("PaxHeaders/"+name, tar.TypeXHeader, int64(len(records)), "ustar\x0000")
	content = append(content, padBlock([]byte(records))...)
	content = append(content, rawHeader("GNUSparseFile.0/"+name, tar.TypeReg, tarBlockSize, "ustar\x0000")...)
	return append(content, padBlock([]byte("0\n"))...)
}

// paxRecord is one PAX record, whose length counts its own digits.
func paxRecord(key, value string) string {
	rest := " " + key + "=" + value + "\n"
	n := len(rest)
	for len(strconv.Itoa(n))+len(rest) != n {
		n = len(strconv.Itoa(n)) + len(rest)
	}
	return strconv.Itoa(n) + rest
}

// oldGNUSparse is a sparse file in GNU's old format, type 'S', with an empty
// map, so it stores no data and the whole file is a hole.
func oldGNUSparse(name string, realSize int64) []byte {
	block := rawHeader(name, tar.TypeGNUSparse, 0, "ustar  \x00")
	// The real size, in base 256 because 11 octal digits can't hold it.
	block[483] = 0x80
	binary.BigEndian.PutUint64(block[487:495], uint64(realSize))
	setChecksum(block)
	return block
}

func padBlock(data []byte) []byte {
	return append(data, make([]byte, (tarBlockSize-len(data)%tarBlockSize)%tarBlockSize)...)
}

// Names are recorded as the archive gives them, made valid UTF-8 and
// shortened, and never used as paths.
func TestEntryNamesAreOnlyRecorded(t *testing.T) {
	long := "start/" + strings.Repeat("\xc3\xa4", 5000-len("start/")-len("/end.eml")) + "/end.eml"
	longRunes := []rune(long)
	names := []struct {
		name     string
		recorded string
	}{
		{"../../x.eml", "../../x.eml"},
		{"/abs/x.eml", "/abs/x.eml"},
		{"../../../../../../../../../../../../x.eml", "../../../../../../../../../../../../x.eml"},
		// ESC, CR, U+202E, and a backslash.
		{"controls/\x1b[2J\r\xe2\x80\xaeevil\\name.eml", "controls/\x1b[2J\r\xe2\x80\xaeevil\\name.eml"},
		// A run of invalid bytes becomes one U+FFFD.
		{"bad\xff\xfename.eml", "bad\xef\xbf\xbdname.eml"},
		{long, string(longRunes[:499]) + "…" + string(longRunes[len(longRunes)-500:])},
	}
	if got := len([]rune(names[len(names)-1].recorded)); got != maxNameLength {
		t.Fatalf("the long name's recorded form has %d characters, want %d", got, maxNameLength)
	}
	builders := map[string]func(t *testing.T) []byte{
		"hostile.tar.gz": func(t *testing.T) []byte {
			builder := testutil.NewTar(t)
			for i, tt := range names {
				builder.File(tt.name, message(i))
			}
			return testutil.Gzip(t, builder.Bytes())
		},
		"hostile.zip": func(t *testing.T) []byte {
			var entries []zipEntry
			for i, tt := range names {
				entries = append(entries, zipped(tt.name, zip.Deflate, message(i)))
			}
			return zipBytes(t, entries...)
		},
	}
	// Go may one day refuse names that leave their folder by default, as
	// this setting does now. The import must not depend on that.
	for _, godebug := range []string{"", "tarinsecurepath=0,zipinsecurepath=0"} {
		for fileName, build := range builders {
			t.Run(fileName+" "+godebug, func(t *testing.T) {
				t.Setenv("GODEBUG", godebug)
				f := newFixture(t)
				report := f.importFile(t, writeArchive(t, fileName, build(t)))

				assertNoStop(t, report)
				assertCounts(t, report, Counts{Imported: len(names)})
				messages := f.messages(t)
				for i, tt := range names {
					f.assertImportedOnce(t, messages, message(i), fileName, tt.recorded)
				}
				f.assertOnlyCatalogBlobsAndTemp(t)
			})
		}
	}

	t.Run("archive name", func(t *testing.T) {
		// macOS refuses to create a file whose name isn't UTF-8.
		if runtime.GOOS != "linux" {
			t.Skip("needs a file system that stores any bytes in a name")
		}
		fileName := "export\x1b\xff.tar"
		f := newFixture(t)
		report := f.importFile(t, writeArchive(t, fileName, testutil.NewTar(t).File("a.eml", message(1)).Bytes()))
		assertNoStop(t, report)
		f.assertImportedOnce(t, f.messages(t), message(1), "export\x1b\xef\xbf\xbd.tar", "a.eml")
	})
}

var blobName = regexp.MustCompile(`^outer/data/blobs/[0-9a-f]{2}/[0-9a-f]{2}/[0-9a-f]{64}$`)

// assertOnlyCatalogBlobsAndTemp walks the root above the data directory.
func (f *fixture) assertOnlyCatalogBlobsAndTemp(t *testing.T) {
	t.Helper()
	allowed := []string{
		".", "outer", "outer/data", "outer/data/catalog.db", "outer/data/catalog.db-wal", "outer/data/catalog.db-shm",
		"outer/data/tmp", "outer/data/blobs",
	}
	err := filepath.WalkDir(f.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(f.root, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		inBlobs := strings.HasPrefix(relative, "outer/data/blobs/")
		switch {
		case slices.Contains(allowed, relative):
		case inBlobs && entry.IsDir() && len(relative) <= len("outer/data/blobs/ab/cd"):
		case inBlobs && entry.Type().IsRegular() && blobName.MatchString(relative):
		default:
			t.Errorf("the import created %q", relative)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRejectedEntriesDontStopTheImport(t *testing.T) {
	// Longer than the file check reads, so the rest is skipped unread.
	noHeader := append([]byte("This line is no header.\r\n"), bytes.Repeat([]byte("x"), 10_000)...)

	t.Run("tar.gz", func(t *testing.T) {
		content := testutil.NewTar(t).
			File("a/empty.eml", nil).
			File("a/noheader.eml", noHeader).
			File("a/one.eml", message(1)).
			File("a/two.eml", message(2)).
			Bytes()
		f := newFixture(t)
		report := f.importFile(t, writeArchive(t, "mail.tar.gz", testutil.Gzip(t, content)))

		assertNoStop(t, report)
		assertCounts(t, report, Counts{Imported: 2, Rejected: 2})
		want := []Rejection{{"a/empty.eml", Empty}, {"a/noheader.eml", NoMailHeader}}
		if !slices.Equal(report.Rejected, want) {
			t.Errorf("rejected = %v, want %v", report.Rejected, want)
		}
		f.assertNoBlob(t, noHeader)
		if n := f.blobCount(t); n != 2 {
			t.Errorf("blobs/ holds %d files, want 2", n)
		}
		f.assertNoTempFiles(t)
	})

	t.Run("ZIP", func(t *testing.T) {
		badCRC := message(3)
		corrupt := longMessage(4, 40_000)
		corruptEntry := deflatedRaw(t, "z/corrupt.eml", corrupt)
		// Late in the stream, so the start still passes the file check.
		corruptEntry.body = slices.Clone(corruptEntry.body)
		for i := len(corruptEntry.body) * 3 / 4; i < len(corruptEntry.body)*3/4+8; i++ {
			corruptEntry.body[i] ^= 0x55
		}
		encrypted := message(5)
		encryptedEntry := storedRaw("z/encrypted.eml", encrypted, crc32.ChecksumIEEE(encrypted), uint64(len(encrypted)))
		encryptedEntry.header.Flags |= zipEncrypted
		lzma := message(6)
		lzmaEntry := storedRaw("z/lzma.eml", lzma, crc32.ChecksumIEEE(lzma), uint64(len(lzma)))
		lzmaEntry.header.Method = 14
		// The header claims fewer bytes than the entry holds.
		short := longMessage(7, 10_000)

		content := zipBytes(t,
			zipped("z/empty.eml", zip.Deflate, nil),
			zipped("z/noheader.eml", zip.Deflate, noHeader),
			storedRaw("z/crc.eml", badCRC, crc32.ChecksumIEEE(badCRC)^1, uint64(len(badCRC))),
			corruptEntry,
			encryptedEntry,
			lzmaEntry,
			storedRaw("z/short-header.eml", short, crc32.ChecksumIEEE(short), 100),
			zipped("z/one.eml", zip.Deflate, message(1)),
		)
		f := newFixture(t)
		report := f.importFile(t, writeArchive(t, "mail.zip", content))

		assertNoStop(t, report)
		assertCounts(t, report, Counts{Imported: 1, Rejected: 7})
		want := []Rejection{
			{"z/empty.eml", Empty},
			{"z/noheader.eml", NoMailHeader},
			{"z/crc.eml", Damaged},
			{"z/corrupt.eml", Damaged},
			{"z/encrypted.eml", Unsupported},
			{"z/lzma.eml", Unsupported},
			{"z/short-header.eml", Damaged},
		}
		if !slices.Equal(report.Rejected, want) {
			t.Errorf("rejected = %v, want %v", report.Rejected, want)
		}
		f.assertImportedOnce(t, f.messages(t), message(1), "mail.zip", "z/one.eml")
		for _, content := range [][]byte{badCRC, corrupt, encrypted, lzma, short} {
			f.assertNoBlob(t, content)
		}
		if n := f.blobCount(t); n != 1 {
			t.Errorf("blobs/ holds %d files, want 1", n)
		}
		f.assertNoTempFiles(t)
	})
}

// Only the first rejections are kept, so a small file of empty entries with
// long names can't fill memory. The count stays the total.
func TestRejectionsKeptAreBounded(t *testing.T) {
	for _, total := range []int{maxRejectionsKept, maxRejectionsKept + 1} {
		t.Run(strconv.Itoa(total), func(t *testing.T) {
			builder := testutil.NewTar(t)
			var want []Rejection
			for i := range total {
				name := fmt.Sprintf("e/%d.eml", i)
				builder.File(name, nil)
				if i < maxRejectionsKept {
					want = append(want, Rejection{name, Empty})
				}
			}
			builder.File("one.eml", message(1))
			f := newFixture(t)
			report := f.importFile(t, writeArchive(t, "mail.tar", builder.Bytes()))

			assertNoStop(t, report)
			assertCounts(t, report, Counts{Imported: 1, Rejected: total})
			if !slices.Equal(report.Rejected, want) {
				t.Errorf("kept %d rejections, want the first %d in archive order", len(report.Rejected), len(want))
			}
		})
	}
}

// longMessage is a message of about size bytes whose lines all differ, so
// it compresses like text.
func longMessage(n, size int) []byte {
	content := fmt.Appendf(nil, "From: sender@example.test\r\nSubject: Long message %d\r\n\r\n", n)
	for line := 0; len(content) < size; line++ {
		content = fmt.Appendf(content, "Line %d of message %d says %x.\r\n", line, n, line*7919)
	}
	return content
}

// damagedTarGz is a tar.gz of bodies, whole and damaged in each way Check
// must find, and the tar inside it.
func damagedTarGz(t *testing.T) (bodies [][]byte, plain []byte, offsets []int, damaged map[string][]byte) {
	bodies = [][]byte{message(1), message(2), longMessage(3, 2000), message(4)}
	builder := testutil.NewTar(t)
	for i, body := range bodies {
		builder.File(fmt.Sprintf("m/%d.eml", i+1), body)
	}
	plain = builder.Bytes()
	offsets = builder.Offsets()
	whole := testutil.Gzip(t, plain)
	wrongChecksum := slices.Clone(whole)
	// The gzip trailer is the CRC-32 and then the length, 4 bytes each.
	wrongChecksum[len(wrongChecksum)-8] ^= 0xff
	wrongLength := slices.Clone(whole)
	wrongLength[len(wrongLength)-4] ^= 0xff
	return bodies, plain, offsets, map[string][]byte{
		"cut inside a header":       testutil.GzipCut(t, plain, offsets[2]+100),
		"cut inside an entry":       testutil.GzipCut(t, plain, offsets[2]+512+100),
		"tar cut inside an entry":   testutil.Gzip(t, plain[:offsets[2]+512+100]),
		"tar cut inside padding":    testutil.Gzip(t, plain[:offsets[2]-10]),
		"cut before the trailer":    whole[:len(whole)-8],
		"cut inside the trailer":    whole[:len(whole)-3],
		"wrong checksum":            wrongChecksum,
		"wrong length":              wrongLength,
		"garbage after its end":     append(slices.Clone(whole), "garbage"...),
		"second member cut":         append(slices.Clone(whole), testutil.GzipCut(t, plain, 600)...),
		"deflate data damaged late": flipLate(whole),
	}
}

// flipLate changes a byte of the compressed data near its end.
func flipLate(whole []byte) []byte {
	damaged := slices.Clone(whole)
	damaged[len(damaged)-20] ^= 0x55
	return damaged
}

// gzip's checksum covers the whole stream, so a damaged tar.gz is refused
// before any entry is read for storing.
func TestCheckRefusesDamagedTarGz(t *testing.T) {
	_, _, _, damaged := damagedTarGz(t)
	for name, content := range damaged {
		t.Run(name, func(t *testing.T) {
			file, err := Open(writeArchive(t, "mail.tar.gz", content))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer file.Close()
			if !file.NeedsCheck() {
				t.Fatal("a tar.gz needs no check")
			}
			if err := file.Check(); !errors.Is(err, ErrDamaged) {
				t.Errorf("Check = %v, want %v", err, ErrDamaged)
			}
		})
	}

	t.Run("cause of a wrong checksum", func(t *testing.T) {
		file, err := Open(writeArchive(t, "mail.tar.gz", damaged["wrong checksum"]))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if err := file.Check(); !errors.Is(err, gzip.ErrChecksum) {
			t.Errorf("Check = %v, want %v", err, gzip.ErrChecksum)
		}
	})
	t.Run("tar and ZIP", func(t *testing.T) {
		for name, content := range map[string][]byte{
			"mail.tar": testutil.NewTar(t).File("a.eml", message(1)).Bytes(),
			"mail.zip": zipBytes(t, zipped("a.eml", zip.Deflate, message(1))),
		} {
			file, err := Open(writeArchive(t, name, content))
			if err != nil {
				t.Fatal(err)
			}
			if file.NeedsCheck() || file.Check() != nil {
				t.Errorf("%s needs a check, want none", name)
			}
			file.Close()
		}
	})
}

func TestRunNeedsACheckedTarGz(t *testing.T) {
	f := newFixture(t)
	file, err := Open(writeArchive(t, "mail.tar.gz", testutil.Gzip(t, testutil.NewTar(t).File("a.eml", message(1)).Bytes())))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	defer func() {
		if recover() == nil {
			t.Error("Run imported an unchecked tar.gz")
		}
		f.assertNoBlob(t, message(1))
	}()
	f.run(t, context.Background(), file)
}

// A plain tar has no checksum to check first. Damage stops the import where
// it is found, what came before stays stored, and the whole file finishes
// the import.
func TestDamagedTarStops(t *testing.T) {
	bodies, plain, offsets, _ := damagedTarGz(t)
	tests := []struct {
		name    string
		content []byte
		stopAt  string
	}{
		{"cut inside a header", plain[:offsets[2]+100], ""},
		{"cut inside an entry", plain[:offsets[2]+512+100], "m/3.eml"},
		// Go's tar reader takes a stream that ends inside the padding after
		// an entry's data for the archive's end.
		{"cut inside the padding after an entry", plain[:offsets[2]-10], ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			report := f.importFile(t, writeArchive(t, "mail.tar", tt.content))

			assertCounts(t, report, Counts{Imported: 2})
			assertStop(t, report, ArchiveDamaged, tt.stopAt)
			messages := f.messages(t)
			for i, body := range bodies[:2] {
				f.assertImportedOnce(t, messages, body, "mail.tar", fmt.Sprintf("m/%d.eml", i+1))
			}
			for _, body := range bodies[2:] {
				f.assertNoBlob(t, body)
			}
			f.assertNoTempFiles(t)

			again := f.importFile(t, writeArchive(t, "mail.tar", plain))
			assertNoStop(t, again)
			assertCounts(t, again, Counts{Imported: 2, Duplicates: 2})
		})
	}
}

// Some writers leave out the two zero blocks that end a tar, so a tar that
// ends where a header would start finishes, as GNU tar and libarchive read it.
// A tar cut exactly there reads the same.
func TestTarWithoutEndBlocksFinishes(t *testing.T) {
	bodies, plain, offsets, _ := damagedTarGz(t)
	for name, content := range map[string][]byte{
		"mail.tar":    plain[:offsets[2]],
		"mail.tar.gz": testutil.Gzip(t, plain[:offsets[2]]),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			report := f.importFile(t, writeArchive(t, name, content))
			assertNoStop(t, report)
			assertCounts(t, report, Counts{Imported: 2})
			messages := f.messages(t)
			for i, body := range bodies[:2] {
				f.assertImportedOnce(t, messages, body, name, fmt.Sprintf("m/%d.eml", i+1))
			}
		})
	}
}

// noisyMessage is a message of about size bytes that barely compresses.
func noisyMessage(n, size int) []byte {
	source := rand.New(rand.NewPCG(uint64(n), 7))
	content := fmt.Appendf(nil, "From: sender@example.test\r\nSubject: Noisy message %d\r\n\r\n", n)
	raw := make([]byte, 57)
	for len(content) < size {
		for i := range raw {
			raw[i] = byte(source.Uint32())
		}
		content = append(base64.StdEncoding.AppendEncode(content, raw), "\r\n"...)
	}
	return content
}

// A tar.gz that changes after its check still stops the import at the
// damage, with what came before stored.
func TestTarGzChangedAfterCheck(t *testing.T) {
	// Larger than what Check's rewind reads ahead, so the change is seen.
	bodies := [][]byte{noisyMessage(1, 150_000), noisyMessage(2, 150_000), message(3)}
	builder := testutil.NewTar(t)
	for i, body := range bodies {
		builder.File(fmt.Sprintf("m/%d.eml", i+1), body)
	}
	plain := builder.Bytes()
	whole, cut := testutil.GzipFlushedAt(t, plain, builder.Offsets()[1]+512+50_000)

	tests := []struct {
		name     string
		change   func(path string) error
		imported int
		stopAt   string
		cause    error
	}{
		{"cut inside an entry", func(path string) error { return os.Truncate(path, int64(cut)) }, 1, "m/2.eml", nil},
		{"wrong checksum", func(path string) error {
			file, err := os.OpenFile(path, os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			defer file.Close()
			_, err = file.WriteAt([]byte{whole[len(whole)-8] ^ 0xff}, int64(len(whole)-8))
			return err
		}, 3, "", gzip.ErrChecksum},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			path := writeArchive(t, "mail.tar.gz", whole)
			file, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if err := file.Check(); err != nil {
				t.Fatalf("Check: %v", err)
			}
			if err := tt.change(path); err != nil {
				t.Fatal(err)
			}

			report := f.run(t, context.Background(), file)

			assertCounts(t, report, Counts{Imported: tt.imported})
			assertStop(t, report, ArchiveDamaged, tt.stopAt)
			if tt.cause != nil && !errors.Is(report.Stop.Err, tt.cause) {
				t.Errorf("the stop's cause = %v, want %v", report.Stop.Err, tt.cause)
			}
			messages := f.messages(t)
			for i, body := range bodies[:tt.imported] {
				f.assertImportedOnce(t, messages, body, "mail.tar.gz", fmt.Sprintf("m/%d.eml", i+1))
			}
			for _, body := range bodies[tt.imported:] {
				f.assertNoBlob(t, body)
			}
			f.assertNoTempFiles(t)
		})
	}
}

// openTestStream opens content as a tar stream read through stream, which
// wraps it.
func openTestStream(t *testing.T, name string, content []byte, wrap func(r *bytes.Reader) *triggerAt) *File {
	t.Helper()
	file, err := openStream(name, wrap(bytes.NewReader(content)), nopCloser{})
	if err != nil {
		t.Fatal(err)
	}
	return file
}

type nopCloser struct{}

func (nopCloser) Close() error { return nil }

// threeEntries is a tar whose second entry is 1 MB, so a read at 600,000
// bytes happens while capture reads that entry, after its temp file exists.
func threeEntries(t *testing.T) (content []byte, bodies [][]byte) {
	bodies = [][]byte{message(1), longMessage(2, 1_000_000), message(3)}
	builder := testutil.NewTar(t)
	for i, body := range bodies {
		builder.File(fmt.Sprintf("m/%d.eml", i+1), body)
	}
	return builder.Bytes(), bodies
}

const insideSecondEntry = 600_000

// A server's startup recovery empties tmp/, which can take the temp file of
// the entry in progress. The import stops visibly, and a rerun stores it.
func TestTempFileRemovedMidEntry(t *testing.T) {
	f := newFixture(t)
	content, bodies := threeEntries(t)
	file := openTestStream(t, "export.tar", content, func(r *bytes.Reader) *triggerAt {
		return &triggerAt{r: r, offset: insideSecondEntry, act: func() {
			entries, err := os.ReadDir(filepath.Join(f.dataDir, "tmp"))
			if err != nil || len(entries) == 0 {
				t.Errorf("no temp file to remove: %v", err)
			}
			for _, entry := range entries {
				if err := os.Remove(filepath.Join(f.dataDir, "tmp", entry.Name())); err != nil {
					t.Error(err)
				}
			}
		}}
	})

	report := f.run(t, context.Background(), file)

	assertCounts(t, report, Counts{Imported: 1})
	assertStop(t, report, StorageWriteFailed, "m/2.eml")
	f.assertNoBlob(t, bodies[1])

	again := f.importFile(t, writeArchive(t, "export.tar", content))

	assertNoStop(t, again)
	assertCounts(t, again, Counts{Imported: 2, Duplicates: 1})
	messages := f.messages(t)
	for i, body := range bodies {
		f.assertImportedOnce(t, messages, body, "export.tar", fmt.Sprintf("m/%d.eml", i+1))
	}
}

func TestInterrupted(t *testing.T) {
	// The cancel comes while the second entry is read, and that entry is
	// still stored.
	t.Run("during an entry", func(t *testing.T) {
		f := newFixture(t)
		content, bodies := threeEntries(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		file := openTestStream(t, "export.tar", content, func(r *bytes.Reader) *triggerAt {
			return &triggerAt{r: r, offset: insideSecondEntry, act: cancel}
		})

		report := f.run(t, ctx, file)

		assertCounts(t, report, Counts{Imported: 2})
		assertStop(t, report, Interrupted, "")
		messages := f.messages(t)
		f.assertImportedOnce(t, messages, bodies[0], "export.tar", "m/1.eml")
		f.assertImportedOnce(t, messages, bodies[1], "export.tar", "m/2.eml")
		f.assertNoBlob(t, bodies[2])
		f.assertNoTempFiles(t)
	})

	t.Run("between ZIP entries", func(t *testing.T) {
		f := newFixture(t)
		path := writeArchive(t, "mail.zip", zipBytes(t,
			zipped("one.eml", zip.Deflate, message(1)),
			zipped("two.eml", zip.Deflate, message(2)),
		))
		file, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		label, err := ParseSourceLabel(testLabel)
		if err != nil {
			t.Fatal(err)
		}

		report := Run(ctx, f.archive, file, label, stepClock(progressInterval), func(Counts) { cancel() })

		assertCounts(t, report, Counts{Imported: 1})
		assertStop(t, report, Interrupted, "")
		f.assertNoBlob(t, message(2))
	})
}

func TestProgress(t *testing.T) {
	content := testutil.NewTar(t).
		File("1.eml", message(1)).
		File("2.eml", message(2)).
		File("notes.txt", message(3)).
		File("3.eml", message(4)).
		Bytes()
	tests := []struct {
		name string
		step time.Duration
		want []Counts
	}{
		{"10 s between entries", 10 * time.Second, []Counts{
			{Imported: 1},
			{Imported: 2},
			{Imported: 2, Ignored: 1},
			{Imported: 3, Ignored: 1},
		}},
		// 3, 6, and 9 s after the start, nothing. 12 s after it, the counts.
		{"3 s between entries", 3 * time.Second, []Counts{{Imported: 3, Ignored: 1}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			file, err := Open(writeArchive(t, "mail.tar", content))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			label, err := ParseSourceLabel(testLabel)
			if err != nil {
				t.Fatal(err)
			}
			var calls []Counts

			report := Run(context.Background(), f.archive, file, label, stepClock(tt.step), func(counts Counts) {
				calls = append(calls, counts)
			})

			assertNoStop(t, report)
			if !slices.Equal(calls, tt.want) {
				t.Errorf("progress calls = %+v, want %+v", calls, tt.want)
			}
		})
	}
}
