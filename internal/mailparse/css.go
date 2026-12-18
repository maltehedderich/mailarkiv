package mailparse

import (
	"strings"
	"unicode/utf8"
)

type cssTokenKind int

const (
	tokSpace cssTokenKind = iota
	tokComment
	tokCDO
	tokCDC
	tokString
	tokURL
	tokAtKeyword
	tokIdent
	tokFunction
	tokDelim
	tokOther
)

type cssToken struct {
	kind cssTokenKind
	raw  string
	val  string
}

// maxMediaDepth bounds nested parentheses inside a media query so hostile CSS
// can't exhaust the call stack.
const maxMediaDepth = 64

// rewriteCSS rewrites a <style> sheet so the preview renders in the light
// colour scheme even when the browser prefers dark: @media queries are
// evaluated with prefers-color-scheme = light, and color-scheme declarations
// become light. Everything else stays byte-for-byte unchanged.
func rewriteCSS(css string) string {
	if !mayHaveColorScheme(css) {
		return css
	}
	return rewriteTokens(tokenizeCSS(css), false)
}

// rewriteStyleAttr rewrites an inline style attribute so color-scheme
// declarations become light. Everything else stays byte-for-byte unchanged.
func rewriteStyleAttr(style string) string {
	if !mayHaveColorScheme(style) {
		return style
	}
	return rewriteTokens(tokenizeCSS(style), true)
}

// mayHaveColorScheme is a fast precheck: both "prefers-color-scheme" and
// "color-scheme" contain "color-scheme", unless written with CSS escapes.
func mayHaveColorScheme(s string) bool {
	return containsFoldASCII(s, "color-scheme") || strings.IndexByte(s, '\\') >= 0
}

