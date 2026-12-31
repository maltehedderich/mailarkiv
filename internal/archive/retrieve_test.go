package archive

import (
	"bytes"
	"context"
	"hash/crc32"
	"io"
	"slices"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

type crcSample struct {
	name    string
	content []byte
}

// The originals an export must carry unchanged, whether or not they are
// well-formed mail. internal/web's round-trip test imports the same bytes.
var crcSamples = []crcSample{
	{"valid mail", []byte("From: sender@example.test\r\nTo: admin@example.test\r\nSubject: Valid\r\nDate: Fri, 06 Nov 2026 15:00:00 +0000\r\nMessage-ID: <valid@example.test>\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHello.\r\n")},
	{"broken MIME", []byte("From: sender@example.test\r\nSubject: Broken\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=\"never-closed\"\r\n\r\n--never-closed\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n\r\n!!not base64!!\r\n")},
	{"non-UTF-8 text", []byte("From: sender@example.test\r\nSubject: Caf\xe9\r\nContent-Type: text/plain; charset=iso-8859-1\r\n\r\nGr\xfc\xdfe aus K\xf6ln \xff\xfe\r\n")},
	{"no Message-ID", []byte("From: sender@example.test\r\nTo: admin@example.test\r\nSubject: No ID\r\n\r\nBody.\r\n")},
	{"mixed line endings", []byte("From: sender@example.test\nSubject: Mixed\r\nX-Odd: one\r\r\n\nline one\rline two\r\nline three\n")},
	{"NUL bytes", []byte("From: sender@example.test\r\nSubject: NUL\r\n\r\nbefore\x00after\x00\x00end\r\n")},
	{"no final line break", []byte("From: sender@example.test\r\nSubject: Unfinished\r\n\r\nlast line")},
}

// OpenVerified computes the CRC-32 an export's ZIP header needs in the same
// pass as the hash, and still returns the file at its start.
func TestOpenVerifiedGivesCRC32(t *testing.T) {
	large, err := io.ReadAll(testutil.NewGenerated(3_000_000))
	if err != nil {
		t.Fatal(err)
	}
	samples := append(slices.Clone(crcSamples), crcSample{"3,000,000 bytes", large})

	f := newFixture(t)
	for _, sample := range samples {
		t.Run(sample.name, func(t *testing.T) {
			stored, ok := f.importBytes(t, sample.content, nil).(Stored)
			if !ok || stored.Outcome != Archived {
				t.Fatalf("import = %#v, want Stored with Archived", stored)
			}

			original, err := f.archive.OpenVerified(context.Background(), stored.Message.ID)
			if err != nil {
				t.Fatalf("OpenVerified: %v", err)
			}
			defer original.File.Close()

			if want := crc32.ChecksumIEEE(sample.content); original.CRC32 != want {
				t.Errorf("CRC32 = %08x, want %08x", original.CRC32, want)
			}
			if offset, err := original.File.Seek(0, io.SeekCurrent); err != nil || offset != 0 {
				t.Fatalf("file offset = %d, %v, want 0", offset, err)
			}
			read, err := io.ReadAll(original.File)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(read, sample.content) {
				t.Errorf("read back %d bytes that differ from the %d imported", len(read), len(sample.content))
			}
		})
	}
}

// A read that finds no original, or a changed one, records the message's
// capture time and size with it, for the status screen.
func TestFailedReadsDescribeTheMessage(t *testing.T) {
	f := newFixture(t)
	missing, damaged, cut := f.storeMail(t, "missing"), f.storeMail(t, "damaged"), f.storeMail(t, "cut off while sent")
	f.removeOriginal(t, missing)
	appendByte(t, f.archive.blobPath(damaged.ContentHash))
	for _, message := range []Message{missing, damaged} {
		if _, err := f.archive.OpenVerified(t.Context(), message.ID); err == nil {
			t.Fatalf("OpenVerified(%d) succeeded", message.ID)
		}
	}
	failures := f.status.Snapshot().Failures
	assertFinding(t, failures, opstatus.StoredOriginalMissing, missing)
	assertFinding(t, failures, opstatus.StoredOriginalDamaged, damaged)

	original, err := f.archive.OpenVerified(t.Context(), cut.ID)
	if err != nil {
		t.Fatal(err)
	}
	original.File.Close()
	f.archive.RecordDamaged(original)
	assertFinding(t, f.status.Snapshot().Failures[2:], opstatus.StoredOriginalDamaged, cut)
}
