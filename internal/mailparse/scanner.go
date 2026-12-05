package mailparse

import (
	"bytes"
	"strconv"
	"strings"
	"unicode"

	"github.com/jhillyerd/enmime/v2/mediatype"
)

// Bounds on the structure Read parses. enmime fails a whole message at its
// own part limit and has no depth limit, and its time grows with the square
// of the depth, so scanParts applies both before enmime runs.
const (
	maxParts = 1_000
	maxDepth = 20
)

// frame is a multipart whose closing delimiter hasn't come yet.
type frame struct {
	// dash is "--" and the boundary, which starts each delimiter line.
	dash []byte
	// position is the multipart's part number, or "" for the message.
	position string
	// closer is dash and "--", the closing delimiter.
	closer []byte
	// depth is the multipart's own depth. Its parts sit one deeper.
	depth int
	parts int
	// stopped is true when enmime's reader stopped at a carriage return in a
	// part and looks for the next delimiter line.
	stopped bool
}

func newFrame(boundary, position string, depth int) frame {
	dash := "--" + boundary
	return frame{dash: []byte(dash), closer: []byte(dash + "--"), position: position, depth: depth}
}

// seeking reports whether enmime reads the multipart line by line, looking
// for its next delimiter: before its first part, and after its reader
// stopped at a carriage return. Inside a part, it reads byte by byte.
func (f *frame) seeking() bool { return f.parts == 0 || f.stopped }

// scanParts walks the multipart structure of original as enmime will split
// it, reading only header blocks and delimiter lines. Parts count in document
// order, multiparts included, and the parts of the message sit at depth 1. At
// the first part past maxParts, or deeper than maxDepth, it cuts the input
// before that part's delimiter line and closes every boundary still open. It
// closes them too when the input ends with one open. It never enters an
// attached message, which enmime reads as one part.
//
// It returns original itself when nothing needed cutting or closing, and a
// new slice otherwise.
func scanParts(original []byte) ([]byte, []Problem) {
	s := lineScanner{input: original}
	root := s.header(nil)
	rootType, rootBoundary, ok := root.multipart(true)
	// A message that ends inside its header has no body to close, and a
	// closer there would join the header.
	if !ok || !root.ended {
		return original, nil
	}
	stack := []frame{newFrame(rootBoundary, "", 0)}
	total := 0
	for {
		start := s.offset
		line, ended, more := s.next()
		if !more {
			break
		}
		index, closing := matchDelimiter(stack, line, ended)
		if index < 0 {
			// Content, a preamble, or an epilogue.
			if top := stack[len(stack)-1]; top.stopped && ended && len(line) > 0 && line[0] != '\r' {
				// enmime wanted a delimiter here and gives up on the multipart.
				stack = stack[:len(stack)-1]
				if len(stack) == 0 {
					return original, nil
				}
			}
			if i := carriageReturnStop(stack, original, start, s.offset); i >= 0 {
				stack = stack[:i+1]
				stack[i].stopped = true
			}
			continue
		}
		// A delimiter of an outer multipart ends the ones inside it.
		stack = stack[:index+1]
		if closing {
			stack = stack[:index]
			if len(stack) == 0 {
				// enmime reads the rest as the message's epilogue.
				return original, nil
			}
			continue
		}
		parent := &stack[index]
		parent.stopped = false
		parent.parts++
		total++
		position := partNumber(parent.position, parent.parts)
		depth := parent.depth + 1
		h := s.header(stack)
		switch {
		case total > maxParts:
			return closeAt(original, start, stack), []Problem{{Position: position, DeclaredType: h.declaredType(), Kind: TooManyParts}}
		case depth > maxDepth:
			return closeAt(original, start, stack), []Problem{{Position: position, DeclaredType: h.declaredType(), Kind: NestedTooDeeply}}
		}
		if h.stop >= 0 {
			// The part ended in its header, so it holds no parts of its own.
			stack = stack[:h.stop+1]
			stack[h.stop].stopped = true
			continue
		}
		if _, boundary, ok := h.multipart(false); ok {
			stack = append(stack, newFrame(boundary, position, depth))
		}
	}
	if len(stack) == 1 && rootBoundary == "" {
		// A message without a boundary has none to close. Read reports it as
		// a malformed structure.
		return original, nil
	}
	return closeAt(original, len(original), stack), []Problem{{Position: "", DeclaredType: rootType, Kind: CutShort}}
}

func partNumber(parent string, number int) string {
	if parent == "" {
		return strconv.Itoa(number)
	}
	return parent + "." + strconv.Itoa(number)
}

// matchDelimiter finds the innermost open multipart that line is a delimiter
// of, as enmime's boundary reader does. In a part, the line starts with the
// boundary, then white space or the line's end, or "--" for the closing
// delimiter. A seeking multipart skips a line that starts with a carriage
// return, and finds its closing delimiter, then its delimiter, anywhere in
// the line. A delimiter needs its line ending, and a closing delimiter
// doesn't. It returns -1 for any other line.
func matchDelimiter(stack []frame, line []byte, ended bool) (index int, closing bool) {
	for i := len(stack) - 1; i >= 0; i-- {
		if f := &stack[i]; f.seeking() {
			switch {
			case len(line) > 0 && line[0] == '\r':
			case bytes.Contains(line, f.closer):
				return i, true
			case ended && delimiterIn(line, f.dash, ended):
				return i, false
			}
			continue
		}
		rest, found := bytes.CutPrefix(line, stack[i].dash)
		if !found {
			continue
		}
		switch {
		case bytes.HasPrefix(rest, []byte("--")):
			return i, true
		case len(rest) == 0 && ended, len(rest) > 0 && unicode.IsSpace(rune(rest[0])):
			return i, false
		}
	}
	return -1, false
}