// containsFoldASCII reports whether s contains lower (which must be lowercase
// ASCII) ignoring ASCII case.
func containsFoldASCII(s, lower string) bool {
	n := len(lower)
	if n == 0 || len(s) < n {
		return false
	}
	first := lower[0]
	for i := 0; i <= len(s)-n; i++ {
		if lowerASCII(s[i]) != first {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			if lowerASCII(s[i+j]) != lower[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func lowerASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

// rewriteTokens walks a tokenized stylesheet (declList == false) or inline
// declaration list (declList == true) without recursion over blocks.
func rewriteTokens(tokens []cssToken, declList bool) string {
	var out strings.Builder
	out.Grow(rawLen(tokens))
	var lastByte byte
	needSep := false

	emitRaw := func(s string) {
		if s == "" {
			return
		}
		if needSep && out.Len() > 0 && !isCSSSpace(lastByte) && !isCSSSpace(s[0]) {
			out.WriteByte(' ')
		}
		needSep = false
		out.WriteString(s)
		lastByte = s[len(s)-1]
	}
	emitSlice := func(ts []cssToken) {
		for _, t := range ts {
			emitRaw(t.raw)
		}
	}

	depth := 0
	for i := 0; i < len(tokens); {
		// Emit trivia between statements.
		for i < len(tokens) && isStatementTrivia(tokens[i].kind) {
			emitRaw(tokens[i].raw)
			i++
		}
		if i >= len(tokens) {
			break
		}
		tok := tokens[i]
		if tok.kind == tokDelim && tok.raw == "}" {
			emitRaw(tok.raw)
			if depth > 0 {
				depth--
			}
			i++
			continue
		}
		if tok.kind == tokDelim && tok.raw == ";" {
			emitRaw(tok.raw)
			i++
			continue
		}

		// @media rule (at top level or nested inside a block).
		if tok.kind == tokAtKeyword && strings.EqualFold(tok.val, "media") {
			j := scanStatementEnd(tokens, i+1)
			if j < len(tokens) && tokens[j].kind == tokDelim && tokens[j].raw == "{" {
				res := evalMediaQueryList(tokens[i+1 : j])
				switch res.kind {
				case mqFalse:
					i = skipBalancedBraces(tokens, j)
					needSep = true
					continue
				case mqUnchanged:
					emitSlice(tokens[i : j+1])
					depth++
					i = j + 1
					continue
				case mqTrue:
					emitRaw("@media all {")
					depth++
					i = j + 1
					continue
				case mqExpr:
					emitRaw("@media ")
					emitRaw(res.text)
					emitRaw(" {")
					depth++
					i = j + 1
					continue
				}
			}
			// Malformed @media without a block.
			emitSlice(tokens[i:j])
			if j < len(tokens) && tokens[j].kind == tokDelim && tokens[j].raw == ";" {
				emitRaw(";")
				i = j + 1
			} else {
				i = j
			}
			continue
		}

		// color-scheme declaration inside a block or inline style attribute.
		if (declList || depth > 0) && tok.kind == tokIdent && strings.EqualFold(tok.val, "color-scheme") {
			colon := skipTrivia(tokens, i+1)
			if colon < len(tokens) && tokens[colon].kind == tokDelim && tokens[colon].raw == ":" {
				j := scanStatementEnd(tokens, colon+1)
				if j == len(tokens) || (tokens[j].kind == tokDelim && (tokens[j].raw == ";" || tokens[j].raw == "}")) {
					valTokens := tokens[colon+1 : j]
					important, end := splitImportant(valTokens)
					if isLightColorSchemeValue(valTokens[:end]) {
						emitSlice(tokens[i:j])
					} else if important {
						emitRaw("color-scheme: light !important")
					} else {
						emitRaw("color-scheme: light")
					}
					if j < len(tokens) && tokens[j].kind == tokDelim && tokens[j].raw == ";" {
						emitRaw(";")
						i = j + 1
					} else {
						i = j
					}
					continue
				}
			}
		}

		// Any other statement: selector, declaration, or other at-rule.
		j := scanStatementEnd(tokens, i)
		emitSlice(tokens[i:j])
		if j < len(tokens) {
			if tokens[j].kind == tokDelim && tokens[j].raw == ";" {
				emitRaw(";")
				i = j + 1
			} else if tokens[j].kind == tokDelim && tokens[j].raw == "{" {
				emitRaw("{")
				depth++
				i = j + 1
			} else {
				// Stopped at "}", which the next iteration closes.
				i = j
			}
		} else {
			i = j
		}
	}
	return out.String()
}

func isStatementTrivia(k cssTokenKind) bool {
	return k == tokSpace || k == tokComment || k == tokCDO || k == tokCDC
}

func isTrivia(k cssTokenKind) bool {
	return k == tokSpace || k == tokComment
}

func skipTrivia(tokens []cssToken, i int) int {
	for i < len(tokens) && isTrivia(tokens[i].kind) {
		i++
	}
	return i
}

// scanStatementEnd returns the index of the next top-level ";", "{", or "}"
// (skipping balanced (), [], and function calls), or len(tokens).
func scanStatementEnd(tokens []cssToken, i int) int {
	parens := 0
	brackets := 0
	for ; i < len(tokens); i++ {
		t := tokens[i]
		switch t.kind {
		case tokFunction:
			parens++
		case tokDelim:
			switch t.raw {
			case "(":
				parens++
			case ")":
				if parens > 0 {
					parens--
				}
			case "[":
				brackets++
			case "]":
				if brackets > 0 {
					brackets--
				}
			case ";", "{", "}":
				if parens == 0 && brackets == 0 {
					return i
				}
			}
		}
	}
	return i
}

// skipBalancedBraces starts at an opening "{" and returns the index after its
// matching "}", or len(tokens) when unclosed.
func skipBalancedBraces(tokens []cssToken, i int) int {
	depth := 1
	i++
	for i < len(tokens) && depth > 0 {
		if tokens[i].kind == tokDelim {
			if tokens[i].raw == "{" {
				depth++
			} else if tokens[i].raw == "}" {
				depth--
			}
		}
		i++
	}
	return i
}

func rawLen(tokens []cssToken) int {
	n := 0
	for _, t := range tokens {
		n += len(t.raw)
	}
	return n
}

func rawJoin(tokens []cssToken) string {
	var b strings.Builder
	b.Grow(rawLen(tokens))
	for _, t := range tokens {
		b.WriteString(t.raw)
	}
	return b.String()
}

// splitImportant reports whether tokens end with "!important" (ignoring
// trivia) and returns the slice index before "!".
func splitImportant(tokens []cssToken) (bool, int) {
	i := len(tokens) - 1
	for i >= 0 && isTrivia(tokens[i].kind) {
		i--
	}
	if i < 0 || tokens[i].kind != tokIdent || !strings.EqualFold(tokens[i].val, "important") {
		return false, len(tokens)
	}
	i--
	for i >= 0 && isTrivia(tokens[i].kind) {
		i--
	}
	if i < 0 || tokens[i].kind != tokDelim || tokens[i].raw != "!" {
		return false, len(tokens)
	}
	return true, i
}

// isLightColorSchemeValue reports whether a color-scheme value (without
// !important) already stays in the light colour scheme.
func isLightColorSchemeValue(tokens []cssToken) bool {
	var idents []string
	for _, t := range tokens {
		if isTrivia(t.kind) {
			continue
		}
		if t.kind != tokIdent {
			return false
		}
		idents = append(idents, strings.ToLower(t.val))
	}
	switch len(idents) {
	case 1:
		return idents[0] == "light" || idents[0] == "normal"
	case 2:
		return (idents[0] == "only" && idents[1] == "light") ||
			(idents[0] == "light" && idents[1] == "only")
	default:
		return false
	}
}

// --- Media query evaluation (prefers-color-scheme = light) ---

type mqKind int

const (
	mqUnchanged mqKind = iota
	mqFalse
	mqTrue
	mqExpr
)

type mqResult struct {
	kind          mqKind
	text          string
	parenthesized bool // true for "(...)" or a single <media-in-parens>
	mediaType     bool // true for "screen", "only screen", or "screen and (...)"
}

// rewriteMediaAttr evaluates a media attribute value (<style media>,
// <source media>) with prefers-color-scheme = light.
func rewriteMediaAttr(media string) mqResult {
	if !containsFoldASCII(media, "prefers-color-scheme") && strings.IndexByte(media, '\\') < 0 {
		return mqResult{kind: mqUnchanged}
	}
	return evalMediaQueryList(tokenizeCSS(media))
}

func hasPrefersColorScheme(tokens []cssToken) bool {
	for _, t := range tokens {
		if t.kind == tokIdent && strings.EqualFold(t.val, "prefers-color-scheme") {
			return true
		}
	}
	return false
}

// evalMediaQueryList evaluates a comma-separated <media-query-list>.
func evalMediaQueryList(tokens []cssToken) mqResult {
	if !hasPrefersColorScheme(tokens) {
		return mqResult{kind: mqUnchanged}
	}
	queries := splitTopLevelCommas(tokens)
	var kept []string
	for _, q := range queries {
		res := evalMediaQuery(q)
		switch res.kind {
		case mqTrue:
			return mqResult{kind: mqTrue}
		case mqFalse:
			continue
		case mqUnchanged:
			if trimmed := strings.TrimSpace(rawJoin(q)); trimmed != "" {
				kept = append(kept, trimmed)
			}
		case mqExpr:
			kept = append(kept, res.text)
		}
	}
	if len(kept) == 0 {
		return mqResult{kind: mqFalse}
	}
	return mqResult{kind: mqExpr, text: strings.Join(kept, ", ")}
}

func splitTopLevelCommas(tokens []cssToken) [][]cssToken {
	var parts [][]cssToken
	start := 0
	parens := 0
	brackets := 0
	for i, t := range tokens {
		switch t.kind {
		case tokFunction:
			parens++
		case tokDelim:
			switch t.raw {
			case "(":
				parens++
			case ")":
				if parens > 0 {
					parens--
				}
			case "[":
				brackets++
			case "]":
				if brackets > 0 {
					brackets--
				}
			case ",":
				if parens == 0 && brackets == 0 {
					parts = append(parts, tokens[start:i])
					start = i + 1
				}
			}
		}
	}
	parts = append(parts, tokens[start:])
	return parts
}

// evalMediaQuery evaluates one <media-query> with prefers-color-scheme = light.
// Invalid queries evaluate to mqFalse per CSS Media Queries Level 4.
func evalMediaQuery(tokens []cssToken) mqResult {
	if !hasPrefersColorScheme(tokens) {
		return mqResult{kind: mqUnchanged}
	}
	i := skipTrivia(tokens, 0)
	if i >= len(tokens) {
		return mqResult{kind: mqTrue}
	}
	tok := tokens[i]

	// Form 1: starts with "(" -> <media-condition>.
	if tok.kind == tokDelim && tok.raw == "(" {
		return evalMediaCondition(tokens[i:], true, 0)
	}
	if tok.kind != tokIdent {
		return mqResult{kind: mqFalse}
	}

	// "not (...)" is <media-not>; "not <media-type> ..." negates the whole query.
	negate := false
	only := false
	if strings.EqualFold(tok.val, "not") {
		next := skipTrivia(tokens, i+1)
		if next < len(tokens) && ((tokens[next].kind == tokDelim && tokens[next].raw == "(") || tokens[next].kind == tokFunction) {
			return evalMediaCondition(tokens[i:], true, 0)
		}
		negate = true
		i = next
	} else if strings.EqualFold(tok.val, "only") {
		only = true
		i = skipTrivia(tokens, i+1)
	}

	if i >= len(tokens) || tokens[i].kind != tokIdent || isReservedMediaKeyword(tokens[i].val) {
		return mqResult{kind: mqFalse}
	}
	typeTok := tokens[i]
	i = skipTrivia(tokens, i+1)

	var typeRes mqResult
	if strings.EqualFold(typeTok.val, "all") {
		typeRes = mqResult{kind: mqTrue}
	} else {
		text := typeTok.raw
		if only {
			text = "only " + text
		}
		typeRes = mqResult{kind: mqExpr, text: text, mediaType: true}
	}

	combined := typeRes
	if i < len(tokens) {
		if tokens[i].kind != tokIdent || !strings.EqualFold(tokens[i].val, "and") {
			return mqResult{kind: mqFalse}
		}
		cond := evalMediaCondition(tokens[i+1:], false, 0)
		combined = mqAnd(typeRes, cond)
	}
	if negate {
		return mqNot(combined)
	}
	return combined
}

func isReservedMediaKeyword(val string) bool {
	return strings.EqualFold(val, "only") ||
		strings.EqualFold(val, "not") ||
		strings.EqualFold(val, "and") ||
		strings.EqualFold(val, "or") ||
		strings.EqualFold(val, "layer")
}

// evalMediaCondition evaluates <media-condition> (allowOr == true) or
// <media-condition-without-or> (allowOr == false).
func evalMediaCondition(tokens []cssToken, allowOr bool, depth int) mqResult {
	if depth > maxMediaDepth {
		return mqResult{kind: mqFalse}
	}
	i := skipTrivia(tokens, 0)
	if i >= len(tokens) {
		return mqResult{kind: mqFalse}
	}
	if tokens[i].kind == tokIdent && strings.EqualFold(tokens[i].val, "not") {
		inner, next, ok := evalMediaInParens(tokens, skipTrivia(tokens, i+1), depth)
		if !ok || skipTrivia(tokens, next) < len(tokens) {
			return mqResult{kind: mqFalse}
		}
		return mqNot(inner)
	}

	first, next, ok := evalMediaInParens(tokens, i, depth)
	if !ok {
		return mqResult{kind: mqFalse}
	}
	acc := first
	op := ""
	for {
		i = skipTrivia(tokens, next)
		if i >= len(tokens) {
			return acc
		}
		if tokens[i].kind != tokIdent {
			return mqResult{kind: mqFalse}
		}
		var curOp string
		switch {
		case strings.EqualFold(tokens[i].val, "and"):
			curOp = "and"
		case allowOr && strings.EqualFold(tokens[i].val, "or"):
			curOp = "or"
		default:
			return mqResult{kind: mqFalse}
		}
		// CSS Media Queries Level 4 forbids mixing "and" and "or" without parens.
		if op != "" && op != curOp {
			return mqResult{kind: mqFalse}
		}
		op = curOp
		rhs, after, ok := evalMediaInParens(tokens, skipTrivia(tokens, i+1), depth)
		if !ok {
			return mqResult{kind: mqFalse}
		}
		if op == "and" {
			acc = mqAnd(acc, rhs)
		} else {
			acc = mqOr(acc, rhs)
		}
		next = after
	}
}

// evalMediaInParens parses one <media-in-parens> starting at i and returns its
// evaluated result and the token index after its closing ")".
func evalMediaInParens(tokens []cssToken, i int, depth int) (mqResult, int, bool) {
	if i >= len(tokens) {
		return mqResult{}, i, false
	}
	// Unknown function in <general-enclosed>, e.g. foo(...).
	if tokens[i].kind == tokFunction {
		end, ok := findMatchingParen(tokens, i)
		if !ok {
			return mqResult{}, i, false
		}
		return mqResult{
			kind:          mqExpr,
			text:          rawJoin(tokens[i : end+1]),
			parenthesized: true,
		}, end + 1, true
	}
	if tokens[i].kind != tokDelim || tokens[i].raw != "(" {
		return mqResult{}, i, false
	}
	end, ok := findMatchingParen(tokens, i)
	if !ok {
		return mqResult{}, i, false
	}
	inner := tokens[i+1 : end]
	if !hasPrefersColorScheme(inner) {
		return mqResult{
			kind:          mqExpr,
			text:          rawJoin(tokens[i : end+1]),
			parenthesized: true,
		}, end + 1, true
	}

	// Check for a direct (prefers-color-scheme) or (prefers-color-scheme: <val>).
	if res, matched := evalPrefersColorSchemeFeature(inner); matched {
		return res, end + 1, true
	}

	// Otherwise a parenthesized <media-condition>.
	sub := evalMediaCondition(inner, true, depth+1)
	if sub.kind == mqExpr && !sub.parenthesized {
		sub.text = "(" + sub.text + ")"
		sub.parenthesized = true
	}
	return sub, end + 1, true
}

func findMatchingParen(tokens []cssToken, start int) (int, bool) {
	depth := 1
	for i := start + 1; i < len(tokens); i++ {
		switch {
		case tokens[i].kind == tokFunction:
			depth++
		case tokens[i].kind == tokDelim && tokens[i].raw == "(":
			depth++
		case tokens[i].kind == tokDelim && tokens[i].raw == ")":
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return 0, false
}

func evalPrefersColorSchemeFeature(inner []cssToken) (mqResult, bool) {
	var parts []cssToken
	for _, t := range inner {
		if !isTrivia(t.kind) {
			parts = append(parts, t)
		}
	}
	if len(parts) == 0 || parts[0].kind != tokIdent || !strings.EqualFold(parts[0].val, "prefers-color-scheme") {
		return mqResult{}, false
	}
	if len(parts) == 1 {
		// Boolean context: (prefers-color-scheme) matches light.
		return mqResult{kind: mqTrue}, true
	}
	if len(parts) == 3 && parts[1].kind == tokDelim && parts[1].raw == ":" && parts[2].kind == tokIdent {
		if strings.EqualFold(parts[2].val, "light") {
			return mqResult{kind: mqTrue}, true
		}
		return mqResult{kind: mqFalse}, true
	}
	return mqResult{kind: mqFalse}, true
}

func mqNot(a mqResult) mqResult {
	switch a.kind {
	case mqTrue:
		return mqResult{kind: mqFalse}
	case mqFalse:
		return mqResult{kind: mqTrue}
	default:
		if a.mediaType || a.parenthesized {
			return mqResult{kind: mqExpr, text: "not " + a.text}
		}
		return mqResult{kind: mqExpr, text: "not (" + a.text + ")"}
	}
}

func mqAnd(a, b mqResult) mqResult {
	if a.kind == mqFalse || b.kind == mqFalse {
		return mqResult{kind: mqFalse}
	}
	if a.kind == mqTrue {
		return b
	}
	if b.kind == mqTrue {
		return a
	}
	left := a.text
	right := b.text
	if !b.parenthesized {
		right = "(" + right + ")"
	}
	return mqResult{
		kind:      mqExpr,
		text:      left + " and " + right,
		mediaType: a.mediaType,
	}
}

func mqOr(a, b mqResult) mqResult {
	if a.kind == mqTrue || b.kind == mqTrue {
		return mqResult{kind: mqTrue}
	}
	if a.kind == mqFalse {
		return b
	}
	if b.kind == mqFalse {
		return a
	}
	left := a.text
	right := b.text
	if !b.parenthesized {
		right = "(" + right + ")"
	}
	return mqResult{kind: mqExpr, text: left + " or " + right}
}

// --- CSS Syntax Level 3 tokenizer ---

func tokenizeCSS(s string) []cssToken {
	var tokens []cssToken
	n := len(s)
	for i := 0; i < n; {
		c := s[i]

		// Whitespace.
		if isCSSSpace(c) {
			start := i
			for i < n && isCSSSpace(s[i]) {
				i++
			}
			tokens = append(tokens, cssToken{kind: tokSpace, raw: s[start:i]})
			continue
		}

		// Comment /* ... */.
		if c == '/' && i+1 < n && s[i+1] == '*' {
			start := i
			i += 2
			for i < n {
				if s[i] == '*' && i+1 < n && s[i+1] == '/' {
					i += 2
					break
				}
				i++
			}
			tokens = append(tokens, cssToken{kind: tokComment, raw: s[start:i]})
			continue
		}

		// HTML comment delimiters <!-- and --> treated as trivia between rules.
		if c == '<' && i+3 < n && s[i:i+4] == "<!--" {
			tokens = append(tokens, cssToken{kind: tokCDO, raw: s[i : i+4]})
			i += 4
			continue
		}
		if c == '-' && i+2 < n && s[i:i+3] == "-->" {
			tokens = append(tokens, cssToken{kind: tokCDC, raw: s[i : i+3]})
			i += 3
			continue
		}

		// Quoted strings.
		if c == '"' || c == '\'' {
			start := i
			quote := c
			i++
			for i < n {
				ch := s[i]
				if ch == quote {
					i++
					break
				}
				if isCSSNewline(ch) {
					// Unescaped newline ends a bad-string token.
					break
				}
				if ch == '\\' {
					i++
					if i < n {
						if s[i] == '\r' && i+1 < n && s[i+1] == '\n' {
							i += 2
						} else {
							_, sz := utf8.DecodeRuneInString(s[i:])
							i += sz
						}
					}
					continue
				}
				i++
			}
			tokens = append(tokens, cssToken{kind: tokString, raw: s[start:i]})
			continue
		}

		// Hash token #ident so #dark isn't tokenized as ident "dark".
		if c == '#' && i+1 < n && (isIdentChar(s, i+1) || isValidEscape(s, i+1)) {
			start := i
			i++
			_, i = consumeIdent(s, i)
			tokens = append(tokens, cssToken{kind: tokOther, raw: s[start:i]})
			continue
		}

		// Numbers and dimensions (e.g. 600px) so units aren't tokenized as idents.
		if wouldStartNumber(s, i) {
			start := i
			i = consumeNumber(s, i)
			if wouldStartIdent(s, i) {
				_, i = consumeIdent(s, i)
			} else if i < n && s[i] == '%' {
				i++
			}
			tokens = append(tokens, cssToken{kind: tokOther, raw: s[start:i]})
			continue
		}

		// @keyword.
		if c == '@' && wouldStartIdent(s, i+1) {
			start := i
			val, end := consumeIdent(s, i+1)
			tokens = append(tokens, cssToken{kind: tokAtKeyword, raw: s[start:end], val: val})
			i = end
			continue
		}

		// Identifier, function, or unquoted url(...).
		if wouldStartIdent(s, i) {
			start := i
			val, end := consumeIdent(s, i)
			if end < n && s[end] == '(' {
				if strings.EqualFold(val, "url") && isUnquotedURLStart(s, end+1) {
					urlEnd := consumeUnquotedURL(s, end+1)
					tokens = append(tokens, cssToken{kind: tokURL, raw: s[start:urlEnd]})
					i = urlEnd
					continue
				}
				tokens = append(tokens, cssToken{kind: tokFunction, raw: s[start : end+1], val: val})
				i = end + 1
				continue
			}
			tokens = append(tokens, cssToken{kind: tokIdent, raw: s[start:end], val: val})
			i = end
			continue
		}

		// Single delimiter or other code point.
		_, sz := utf8.DecodeRuneInString(s[i:])
		tokens = append(tokens, cssToken{kind: tokDelim, raw: s[i : i+sz]})
		i += sz
	}
	return tokens
}

func isCSSSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func isCSSNewline(b byte) bool {
	return b == '\n' || b == '\r' || b == '\f'
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isHexDigit(b byte) bool {
	return isDigit(b) || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func isIdentStart(s string, i int) bool {
	if i >= len(s) {
		return false
	}
	b := s[i]
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b >= 0x80
}

func isIdentChar(s string, i int) bool {
	if i >= len(s) {
		return false
	}
	b := s[i]
	return isIdentStart(s, i) || isDigit(b) || b == '-'
}

func isValidEscape(s string, i int) bool {
	return i < len(s) && s[i] == '\\' && i+1 < len(s) && !isCSSNewline(s[i+1])
}

func wouldStartIdent(s string, i int) bool {
	if i >= len(s) {
		return false
	}
	if s[i] == '-' {
		return (i+1 < len(s) && s[i+1] == '-') || isIdentStart(s, i+1) || isValidEscape(s, i+1)
	}
	return isIdentStart(s, i) || isValidEscape(s, i)
}

func wouldStartNumber(s string, i int) bool {
	n := len(s)
	if i >= n {
		return false
	}
	if s[i] == '+' || s[i] == '-' {
		i++
		if i >= n {
			return false
		}
	}
	if isDigit(s[i]) {
		return true
	}
	return s[i] == '.' && i+1 < n && isDigit(s[i+1])
}

func consumeNumber(s string, i int) int {
	n := len(s)
	if i < n && (s[i] == '+' || s[i] == '-') {
		i++
	}
	for i < n && isDigit(s[i]) {
		i++
	}
	if i+1 < n && s[i] == '.' && isDigit(s[i+1]) {
		i += 2
		for i < n && isDigit(s[i]) {
			i++
		}
	}
	if i < n && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < n && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < n && isDigit(s[j]) {
			i = j + 1
			for i < n && isDigit(s[i]) {
				i++
			}
		}
	}
	return i
}

func consumeIdent(s string, i int) (string, int) {
	start := i
	var b strings.Builder
	escaped := false
	for i < len(s) {
		if isIdentChar(s, i) {
			if s[i] < 0x80 {
				if escaped {
					b.WriteByte(s[i])
				}
				i++
			} else {
				r, sz := utf8.DecodeRuneInString(s[i:])
				if escaped {
					b.WriteRune(r)
				}
				i += sz
			}
			continue
		}
		if isValidEscape(s, i) {
			if !escaped {
				escaped = true
				b.WriteString(s[start:i])
			}
			r, next := consumeEscape(s, i+1)
			b.WriteRune(r)
			i = next
			continue
		}
		break
	}
	if escaped {
		return b.String(), i
	}
	return s[start:i], i
}

func consumeEscape(s string, i int) (rune, int) {
	if i >= len(s) {
		return utf8.RuneError, i
	}
	if isHexDigit(s[i]) {
		var v uint32
		digits := 0
		for i < len(s) && digits < 6 && isHexDigit(s[i]) {
			v = v*16 + hexVal(s[i])
			i++
			digits++
		}
		if i < len(s) && isCSSSpace(s[i]) {
			if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
		}
		if v == 0 || v > utf8.MaxRune || (v >= 0xD800 && v <= 0xDFFF) {
			return utf8.RuneError, i
		}
		return rune(v), i
	}
	r, sz := utf8.DecodeRuneInString(s[i:])
	return r, i + sz
}

func hexVal(b byte) uint32 {
	switch {
	case b >= '0' && b <= '9':
		return uint32(b - '0')
	case b >= 'a' && b <= 'f':
		return uint32(b-'a') + 10
	default:
		return uint32(b-'A') + 10
	}
}

func isUnquotedURLStart(s string, i int) bool {
	for i < len(s) && isCSSSpace(s[i]) {
		i++
	}
	return i < len(s) && s[i] != '"' && s[i] != '\''
}

func consumeUnquotedURL(s string, i int) int {
	for i < len(s) {
		if s[i] == ')' {
			return i + 1
		}
		if s[i] == '\\' && i+1 < len(s) {
			if s[i+1] == '\r' && i+2 < len(s) && s[i+2] == '\n' {
				i += 3
			} else {
				_, sz := utf8.DecodeRuneInString(s[i+1:])
				i += 1 + sz
			}
			continue
		}
		i++
	}
	return i
}
