package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mitGrant = `Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
`

const mit = "MIT License\n\nCopyright (c) 2026 Example\n\n" + mitGrant

// write creates files below a new directory and returns it.
func write(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func files(c component) string {
	var names []string
	for _, text := range c.texts {
		names = append(names, text.file)
	}
	return strings.Join(names, " ")
}

func TestLicenseOfGoesByWording(t *testing.T) {
	oneLine := "# The MIT License (MIT)\r\n© 2020 Someone Else\r\n" + strings.ReplaceAll(mitGrant, "\n", " ")
	for name, body := range map[string]string{"usual": mit, "other owner and line breaks": oneLine} {
		if got := licenseOf(body); got != "MIT" {
			t.Errorf("%s: license is %q, want MIT", name, got)
		}
	}
	restricted := mit + "\nThe Software may not be sold.\n"
	if got := licenseOf(restricted); approvedLicenses[got] {
		t.Errorf("a text with an added restriction counts as %q", got)
	}
}

func TestCheckNamesEveryProblem(t *testing.T) {
	err := check([]part{{"Server", []component{
		{"fine", "1.0", "MIT", []text{{"LICENSE", mit}}},
		{"copyleft", "1.0", "GPL-3.0-only", []text{{"COPYING", "text"}}},
		{"unstated", "1.0", "", []text{{"LICENSE", "text"}}},
		{"bare", "1.0", "MIT", nil},
		{"blank", "1.0", "MIT", []text{{"LICENSE", " \n"}}},
	}}})
	if err == nil {
		t.Fatal("check passed")
	}
	for _, want := range []string{
		`copyleft 1.0 has the license "GPL-3.0-only"`,
		`unstated 1.0 has the license ""`,
		"bare 1.0 has no license text",
		"blank 1.0 has no license text",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error doesn't say %q:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "fine") {
		t.Errorf("the error names a component without a problem:\n%v", err)
	}
}

func TestModuleComponentsTakeTheFilesOfCompiledPackages(t *testing.T) {
	root := write(t, map[string]string{
		"LICENSE":               mit,
		"NOTICE.txt":            "notice",
		"license.go":            "package module",
		"used/deep/LICENSE-BSD": "deep",
		"unused/LICENSE":        "unused",
	})
	var list strings.Builder
	encoder := json.NewEncoder(&list)
	for _, p := range []map[string]any{
		{"Dir": "/go/src/fmt"},
		{"Dir": "/repo/cmd", "Module": map[string]any{"Path": "main", "Dir": "/repo", "Main": true}},
		{"Dir": filepath.Join(root, "used", "deep"), "Module": map[string]any{"Path": "module", "Version": "v1", "Dir": root}},
		{"Dir": root, "Module": map[string]any{"Path": "module", "Version": "v1", "Dir": root}},
	} {
		if err := encoder.Encode(p); err != nil {
			t.Fatal(err)
		}
	}
	got, err := moduleComponents(strings.NewReader(list.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].name != "module" || got[0].license != "MIT" {
		t.Fatalf("components are %+v, want only module under MIT", got)
	}
	if want := "used/deep/LICENSE-BSD LICENSE NOTICE.txt"; files(got[0]) != want {
		t.Errorf("files are %q, want %q", files(got[0]), want)
	}
}

func TestCrateComponentsFillInMissingFiles(t *testing.T) {
	root := write(t, map[string]string{
		"parent/LICENSE":              "parent's text",
		"parent/c_src/lib/LICENSE":    "nested",
		"child/Cargo.toml":            "",
		"otherlicense/Cargo.toml":     "",
		"norepository/Cargo.toml":     "",
		"htmlescape/Cargo.toml":       "",
		"parent/src/license_check.rs": "",
	})
	crates := []crate{
		{Name: "child", License: "MIT", Repository: "https://example.test/r"},
		{Name: "htmlescape", License: "Apache-2.0 / MIT / MPL-2.0"},
		{Name: "norepository", License: "MIT"},
		{Name: "otherlicense", License: "Apache-2.0", Repository: "https://example.test/r"},
		{Name: "parent", License: "MIT", Repository: "https://example.test/r"},
	}
	for i := range crates {
		crates[i].ManifestPath = filepath.Join(root, crates[i].Name, "Cargo.toml")
	}
	got, err := crateComponents(crates, "apache")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"child":        "LICENSE c_src/lib/LICENSE",
		"htmlescape":   "Apache-2.0",
		"norepository": "",
		"otherlicense": "",
		"parent":       "LICENSE c_src/lib/LICENSE",
	}
	for _, c := range got {
		if files(c) != want[c.name] {
			t.Errorf("%s has the files %q, want %q", c.name, files(c), want[c.name])
		}
	}
}

func TestLinkedCratesLeavesOutBuildAndDevDependencies(t *testing.T) {
	var metadata cargoMetadata
	if err := json.Unmarshal([]byte(`{
		"packages": [
			{"id": "root", "name": "root"}, {"id": "b", "name": "b"}, {"id": "a", "name": "a"},
			{"id": "cc", "name": "cc"}, {"id": "test", "name": "test"}, {"id": "both", "name": "both"}
		],
		"resolve": {"root": "root", "nodes": [
			{"id": "root", "deps": [
				{"pkg": "b", "dep_kinds": [{"kind": null}]},
				{"pkg": "test", "dep_kinds": [{"kind": "dev"}]}
			]},
			{"id": "b", "deps": [
				{"pkg": "a", "dep_kinds": [{"kind": null}]},
				{"pkg": "cc", "dep_kinds": [{"kind": "build"}]},
				{"pkg": "both", "dep_kinds": [{"kind": "build"}, {"kind": null}]}
			]}
		]}
	}`), &metadata); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range linkedCrates(metadata) {
		names = append(names, c.Name)
	}
	if got := strings.Join(names, " "); got != "a b both" {
		t.Errorf("linked crates are %q, want %q", got, "a b both")
	}
}

func TestRenderPrintsASharedTextOnce(t *testing.T) {
	got := string(render([]part{
		{"One", []component{{"a", "1", "MIT", []text{{"LICENSE", "shared\r\ntext\n"}}}}},
		{"Two", []component{{"b", "2", "MIT", []text{{"LICENSE-MIT", "shared\ntext"}, {"NOTICE", "own"}}}}},
	}))
	if n := strings.Count(got, "shared\ntext"); n != 1 {
		t.Errorf("the shared text appears %d times, want once:\n%s", n, got)
	}
	for _, want := range []string{"\nOne\n\n  a 1: MIT\n", "\na 1 (LICENSE)\nb 2 (LICENSE-MIT)\n---", "\nb 2 (NOTICE)\n---"} {
		if !strings.Contains(got, want) {
			t.Errorf("the output lacks %q:\n%s", want, got)
		}
	}
}
