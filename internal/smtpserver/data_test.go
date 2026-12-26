package smtpserver

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

// encode writes a message the way RFC 5321 tells a sender to: one more dot on
// each line that begins with one, then the end mark. The message must be empty
// or end in CR LF.
func encode(message []byte) []byte {
	encoded := bytes.ReplaceAll(append([]byte("\r\n"), message...), []byte("\r\n."), []byte("\r\n.."))
	return append(encoded[2:], ".\r\n"...)
}

func TestDataReader(t *testing.T) {
	t.Parallel()
	longLine := strings.Repeat("x", 1_000_000)
	tests := []struct {
		name string
		sent string
		want string
	}{
		{"one line", "Hello\r\n.\r\n", "Hello\r\n"},
		{"an empty message", ".\r\n", ""},
		{"an empty line", "\r\n.\r\n", "\r\n"},
		{"a dot of the sender's at a line's start", "..\r\n.\r\n", ".\r\n"},
		{"dots at line starts", "..a\r\n...b\r\n....\r\n.\r\n", ".a\r\n..b\r\n...\r\n"},
		{"a leading dot nobody doubled", ".a\r\n.\r\n", "a\r\n"},
		{"dots inside a line", "a.b..c.\r\n.\r\n", "a.b..c.\r\n"},
		{"a bare CR", "a\rb\r\n.\r\n", "a\rb\r\n"},
		{"a bare LF", "a\nb\r\n.\r\n", "a\nb\r\n"},
		{"a dot after a bare LF", "a\n.b\r\n.\r\n", "a\n.b\r\n"},
		{"a dot after a bare CR", "a\r.b\r\n.\r\n", "a\r.b\r\n"},
		{"8-bit bytes", "Gr\xfc\xdfe \xc3\xa4 \x00\xff\r\n.\r\n", "Gr\xfc\xdfe \xc3\xa4 \x00\xff\r\n"},
		{"a long line", longLine + "\r\n.\r\n", longLine + "\r\n"},
		{"ending in CR CR LF", "a\r\r\n.\r\n", "a\r\r\n"},
		{"a dot, CR, and more", ".\r\r\n.\r\n", "\r\r\n"},
		{"a dot, CR, and a letter", ".\rx\r\n.\r\n", "\rx\r\n"},

		// None of these ends the message, so what follows stays part of it.
		{"LF . LF", "a\n.\nMAIL FROM:<x>\r\n.\r\n", "a\n.\nMAIL FROM:<x>\r\n"},
		{"LF . CR LF", "a\n.\r\nMAIL FROM:<x>\r\n.\r\n", "a\n.\r\nMAIL FROM:<x>\r\n"},
		{"CR . CR", "a\r.\rMAIL FROM:<x>\r\n.\r\n", "a\r.\rMAIL FROM:<x>\r\n"},
		{"CR LF . LF", "a\r\n.\nMAIL FROM:<x>\r\n.\r\n", "a\r\n\nMAIL FROM:<x>\r\n"},
		{"CR LF . CR", "a\r\n.\rMAIL FROM:<x>\r\n.\r\n", "a\r\n\rMAIL FROM:<x>\r\n"},
	}
	const next = "QUIT\r\n"
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reader := bufio.NewReader(strings.NewReader(tt.sent + next))
			body := newDataReader(reader)

			got, err := io.ReadAll(body)

			if err != nil || string(got) != tt.want {
				t.Fatalf("read %s, %v; want %s", abbreviated(got), err, abbreviated([]byte(tt.want)))
			}
			if n, err := body.Read(make([]byte, 8)); n != 0 || err != io.EOF {
				t.Errorf("a read after the end = %d, %v; want io.EOF again", n, err)
			}
			if rest, err := io.ReadAll(reader); err != nil || string(rest) != next {
				t.Errorf("after the message, the connection holds %q, %v; want %q", rest, err, next)
			}
		})
	}
}

func abbreviated(b []byte) string {
	if len(b) > 200 {
		return fmt.Sprintf("%q… (%d bytes)", b[:200], len(b))
	}
	return fmt.Sprintf("%q", b)
}

