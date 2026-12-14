package mailparse

import (
	"strings"
	"testing"
)

func TestRewriteCSS(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{
			name: "unrelated styles stay byte-for-byte identical",
			in:   "body { color: #222; } @media (max-width: 600px) { td { width: 100%; } }",
			want: "body { color: #222; } @media (max-width: 600px) { td { width: 100%; } }",
		},
		{
			name: "drops prefers-color-scheme dark block",
			in:   "body { color: #111; } @media (prefers-color-scheme: dark) { body, td { color: #FFFFFF !important; } } p { margin: 0; }",
			want: "body { color: #111; }  p { margin: 0; }",
		},
		{
			name: "drops spacing and media-type variants",
			in: `:root { color-scheme: light dark; } ` +
				`@media (prefers-color-scheme:dark) { .a { color: #fff !important; } } ` +
				`@media screen and (prefers-color-scheme:dark) { .b { color: #fff !important; } } ` +
				`@media only screen and (prefers-color-scheme: dark) { .c { color: #fff; } } ` +
				`@media all and (prefers-color-scheme: dark) { .d { color: #fff; } }`,
			want: ":root { color-scheme: light; }    ",
		},
		{
			name: "case insensitive and comments inside media query",
			in:   `@MEDIA SCREEN /* c */ AND (/* c */ Prefers-Color-Scheme /* c */ : /* c */ DARK) { body { color: white; } } p { color: black; }`,
			want: " p { color: black; }",
		},
		{
			name: "CSS escapes in @media, prefers-color-scheme, dark, and color-scheme",
			in:   `:root { color-sch\65 me: d\61 rk; } @m\65 dia (\70 refers-color-scheme: \64 ark) { body { color: #fff; } } p { color: #000; }`,
			want: `:root { color-scheme: light; }  p { color: #000; }`,
		},
		{
			name: "keeps light media query active in dark mode",
			in:   `@media (prefers-color-scheme: light) { body { color: #111; } }`,
			want: `@media all { body { color: #111; } }`,
		},
		{
			name: "boolean prefers-color-scheme matches light",
			in:   `@media (prefers-color-scheme) { body { color: #111; } }`,
			want: `@media all { body { color: #111; } }`,
		},
		{
			name: "simplifies combined and/or media queries",
			in: `@media (prefers-color-scheme: dark) and (max-width: 600px) { .a { color: #fff; } }` +
				`@media (max-width: 600px) and (prefers-color-scheme: dark) { .b { color: #fff; } }` +
				`@media screen and (prefers-color-scheme: light) and (max-width: 600px) { .c { color: #111; } }` +
				`@media (prefers-color-scheme: dark) or (max-width: 600px) { .d { color: #222; } }` +
				`@media (prefers-color-scheme: light) or (max-width: 600px) { .e { color: #333; } }`,
			want: `@media screen and (max-width: 600px) { .c { color: #111; } }` +
				`@media (max-width: 600px) { .d { color: #222; } }` +
				`@media all { .e { color: #333; } }`,
		},
		{
			name: "evaluates negated media queries",
			in: `@media not (prefers-color-scheme: dark) { .a { color: #111; } }` +
				`@media not (prefers-color-scheme: light) { .b { color: #fff; } }` +
				`@media not all and (prefers-color-scheme: dark) { .c { color: #222; } }` +
				`@media not screen and (prefers-color-scheme: dark) { .d { color: #333; } }` +
				`@media not screen and (prefers-color-scheme: light) { .e { color: #444; } }` +
				`@media not screen and (prefers-color-scheme: light) and (max-width: 600px) { .f { color: #555; } }` +
				`@media not all and (prefers-color-scheme: light) and (max-width: 600px) and (min-width: 300px) { .g { color: #666; } }`,
			want: `@media all { .a { color: #111; } } ` +
				`@media all { .c { color: #222; } }` +
				`@media all { .d { color: #333; } }` +
				`@media not screen { .e { color: #444; } }` +
				`@media not screen and (max-width: 600px) { .f { color: #555; } }` +
				`@media not ((max-width: 600px) and (min-width: 300px)) { .g { color: #666; } }`,
		},
		{
			name: "comma-separated media query list drops only dark branch",
			in:   `@media print, (prefers-color-scheme: dark) { body { color: #000; } }`,
			want: `@media print { body { color: #000; } }`,
		},
		{
			name: "comma-separated media query list with light branch becomes all",
			in:   `@media print, (prefers-color-scheme: light) { body { color: #000; } }`,
			want: `@media all { body { color: #000; } }`,
		},
		{
			name: "nested @media inside @supports, @media screen, and CSS nesting",
			in: `@supports (color: light-dark(black, white)) { ` +
				`@media (prefers-color-scheme: dark) { p { color: #fff; } } ` +
				`p { color-scheme: light dark; color: light-dark(#111, #fff); } ` +
				`} ` +
				`body { color: #222; @media (prefers-color-scheme: dark) { color: #fff; } font-size: 14px; }`,
			want: `@supports (color: light-dark(black, white)) { ` +
				` ` +
				`p { color-scheme: light; color: light-dark(#111, #fff); } ` +
				`} ` +
				`body { color: #222;  font-size: 14px; }`,
		},
		{
			name: "color-scheme declarations keep !important and preserve light-only values",
			in: `:root { color-scheme: dark !important; } ` +
				`.a { color-scheme: light dark } ` +
				`.b { color-scheme: light; } ` +
				`.c { color-scheme: only light; } ` +
				`.d { color-scheme: normal; } ` +
				`.e { color-scheme: var(--scheme); } ` +
				`.f { --color-scheme: dark; }`,
			want: `:root { color-scheme: light !important; } ` +
				`.a { color-scheme: light} ` +
				`.b { color-scheme: light; } ` +
				`.c { color-scheme: only light; } ` +
				`.d { color-scheme: normal; } ` +
				`.e { color-scheme: light; } ` +
				`.f { --color-scheme: dark; }`,
		},
		{
			name: "color-scheme selector with pseudo-class isn't treated as declaration",
			in:   `div { color-scheme:hover { color: red; } color-scheme: dark; }`,
			want: `div { color-scheme:hover { color: red; } color-scheme: light; }`,
		},
		{
			name: "ignores strings, comments, and unquoted URLs containing braces or keywords",
			in: `/* @media (prefers-color-scheme: dark) { body { color: #fff; } } */` +
				`p { content: "color-scheme: dark; @media (prefers-color-scheme: dark) {}"; }` +
				`@media (prefers-color-scheme: dark) { p { background: url("https://example.test/a}b.png"); content: "}"; } }` +
				`a { background: url(https://example.test/a;b); color-scheme: dark; }`,
			want: `/* @media (prefers-color-scheme: dark) { body { color: #fff; } } */` +
				`p { content: "color-scheme: dark; @media (prefers-color-scheme: dark) {}"; }` +
				` a { background: url(https://example.test/a;b); color-scheme: light; }`,
		},
		{
			name: "HTML comment wrappers around rules in <style>",
			in:   "<!--@media (prefers-color-scheme: dark) { body { color: #fff; } }p { color: #000; }-->",
			want: "<!-- p { color: #000; }-->",
		},
		{
			name: "prevents token merging when dropping @media between adjacent tokens",
			in:   "</;@media (prefers-color-scheme: dark){}style>",
			want: "</; style>",
		},
		{
			name: "unclosed @media dark block drops to end without panicking",
			in:   "p { color: #000; } @media (prefers-color-scheme: dark) { body { color: #fff;",
			want: "p { color: #000; } ",
		},
		{
			name: "invalid mixed and/or query with prefers-color-scheme evaluates false",
			in:   "@media (prefers-color-scheme: light) and (max-width: 600px) or (min-width: 100px) { body { color: red; } } p { color: black; }",
			want: " p { color: black; }",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := rewriteCSS(tt.in); got != tt.want {
				t.Errorf("rewriteCSS gave:\n%q\nwant:\n%q", got, tt.want)
			}
		})
	}
}

