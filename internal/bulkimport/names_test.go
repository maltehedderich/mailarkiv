package bulkimport

import (
	"errors"
	"strings"
	"testing"
)

func TestParseSourceLabel(t *testing.T) {
	// U+200B and U+FEFF, which pasted text carries, are trimmed with spaces.
	const zeroWidthSpace, byteOrderMark = "\xe2\x80\x8b", "\xef\xbb\xbf"
	accepted := []struct {
		name string
		raw  string
		want string
	}{
		{"plain", "MailArchiva", "MailArchiva"},
		{"case kept", "mailarchiva", "mailarchiva"},
		{"trimmed", " \t" + byteOrderMark + "MailArchiva 2024" + zeroWidthSpace + "\n ", "MailArchiva 2024"},
		{"1 character", "\xc3\xa4", "\xc3\xa4"},
		{"100 characters", strings.Repeat("\xc3\xa9", 100), strings.Repeat("\xc3\xa9", 100)},
		{"100 characters once trimmed", "  " + strings.Repeat("a", 100) + "  ", strings.Repeat("a", 100)},
	}
	for _, tt := range accepted {
		t.Run(tt.name, func(t *testing.T) {
			label, err := ParseSourceLabel(tt.raw)
			if err != nil || label.String() != tt.want {
				t.Errorf("ParseSourceLabel(%q) = %q, %v; want %q", tt.raw, label, err, tt.want)
			}
		})
	}

	refused := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"only spaces", " \t" + zeroWidthSpace + " "},
		{"101 characters", strings.Repeat("\xc3\xa9", 101)},
		{"escape inside", "Mail\x1bArchiva"},
		{"tab inside", "Mail\tArchiva"},
		{"newline inside", "Mail\nArchiva"},
		{"DEL inside", "Mail\x7fArchiva"},
		// U+0085, a C1 control that is also a space.
		{"next line inside", "Mail\xc2\x85Archiva"},
		{"invalid UTF-8", "Mail\xffArchiva"},
		{"invalid UTF-8 at the end", "MailArchiva\xff"},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			if label, err := ParseSourceLabel(tt.raw); !errors.Is(err, ErrInvalidLabel) {
				t.Errorf("ParseSourceLabel(%q) = %q, %v; want %v", tt.raw, label, err, ErrInvalidLabel)
			}
		})
	}
}
