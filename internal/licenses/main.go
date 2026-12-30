// Command licenses writes one file with the license texts of everything in a
// release that isn't MailArkiv's own code: Go modules, web packages, fonts,
// icons, crates, and C code. It fails when a component has no text, or a
// license that approve.go doesn't list.
//
// Run it from the repository root after a frontend build. It describes the
// Linux programs for this machine's architecture, also on macOS.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// A component is something the release contains under a license of its own.
type component struct {
	name    string
	version string
	// license is an SPDX expression, as the component's package states it.
	license string
	texts   []text
}

// A text is one license or notice file.
type text struct {
	file string
	body string
}

// A part is one of the pieces a release is built from.
type part struct {
	title      string
	components []component
}

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

func run(args []string, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "Usage: licenses OUTPUT")
		return 2
	}
	if err := generate(args[0]); err != nil {
		fmt.Fprintf(stderr, "licenses: %v\n", err)
		return 1
	}
	return 0
}

func generate(output string) error {
	server, serverErr := serverComponents()
	web, webErr := webComponents()
	search, searchErr := searchComponents()
	if err := errors.Join(serverErr, webErr, searchErr); err != nil {
		return err
	}
	parts := []part{
		{"Server (mailarkiv)", server},
		{"Web interface (inside mailarkiv)", web},
		{"Search program (mailarkiv-search)", search},
	}
	if err := check(parts); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		return err
	}
	return os.WriteFile(output, render(parts), 0o644)
}

// render lists every component, then prints each distinct text once, under the
// components it belongs to.
func render(parts []part) []byte {
	var out bytes.Buffer
	out.WriteString("Third-party licenses\n\n" +
		"MailArkiv contains the components below. MailArkiv's own license is in the file LICENSE.\n")

	users := map[string][]string{}
	var bodies []string
	for _, p := range parts {
		fmt.Fprintf(&out, "\n%s\n\n", p.title)
		for _, c := range p.components {
			fmt.Fprintf(&out, "  %s %s: %s\n", c.name, c.version, c.license)
			for _, t := range c.texts {
				body := strings.TrimSpace(strings.ReplaceAll(t.body, "\r\n", "\n"))
				if users[body] == nil {
					bodies = append(bodies, body)
				}
				users[body] = append(users[body], fmt.Sprintf("%s %s (%s)", c.name, c.version, t.file))
			}
		}
	}
	for _, body := range bodies {
		fmt.Fprintf(&out, "\n%s\n%s\n%s\n\n%s\n",
			strings.Repeat("=", 80), strings.Join(users[body], "\n"), strings.Repeat("-", 80), body)
	}
	return out.Bytes()
}

// licenseFile matches the names of files with a license, or with a notice or a
// list of authors that a license refers to. Examples are LICENSE-MIT,
// UNLICENSE, ZLIB-LICENSE.txt, and icu-license.html.
var licenseFile = regexp.MustCompile(`(?i)^(([a-z0-9]+-)?(un)?licen[sc]e|copying|copyright|notice|authors)([-_]([a-z0-9_-]|\.[0-9])*)?(\.(txt|md|html))?$`)

// licenseTexts reads the license files directly in dir. Their names in the
// result are relative to root.
func licenseTexts(root, dir string) ([]text, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var texts []text
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !licenseFile.MatchString(entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return nil, err
		}
		texts = append(texts, text{filepath.ToSlash(name), plainText(name, body)})
	}
	return texts, nil
}

var htmlTag = regexp.MustCompile(`<[^>]*>`)

// plainText returns the contents of a license file, without the markup if it's
// an HTML page.
func plainText(name string, body []byte) string {
	if filepath.Ext(name) != ".html" {
		return string(body)
	}
	return html.UnescapeString(htmlTag.ReplaceAllString(string(body), ""))
}

// output runs a program and returns what it prints. The program's own error
// messages go to stderr.
func output(env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", strings.Join(append([]string{name}, args...), " "), err)
	}
	return out, nil
}
