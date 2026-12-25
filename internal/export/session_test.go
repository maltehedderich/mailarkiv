package export

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/testkit/exporttest"
)

// pausingConn writes the file to disk. The write that carries the byte at
// pauseAt waits, before writing, until release is closed, and closes paused
// as it starts to wait.
type pausingConn struct {
	file    *os.File
	pauseAt int64
	written int64
	paused  chan struct{}
	release chan struct{}
	didWait bool
}

func newPausingConn(t *testing.T, pauseAt int64) *pausingConn {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "export.zip"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return &pausingConn{file: file, pauseAt: pauseAt, paused: make(chan struct{}), release: make(chan struct{})}
}

func (c *pausingConn) Write(p []byte) (int, error) {
	if !c.didWait && c.written <= c.pauseAt && c.pauseAt < c.written+int64(len(p)) {
		c.didWait = true
		close(c.paused)
		<-c.release
	}
	n, err := c.file.Write(p)
	c.written += int64(n)
	return n, err
}

func (c *pausingConn) Flush() error                     { return nil }
func (c *pausingConn) SetWriteDeadline(time.Time) error { return nil }

func (c *pausingConn) bytes(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(c.file.Name())
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// span is where one entry's local header starts and its data ends.
type span struct{ start, dataStart, end int64 }

// layout reads every entry's span from a complete export file.
func layout(t *testing.T, path string) map[string]span {
	t.Helper()
	reader, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	spans := map[string]span{}
	for _, f := range reader.File {
		dataStart, err := f.DataOffset()
		if err != nil {
			t.Fatal(err)
		}
		// A stored entry's local header is 30 bytes, its name, and its extra
		// field, which the export writes alike in both headers.
		start := dataStart - 30 - int64(len(f.Name)) - int64(len(f.Extra))
		spans[f.Name] = span{start: start, dataStart: dataStart, end: dataStart + int64(f.CompressedSize64)}
	}
	return spans
}

// generated is a mail-shaped reader of exactly size bytes, so a 150 MB
// original never sits in memory.
type generated struct {
	size, offset int64
}

var generatedPattern = []byte("Subject: generated\r\n\r\n0123456789abcdefghijklmnopqrstuvwxyz\r\n")

// generatedRun repeats the pattern past 64 KiB, so a read copies runs of it
// rather than single bytes. Tests generate gigabytes under the race detector.
var generatedRun = bytes.Repeat(generatedPattern, 1<<16/len(generatedPattern)+2)

func (g *generated) Read(p []byte) (int, error) {
	if g.offset >= g.size {
		return 0, io.EOF
	}
	p = p[:min(int64(len(p)), g.size-g.offset)]
	for n := 0; n < len(p); {
		start := (g.offset + int64(n)) % int64(len(generatedPattern))
		n += copy(p[n:], generatedRun[start:])
	}
	g.offset += int64(len(p))
	return len(p), nil
}

// A session that ends while its export runs stops the export before the next
// entry, so the file always ends at an entry's edge, even in the middle of a
// message that takes many writes. Sign-out, a new password, and expiry each
// end it. A cut this way records no failure, and its file is refused as
// incomplete.
func TestExportStopsWhenSessionEnds(t *testing.T) {
	f := newFixture(t)
	small := f.importMail(t, mail("newest"))
	// The export copies 32 KiB at a time, so 1 MiB is 32 writes.
	stored, err := f.archive.Import(context.Background(), &generated{size: 1 << 20}, archive.ImportMeta{AccountEmail: "admin@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	big := stored.(archive.Stored).Message.ID
	oldest := f.importMail(t, mail("oldest"))
	for id, listDate := range map[int64]int64{small: 3_000, big: 2_000, oldest: 1_000} {
		f.setListDate(t, id, listDate)
	}
	ids := []int64{oldest, big, small}
	items, err := f.archive.Snapshot(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(items))
	for i, item := range items {
		names[i] = emlPath(item.ContentHash)
	}
	if items[1].MessageID != big {
		t.Fatalf("message %d is second in list order, want the large message %d", items[1].MessageID, big)
	}

	reference := newPausingConn(t, -1)
	session := f.session(t, "reference@example.test")
	if err := f.module.Send(context.Background(), f.claim(t, f.start(t, session, ids), session), reference); err != nil {
		t.Fatalf("send the complete export: %v", err)
	}
	spans := layout(t, reference.file.Name())
	sums := spans["SHA256SUMS"]

	ends := []struct {
		name string
		end  func(t *testing.T, address, token string)
	}{
		{"sign-out", func(t *testing.T, _, token string) {
			if err := f.identity.SignOut(context.Background(), token); err != nil {
				t.Fatal(err)
			}
		}},
		{"new password", func(t *testing.T, address, _ string) {
			if _, err := f.identity.SetPassword(context.Background(), address, "another horse battery"); err != nil {
				t.Fatal(err)
			}
		}},
		{"expiry", func(t *testing.T, _, _ string) {
			f.clock.Set(f.clock.Now().Add(12 * time.Hour))
		}},
	}
	cuts := []struct {
		name    string
		pauseAt int64
		// entries is what the file holds, the last ending the file.
		entries []string
	}{
		{"inside the 1 MiB entry", (spans[names[1]].dataStart + spans[names[1]].end) / 2, names[:2]},
		{"at an entry's last byte", spans[names[0]].end - 1, names[:1]},
		{"inside SHA256SUMS", (sums.dataStart + sums.end) / 2, append(slices.Clone(names), "SHA256SUMS")},
	}

	accounts := 0
	for _, end := range ends {
		for _, cut := range cuts {
			t.Run(end.name+"/"+cut.name, func(t *testing.T) {
				// Its own account, so a new password ends no other case's session.
				accounts++
				address := fmt.Sprintf("admin-%d@example.test", accounts)
				session, token := f.signIn(t, address)
				e := f.start(t, session, ids)
				claimed := f.claim(t, e, session)
				conn := newPausingConn(t, cut.pauseAt)
				sent := make(chan error, 1)
				go func() { sent <- f.module.Send(context.Background(), claimed, conn) }()

				<-conn.paused
				end.end(t, address, token)
				close(conn.release)

				if err := <-sent; err == nil {
					t.Fatal("Send returned nil, want an error")
				}
				assertEnded(t, e, Stopped, StopSessionEnded)
				partial := conn.bytes(t)
				last := spans[cut.entries[len(cut.entries)-1]]
				if int64(len(partial)) != last.end {
					t.Errorf("the file ends after %d bytes, want %d, where %s ends", len(partial), last.end, cut.entries[len(cut.entries)-1])
				}
				result := exporttest.CheckCut(t, partial)
				if !slices.Equal(result.Entries, cut.entries) || result.Manifest {
					t.Errorf("the cut file holds %v, manifest %t; want %v and no manifest", result.Entries, result.Manifest, cut.entries)
				}
				f.assertNoFailures(t)
			})
		}
	}
}
