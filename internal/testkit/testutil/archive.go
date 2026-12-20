package testutil

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
)

// TarBuilder writes a tar archive in memory and records where each entry's
// header starts.
type TarBuilder struct {
	t       testing.TB
	buf     bytes.Buffer
	w       *tar.Writer
	offsets []int
}

func NewTar(t testing.TB) *TarBuilder {
	b := &TarBuilder{t: t}
	b.w = tar.NewWriter(&b.buf)
	return b
}

func (b *TarBuilder) Add(header *tar.Header, body []byte) *TarBuilder {
	b.t.Helper()
	if header.Mode == 0 && header.Typeflag != tar.TypeXGlobalHeader {
		header.Mode = 0o600
	}
	if header.Typeflag == tar.TypeReg {
		header.Size = int64(len(body))
	}
	b.offsets = append(b.offsets, b.buf.Len())
	if err := b.w.WriteHeader(header); err != nil {
		b.t.Fatalf("write the header of %q: %v", header.Name, err)
	}
	if _, err := b.w.Write(body); err != nil {
		b.t.Fatal(err)
	}
	if err := b.w.Flush(); err != nil {
		b.t.Fatal(err)
	}
	return b
}

// Raw adds an entry written by hand, such as one Go's writer can't write.
func (b *TarBuilder) Raw(entry []byte) *TarBuilder {
	b.offsets = append(b.offsets, b.buf.Len())
	b.buf.Write(entry)
	return b
}

func (b *TarBuilder) File(name string, body []byte) *TarBuilder {
	b.t.Helper()
	return b.Add(&tar.Header{Name: name, Typeflag: tar.TypeReg}, body)
}

func (b *TarBuilder) Dir(name string) *TarBuilder {
	b.t.Helper()
	return b.Add(&tar.Header{Name: name, Typeflag: tar.TypeDir, Mode: 0o700}, nil)
}

func (b *TarBuilder) Symlink(name, target string) *TarBuilder {
	b.t.Helper()
	return b.Add(&tar.Header{Name: name, Typeflag: tar.TypeSymlink, Linkname: target}, nil)
}

// Offsets returns the byte offset where each added entry's header starts.
func (b *TarBuilder) Offsets() []int { return b.offsets }

func (b *TarBuilder) Bytes() []byte {
	b.t.Helper()
	if err := b.w.Close(); err != nil {
		b.t.Fatal(err)
	}
	return b.buf.Bytes()
}

func (b *TarBuilder) GzipBytes() []byte {
	b.t.Helper()
	return Gzip(b.t, b.Bytes())
}

func Gzip(t testing.TB, content []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	if _, err := w.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// GzipCut compresses content and cuts the result so it decompresses to
// content[:at] and then ends early.
func GzipCut(t testing.TB, content []byte, at int) []byte {
	t.Helper()
	whole, cut := GzipFlushedAt(t, content, at)
	return whole[:cut]
}

// GzipFlushedAt compresses content whole and returns where to cut the result
// so it decompresses to content[:at].
func GzipFlushedAt(t testing.TB, content []byte, at int) (whole []byte, cut int) {
	t.Helper()
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	if _, err := w.Write(content[:at]); err != nil {
		t.Fatal(err)
	}
	// A flush makes everything written so far decodable on its own.
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	cut = out.Len()
	if _, err := w.Write(content[at:]); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes(), cut
}
