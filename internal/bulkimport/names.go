package bulkimport

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxLabelLength is the most characters a source label may have.
const maxLabelLength = 100

// maxNameLength is the most characters a recorded name keeps.
const maxNameLength = 1000

// ErrInvalidLabel means a source label is empty, too long, or holds a control
// character once trimmed, or isn't valid UTF-8.
var ErrInvalidLabel = errors.New("a source label must have 1 to 100 characters and no control characters")

// SourceLabel is the label an operator gives an import, such as
// "MailArchiva". Labels compare exactly as stored: MailArchiva and
// mailarchiva are two labels.
type SourceLabel struct{ label string }

// ParseSourceLabel trims what IMAP source names trim, then accepts 1 to 100
// characters with no control characters.
func ParseSourceLabel(raw string) (SourceLabel, error) {
	trimmed := strings.TrimFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || r == '\u200b' || r == '\ufeff'
	})
	n := utf8.RuneCountInString(trimmed)
	if !utf8.ValidString(raw) || n < 1 || n > maxLabelLength || strings.ContainsFunc(trimmed, unicode.IsControl) {
		return SourceLabel{}, ErrInvalidLabel
	}
	return SourceLabel{trimmed}, nil
}

func (l SourceLabel) String() string { return l.label }

// recordedName is the form of an archive's or an entry's name that the
// catalog and the report hold: valid UTF-8 and at most maxNameLength
// characters. It is only ever recorded or printed, never used as a path.
func recordedName(name string) string {
	return shorten(strings.ToValidUTF8(name, "\uFFFD"), maxNameLength)
}

// shorten cuts s to at most limit characters, keeping its start and end
// around an ellipsis.
func shorten(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	head := (limit - 1) / 2
	tail := limit - 1 - head
	return string(runes[:head]) + "…" + string(runes[len(runes)-tail:])
}
