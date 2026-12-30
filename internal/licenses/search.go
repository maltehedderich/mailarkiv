package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// muslLicense is the COPYRIGHT file of musl 1.2.5, the C library that Rust
// links into static programs. Rust's own notices leave it out.
//
//go:embed texts/musl.txt
var muslLicense string

// crate is the part of a package in `cargo metadata` that searchComponents
// reads.
type crate struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Version      string `json:"version"`
	License      string `json:"license"`
	Repository   string `json:"repository"`
	ManifestPath string `json:"manifest_path"`
}

type cargoMetadata struct {
	Packages []crate `json:"packages"`
	Resolve  struct {
		Root  string `json:"root"`
		Nodes []struct {
			ID   string `json:"id"`
			Deps []struct {
				Pkg      string `json:"pkg"`
				DepKinds []struct {
					// Kind is null for a normal dependency, else "build" or "dev".
					Kind *string `json:"kind"`
				} `json:"dep_kinds"`
			} `json:"deps"`
		} `json:"nodes"`
	} `json:"resolve"`
}

// searchComponents returns the crates in the search program, and the libraries
// that Rust adds to it.
func searchComponents() ([]component, error) {
	arch, ok := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	if !ok {
		return nil, fmt.Errorf("the search program isn't built for %s", runtime.GOARCH)
	}
	out, err := output(nil, "cargo", "metadata", "--locked", "--format-version=1",
		"--filter-platform="+arch+"-unknown-linux-musl", "--manifest-path=mailarkiv-search/Cargo.toml")
	if err != nil {
		return nil, err
	}
	var metadata cargoMetadata
	if err := json.Unmarshal(out, &metadata); err != nil {
		return nil, fmt.Errorf("read the output of cargo metadata: %w", err)
	}
	sysroot, err := output(nil, "rustc", "--print=sysroot")
	if err != nil {
		return nil, err
	}
	docs := filepath.Join(strings.TrimSpace(string(sysroot)), "share", "doc", "rust")
	apache, err := os.ReadFile(filepath.Join(docs, "licenses", "Apache-2.0.txt"))
	if err != nil {
		return nil, err
	}
	components, err := crateComponents(linkedCrates(metadata), string(apache))
	if err != nil {
		return nil, err
	}
	std, err := rustComponent(docs)
	if err != nil {
		return nil, err
	}
	musl := component{"musl", "1.2.5", "MIT", []text{{"COPYRIGHT", muslLicense}}}
	return append(components, musl, std), nil
}

// linkedCrates returns the crates that the program reaches without build and
// dev dependencies, sorted by name. It includes procedural macros, which only
// run at build time, because cargo doesn't tell them apart here.
func linkedCrates(metadata cargoMetadata) []crate {
	next := map[string][]string{}
	for _, node := range metadata.Resolve.Nodes {
		for _, dep := range node.Deps {
			for _, kind := range dep.DepKinds {
				if kind.Kind == nil {
					next[node.ID] = append(next[node.ID], dep.Pkg)
					break
				}
			}
		}
	}
	linked := map[string]bool{}
	queue := []string{metadata.Resolve.Root}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if !linked[id] {
			linked[id] = true
			queue = append(queue, next[id]...)
		}
	}
	var crates []crate
	for _, c := range metadata.Packages {
		if linked[c.ID] && c.ID != metadata.Resolve.Root {
			crates = append(crates, c)
		}
	}
	sort.Slice(crates, func(i, j int) bool { return crates[i].Name < crates[j].Name })
	return crates
}

// crateComponents reads each crate's license files, at any depth, because
// libmimalloc-sys has mimalloc's in a subdirectory. apache is the text of the
// Apache License.
func crateComponents(crates []crate, apache string) ([]component, error) {
	components := make([]component, len(crates))
	for i, c := range crates {
		texts, err := crateTexts(filepath.Dir(c.ManifestPath))
		if err != nil {
			return nil, err
		}
		// htmlescape has no license file and no copyright notice anywhere, also
		// not in its repository. Of the licenses it offers, Apache-2.0 is the
		// one that can be met without a notice.
		if c.Name == "htmlescape" && len(texts) == 0 {
			texts = []text{{"Apache-2.0", apache}}
		}
		components[i] = component{c.Name, c.Version, c.License, texts}
	}
	// Tantivy publishes most of its crates without the LICENSE file at the root
	// of its repository. The crate tantivy has it.
	for i, c := range crates {
		if len(components[i].texts) > 0 || c.Repository == "" {
			continue
		}
		for j, other := range crates {
			if other.Repository == c.Repository && other.License == c.License && len(components[j].texts) > 0 {
				components[i].texts = components[j].texts
				break
			}
		}
	}
	return components, nil
}

func crateTexts(root string) ([]text, error) {
	var texts []text
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}
		found, err := licenseTexts(root, path)
		texts = append(texts, found...)
		return err
	})
	return texts, err
}

// rustComponent returns Rust's standard library with the notices that come with
// the toolchain. They also cover the crates inside the library.
func rustComponent(docs string) (component, error) {
	const file = "COPYRIGHT-library.html"
	page, err := os.ReadFile(filepath.Join(docs, file))
	if err != nil {
		return component{}, err
	}
	version, err := output(nil, "rustc", "--version")
	if err != nil {
		return component{}, err
	}
	fields := strings.Fields(string(version))
	if len(fields) < 2 {
		return component{}, fmt.Errorf("rustc --version printed %q", version)
	}
	return component{"Rust standard library", fields[1], "MIT OR Apache-2.0",
		[]text{{file, plainText(file, page)}}}, nil
}
