package smtpserver

import (
	"bufio"
	"errors"
	"io"
)

// position is where in the line structure a dataReader stands.
type position int

const (
	// atLineStart follows CR LF, or the CR LF of the DATA command.
	atLineStart position = iota
	inLine
	// afterCR follows a CR that has already been passed on.
	afterCR
	// afterDot follows a dot at a line's start, which is held back.
	afterDot
	// afterDotCR follows such a dot and a CR. Both are held back.
	afterDotCR
)

// dataReader reads one message after DATA, as its sender had it before
// encoding it. Only CR LF . CR LF ends the message, where the CR LF of the
// DATA command counts as the first one, and the message keeps its last CR LF.
// The sender added a dot to each line that began with one, so the reader
// removes one leading dot from a line that follows CR LF. Everything else,
// bare CR and LF included, stays as sent. Taking any other line ending as the
// end would let one message hide a second one.
//
// It never reads past the end mark, so the next command stays in reader.
type dataReader struct {
	reader   *bufio.Reader
	position position
	// err is what every read returns once the message or the connection has
	// ended.
	err error
}

func newDataReader(reader *bufio.Reader) *dataReader {
	return &dataReader{reader: reader}
}

// Read returns io.EOF only at the end mark. A connection that ends earlier
// gives io.ErrUnexpectedEOF, so a cut message can't pass as a complete one.
func (d *dataReader) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) && d.err == nil {
		if n > 0 && d.reader.Buffered() == 0 {
			// Pass on what has arrived instead of waiting for more.
			break
		}
		c, err := d.reader.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			d.err = err
			break
		}
		switch {
		case d.position == atLineStart && c == '.':
			d.position = afterDot
			continue
		case d.position == afterDot && c == '\r':
			d.position = afterDotCR
			continue
		case d.position == afterDotCR && c == '\n':
			d.err = io.EOF
			continue
		case d.position == afterDotCR:
			// The dot was a leading one after all, and the CR belongs to the
			// line. Read c again after it.
			if err := d.reader.UnreadByte(); err != nil {
				d.err = err
				continue
			}
			c = '\r'
			d.position = afterCR
		case d.position == afterCR && c == '\n':
			d.position = atLineStart
		case c == '\r':
			d.position = afterCR
		default:
			d.position = inLine
		}
		p[n] = c
		n++
	}
	if n > 0 || len(p) == 0 {
		return n, nil
	}
	return 0, d.err
}
