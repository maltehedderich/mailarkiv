package mailparse

import (
	"bytes"
	"strings"

	"github.com/jhillyerd/enmime/v2"
)

// Kind is a problem kind's wire word.
type Kind string

const (
	UnknownCharset     Kind = "unknown_charset"
	InvalidEncoding    Kind = "invalid_encoding"
	MalformedHeader    Kind = "malformed_header"
	MalformedStructure Kind = "malformed_structure"
	CutShort           Kind = "cut_short"
	TooManyParts       Kind = "too_many_parts"
	NestedTooDeeply    Kind = "nested_too_deeply"
	BodyCut            Kind = "body_cut"
	TookTooLong        Kind = "took_too_long"
	// MalformedJournalReport is a journal report that shows as received,
	// because the message inside it couldn't be shown.
	MalformedJournalReport Kind = "malformed_journal_report"
	// UnknownEnvelopeLine is a journal envelope with a line that gave
	// nothing, so a recipient may be missing.
	UnknownEnvelopeLine Kind = "unknown_envelope_line"
)

// Problem is one kind of problem in one part. It never holds enmime's error
// detail, which can quote the message.
type Problem struct {
	// Position is the part number, or "" for the whole message.
	Position string `json:"position"`
	// DeclaredType is "" when the part declares none.
	DeclaredType string `json:"declared_type,omitempty"`
	Kind         Kind   `json:"kind"`
}

// kindOf maps an enmime error name to a problem kind. A name enmime adds
// later counts as malformed structure until we decide otherwise.
func kindOf(name string) Kind {
	switch name {
	case enmime.ErrorCharsetConversion, enmime.ErrorCharsetDeclaration:
		return UnknownCharset
	case enmime.ErrorMalformedBase64, enmime.ErrorContentEncoding:
		return InvalidEncoding
	case enmime.ErrorMalformedHeader, enmime.ErrorMissingContentType:
		return MalformedHeader
	default:
		return MalformedStructure
	}
}

// problemList keeps each kind once per part, in the order first found.
type problemList struct {
	items []Problem
	seen  map[[2]string]bool
}

func (l *problemList) add(position, declared string, kind Kind) {
	key := [2]string{position, string(kind)}
	if l.seen[key] {
		return
	}
	if l.seen == nil {
		l.seen = make(map[[2]string]bool)
	}
	l.seen[key] = true
	l.items = append(l.items, Problem{Position: position, DeclaredType: declared, Kind: kind})
}

func (l *problemList) addPart(part *enmime.Part, position string) {
	if namedUntypedFile(part) {
		return
	}
	redundant := redundantBoundaries(part)
	for _, err := range part.Errors {
		if redundant && err.Name == enmime.ErrorDataHasBoundary {
			continue
		}
		l.add(position, declaredType(part), kindOf(err.Name))
	}
}

// damaged reports whether a part has an encoding error.
func damaged(part *enmime.Part) bool {
	for _, err := range part.Errors {
		if kindOf(err.Name) == InvalidEncoding {
			return true
		}
	}
	return false
}

// enmime records the error on the parent before decoding the child. A
// missing child or an actual delimiter in the text makes recovery uncertain.
func redundantBoundaries(parent *enmime.Part) bool {
	count := 0
	for _, e := range parent.Errors {
		if e.Name == enmime.ErrorDataHasBoundary {
			count++
		}
	}
	if count == 0 {
		return false
	}
	for p := parent.FirstChild; p != nil; p = p.NextSibling {
		if p.Boundary == "" || (p.ContentType != "text/plain" && p.ContentType != "text/html") {
			continue
		}
		if len(p.Errors) > 0 || len(p.Content) == 0 || p.FirstChild != nil {
			return false
		}
		marker := []byte("--" + p.Boundary)
		for line := range bytes.Lines(p.Content) {
			if bytes.HasPrefix(line, marker) {
				return false
			}
		}
		count--
	}
	return count == 0
}

func missingTypeOnly(p *enmime.Part) bool {
	for _, e := range p.Errors {
		if e.Name != enmime.ErrorMissingContentType {
			return false
		}
	}
	return len(p.Errors) > 0
}

func namedUntypedFile(p *enmime.Part) bool {
	return p.ContentType == "" && len(p.Content) > 0 && missingTypeOnly(p) &&
		strings.EqualFold(p.Disposition, "attachment") &&
		strings.HasPrefix(strings.TrimSpace(p.Header.Get("Content-Type")), ";") &&
		strings.TrimSpace(headerParameter(p, "Content-Type", "name")) != "" &&
		strings.TrimSpace(headerParameter(p, "Content-Disposition", "filename")) != ""
}