// delimiterIn reports whether the first boundary in line is followed by white
// space, or ends an ended line.
func delimiterIn(line, dash []byte, ended bool) bool {
	i := bytes.Index(line, dash)
	if i < 0 {
		return false
	}
	rest := line[i+len(dash):]
	return len(rest) == 0 && ended || len(rest) > 0 && unicode.IsSpace(rune(rest[0]))
}

// carriageReturnStop finds the outermost multipart, among those inside a
// part, whose enmime reader stops at a carriage return between start and end.
// The reader takes any carriage return for the start of a CRLF line ending:
// it skips the byte after it and stops when the next bytes, as many as the
// boundary and two more, hold a delimiter or a closing delimiter. It then
// skips the rest of that line and seeks. It returns -1 when no reader stops.
func carriageReturnStop(stack []frame, input []byte, start, end int) int {
	for p := start; p < end; p++ {
		if input[p] != '\r' || p+1 < len(input) && input[p+1] == '\n' {
			continue
		}
		for i := range stack {
			f := &stack[i]
			limit := p + 2 + len(f.dash) + 2
			if f.seeking() || limit > len(input) {
				continue
			}
			next := input[p+2 : limit]
			if bytes.Contains(next, f.closer) || delimiterIn(next, f.dash, false) {
				return i
			}
		}
	}
	return -1
}

// closeAt copies original up to at and appends a closing delimiter for every
// frame in stack, innermost first, in the input's own line ending.
func closeAt(original []byte, at int, stack []frame) []byte {
	eol := []byte("\n")
	if i := bytes.IndexByte(original, '\n'); i > 0 && original[i-1] == '\r' {
		eol = []byte("\r\n")
	}
	out := make([]byte, 0, at+len(eol)+len(stack)*80)
	out = append(out, original[:at]...)
	// A stopped reader takes its closing delimiter anywhere in a line, and a
	// whole line without one makes enmime fail the multipart, so the closer
	// joins the last line.
	if at > 0 && original[at-1] != '\n' && !stack[len(stack)-1].stopped {
		out = append(out, eol...)
	}
	for i := len(stack) - 1; i >= 0; i-- {
		out = append(out, stack[i].closer...)
		out = append(out, eol...)
	}
	return out
}

// lineScanner reads lines of its input from offset.
type lineScanner struct {
	input  []byte
	offset int
}

// next returns the next line without its ending, whether it had one, and
// false at the end of the input.
func (s *lineScanner) next() (line []byte, ended, more bool) {
	if s.offset >= len(s.input) {
		return nil, false, false
	}
	rest := s.input[s.offset:]
	end := bytes.IndexByte(rest, '\n')
	if end < 0 {
		s.offset = len(s.input)
		return rest, false, true
	}
	s.offset += end + 1
	return bytes.TrimSuffix(rest[:end], []byte("\r")), true, true
}

// partHeader is what a header block says about a part's type.
type partHeader struct {
	contentType string
	present     bool
	// ended is false when the input ends inside the header.
	ended bool
	// stop is the multipart whose reader stopped at a carriage return in the
	// header, or -1.
	stop int
}

// header reads a header block up to its blank line, or up to a delimiter of
// a multipart in stack, which enmime's reader stops at. It keeps the first
// Content-Type field, unfolded as enmime unfolds it.
func (s *lineScanner) header(stack []frame) partHeader {
	h := partHeader{stop: -1}
	inContentType := false
	for {
		start := s.offset
		line, ended, more := s.next()
		if !more {
			return h
		}
		if len(line) == 0 {
			h.ended = true
			return h
		}
		if index, _ := matchDelimiter(stack, line, ended); index >= 0 {
			s.offset = start
			h.ended = true
			return h
		}
		if i := carriageReturnStop(stack, s.input, start, s.offset); i >= 0 {
			h.ended = true
			h.stop = i
			return h
		}
		colon := bytes.IndexByte(line, ':')
		switch {
		case line[0] == ' ' || line[0] == '\t', colon < 0:
			// A continuation, indented or not.
			if inContentType {
				h.contentType += " " + strings.TrimSpace(string(line))
			}
		case colon > 0:
			name := strings.TrimRight(string(line[:colon]), " ")
			inContentType = !h.present && strings.EqualFold(name, "Content-Type")
			if inContentType {
				h.present = true
				h.contentType = strings.TrimSpace(string(line[colon+1:]))
			}
		}
	}
}

// multipart reports whether enmime splits the part into parts, and with which
// boundary. The message is split when its type is multipart, even without a
// boundary. A part inside is split when it has a boundary and isn't text.
func (h partHeader) multipart(message bool) (declared, boundary string, ok bool) {
	if !h.present {
		return "", "", false
	}
	mtype, params, _, err := mediatype.Parse(h.contentType)
	if err != nil {
		return "", "", false
	}
	mtype = strings.ToLower(mtype)
	boundary = params["boundary"]
	if message {
		ok = strings.HasPrefix(mtype, "multipart/")
	} else {
		ok = boundary != "" && mtype != "text/plain" && mtype != "text/html"
	}
	return cutRunes(mtype, maxDeclaredType), boundary, ok
}

// declaredType is the part's type as a problem records it: lowercased,
// without parameters, and "" when the part declares none.
func (h partHeader) declaredType() string {
	if !h.present {
		return ""
	}
	mtype, _, _, err := mediatype.Parse(h.contentType)
	if err != nil {
		return ""
	}
	return cutRunes(strings.ToLower(mtype), maxDeclaredType)
}