func TestRewriteStyleAttr(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{
			name: "unrelated inline style unchanged",
			in:   "color: red; background: white",
			want: "color: red; background: white",
		},
		{
			name: "rewrites color-scheme light dark",
			in:   "color-scheme: light dark; color: #111",
			want: "color-scheme: light; color: #111",
		},
		{
			name: "rewrites color-scheme dark at end without semicolon",
			in:   "color: #111; color-scheme: dark !important",
			want: "color: #111; color-scheme: light !important",
		},
		{
			name: "keeps custom property --color-scheme",
			in:   "--color-scheme: dark; color-scheme: light",
			want: "--color-scheme: dark; color-scheme: light",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := rewriteStyleAttr(tt.in); got != tt.want {
				t.Errorf("rewriteStyleAttr gave %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRewriteCSSHostileNesting(t *testing.T) {
	// Deeply nested braces and parentheses must finish cleanly without
	// exhausting the stack.
	braces := strings.Repeat("{", 50_000) + "color-scheme: dark;" + strings.Repeat("}", 50_000)
	got := rewriteCSS(braces)
	if !strings.Contains(got, "color-scheme: light;") {
		t.Fatalf("deeply nested color-scheme wasn't rewritten")
	}

	parens := "@media " + strings.Repeat("(", 200) + "prefers-color-scheme: dark" + strings.Repeat(")", 200) + " { body { color: #fff; } } p { color: #000; }"
	if got := rewriteCSS(parens); got != " p { color: #000; }" {
		t.Errorf("deeply nested media query gave %q, want %q", got, " p { color: #000; }")
	}

	// Truncated tokens, stray braces, and invalid UTF-8 must never panic or loop.
	malformed := []string{
		`/* unclosed color-scheme: dark`,
		`"unclosed string color-scheme: dark`,
		`url(unclosed color-scheme: dark`,
		`color-scheme: dark\`,
		`@media (prefers-color-scheme: dark`,
		`@media (prefers-color-scheme: dark);`,
		`{ color-scheme: dark; }`,
		"body { color-scheme: \xff\xfe dark; }",
		`@media screen and not (prefers-color-scheme: dark) { body { color: #111; } }`,
	}
	for _, input := range malformed {
		_ = rewriteCSS(input)
		_ = rewriteStyleAttr(input)
	}
}