// The end mark can arrive in any number of pieces.
func TestDataReaderFindsASplitEndMark(t *testing.T) {
	t.Parallel()
	const sent, want = "a\r\n..b\r\n.\r\n", "a\r\n.b\r\n"
	for split := range len(sent) + 1 {
		pieces := io.MultiReader(strings.NewReader(sent[:split]), strings.NewReader(sent[split:]))
		if got, err := io.ReadAll(newDataReader(bufio.NewReader(pieces))); err != nil || string(got) != want {
			t.Errorf("split at %d: read %q, %v; want %q", split, got, err, want)
		}
	}
	single := iotest.OneByteReader(strings.NewReader(sent))
	if got, err := io.ReadAll(iotest.OneByteReader(newDataReader(bufio.NewReader(single)))); err != nil || string(got) != want {
		t.Errorf("one byte at a time: read %q, %v; want %q", got, err, want)
	}
}

// A message whose connection ended isn't complete, wherever it was cut.
func TestDataReaderReportsACutMessage(t *testing.T) {
	t.Parallel()
	const sent = "Subject: x\r\n\r\n..dots\r\n.\r\n"
	for cut := range len(sent) {
		body := newDataReader(bufio.NewReader(strings.NewReader(sent[:cut])))
		if got, err := io.ReadAll(body); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("cut after %d bytes: read %q, %v; want io.ErrUnexpectedEOF", cut, got, err)
		}
		if n, err := body.Read(make([]byte, 8)); n != 0 || err != io.ErrUnexpectedEOF {
			t.Errorf("cut after %d bytes, a later read = %d, %v; want io.ErrUnexpectedEOF again", cut, n, err)
		}
	}
}

// Another failure of the connection isn't the end of the message either.
func TestDataReaderPassesOnAReadError(t *testing.T) {
	t.Parallel()
	broken := errors.New("the network went away")
	reader := io.MultiReader(strings.NewReader("a\r\n"), iotest.ErrReader(broken))
	if got, err := io.ReadAll(newDataReader(bufio.NewReader(reader))); err != broken || string(got) != "a\r\n" {
		t.Errorf("read %q, %v; want the first line and the connection's error", got, err)
	}
}

func FuzzDataReader(f *testing.F) {
	for _, seed := range []string{
		"", "\r\n", ".\r\n", "..\r\n", "a\r\n.\r\n", "a\r\n.b\r\n", "a\r\r\n", "\r", "\n", ".\r", ".\r\r\n", "a\n.\nb\r\n",
		"a\r\n.\nb", "a\r\n.\rb", "\r\n.\r\n.\r\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, input []byte) {
		// A sender completes the last line before the end mark.
		message := append(bytes.Clone(input), "\r\n"...)
		got, err := io.ReadAll(newDataReader(bufio.NewReader(bytes.NewReader(encode(message)))))
		if err != nil || !bytes.Equal(got, message) {
			t.Errorf("sent %q, read %q, %v", message, got, err)
		}

		// Taken as raw input, it ends at the first CR LF . CR LF, counting the
		// CR LF of the DATA command.
		reader := bufio.NewReader(bytes.NewReader(input))
		got, err = io.ReadAll(newDataReader(reader))
		before, after, found := bytes.Cut(append([]byte("\r\n"), input...), []byte("\r\n.\r\n"))
		if !found {
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("raw input %q without an end mark: read %q, %v; want io.ErrUnexpectedEOF", input, got, err)
			}
			return
		}
		// Cut drops the CR LF that also ends the message's last line.
		lines := append(before, "\r\n"...)
		want := bytes.ReplaceAll(lines, []byte("\r\n."), []byte("\r\n"))[2:]
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("raw input %q: read %q, %v; want %q", input, got, err, want)
		}
		if rest, err := io.ReadAll(reader); err != nil || !bytes.Equal(rest, after) {
			t.Errorf("raw input %q: %q stays unread, %v; want %q", input, rest, err, after)
		}
	})
}
