package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// approvedLicenses are the SPDX expressions that components may have, in the
// spelling their packages use. Each one lets us ship the component in compiled
// form as long as its text comes along. Where an expression offers a choice,
// one of the choices does.
var approvedLicenses = map[string]bool{
	"(MIT OR Apache-2.0) AND Unicode-3.0":                 true,
	"Apache-2.0":                                          true,
	"Apache-2.0 / MIT":                                    true,
	"Apache-2.0 / MIT / MPL-2.0":                          true,
	"Apache-2.0 OR MIT":                                   true,
	"Apache-2.0 WITH LLVM-exception OR Apache-2.0 OR MIT": true,
	"BSD-2-Clause":                                        true,
	"BSD-2-Clause OR Apache-2.0 OR MIT":                   true,
	"BSD-3-Clause":                                        true,
	"ISC":                                                 true,
	"MIT":                                                 true,
	"MIT OR Apache-2.0":                                   true,
	"MIT/Apache-2.0":                                      true,
	"OFL-1.1":                                             true,
	"Unlicense OR MIT":                                    true,
	"Unlicense/MIT":                                       true,
	"Zlib":                                                true,
	"zlib-acknowledgement OR MIT":                         true,
}

// approvedTexts names the license of each LICENSE file wording that someone has
// read, by its fingerprint.
var approvedTexts = map[string]string{
	"0cf21bdfd1964a97": "MIT",
	"9d602bd8af1e9c9f": "MIT", // headed "MIT License (Expat)"
	"e031e289a8e5e80c": "MIT", // ends with a link to the license
	"4b209376e68a2a2d": "MIT", // ends with a reference to icu-license.html
	"986c3c3199a93b91": "BSD-2-Clause",
	"9b83d3dee0616d07": "BSD-3-Clause", // names "the copyright holder"
	"33a6705182ebb94d": "BSD-3-Clause", // names "the authors"
	"4682410d5e480515": "BSD-3-Clause", // names "the go-imap project"
	"526279aa5ce65fb2": "BSD-3-Clause", // names "Google Inc."
	"cb1ce31a60c2422f": "BSD-3-Clause", // names "Google LLC"
}

// check returns every component that can't ship, not only the first.
func check(parts []part) error {
	var problems []error
	for _, p := range parts {
		for _, c := range p.components {
			if !approvedLicenses[c.license] {
				problems = append(problems, fmt.Errorf(
					"%s %s has the license %q, which isn't approved. Read it, and add it to internal/licenses/approve.go if its terms fit",
					c.name, c.version, c.license))
			}
			if !hasText(c.texts) {
				problems = append(problems, fmt.Errorf("%s %s has no license text", c.name, c.version))
			}
		}
	}
	return errors.Join(problems...)
}

func hasText(texts []text) bool {
	for _, t := range texts {
		if strings.TrimSpace(t.body) != "" {
			return true
		}
	}
	return false
}

// licenseOf returns the license that a LICENSE file's wording stands for. For
// a wording nobody has read, it returns the fingerprint, which isn't approved.
func licenseOf(body string) string {
	print := fingerprint(body)
	if license, ok := approvedTexts[print]; ok {
		return license
	}
	return "unknown text " + print
}

var (
	// Lines that differ between projects with the same license.
	headingLine = regexp.MustCompile(`(?i)^[\s#]*(copyright\s+(\(c\)|©|\d{4})|\(c\)|©|all rights reserved\.?$|(the )?mit license( \(mit\))?$)`)
	word        = regexp.MustCompile(`[a-z0-9]+`)
)

// fingerprint identifies a license's wording without its title, copyright
// lines, line breaks, and punctuation.
func fingerprint(body string) string {
	var words []string
	for line := range strings.Lines(body) {
		line = strings.TrimSpace(line)
		if !headingLine.MatchString(line) {
			words = append(words, word.FindAllString(strings.ToLower(line), -1)...)
		}
	}
	sum := sha256.Sum256([]byte(strings.Join(words, " ")))
	return hex.EncodeToString(sum[:8])
}
