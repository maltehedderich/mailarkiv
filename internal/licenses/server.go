package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
)

// goPackage is the part of `go list -json` that serverComponents reads.
type goPackage struct {
	Dir    string
	Module *struct {
		Path    string
		Version string
		Dir     string
		Main    bool
	}
}

// serverComponents returns Go itself and the modules compiled into the server.
func serverComponents() ([]component, error) {
	golang, err := goComponent()
	if err != nil {
		return nil, err
	}
	out, err := output([]string{"GOOS=linux", "CGO_ENABLED=0"},
		"go", "list", "-deps", "-json=Dir,Module", "./cmd/mailarkiv")
	if err != nil {
		return nil, err
	}
	modules, err := moduleComponents(bytes.NewReader(out))
	if err != nil {
		return nil, err
	}
	return append([]component{golang}, modules...), nil
}

func goComponent() (component, error) {
	out, err := output(nil, "go", "env", "GOROOT", "GOVERSION")
	if err != nil {
		return component{}, err
	}
	root, version, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	texts, err := licenseTexts(root, root)
	if err != nil {
		return component{}, err
	}
	return goLicensed("Go standard library", strings.TrimPrefix(version, "go"), texts), nil
}

// moduleComponents reads the packages `go list` prints. A module can hold code
// under several licenses, so it takes the files beside each compiled package
// and in the directories above it, up to the module's root.
func moduleComponents(packages io.Reader) ([]component, error) {
	var components []component
	index := map[string]int{}
	seen := map[string]bool{}
	decoder := json.NewDecoder(packages)
	for {
		var p goPackage
		err := decoder.Decode(&p)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read the output of go list: %w", err)
		}
		if p.Module == nil || p.Module.Main {
			continue
		}
		m := p.Module
		if m.Dir == "" {
			return nil, fmt.Errorf("the source of %s %s isn't downloaded", m.Path, m.Version)
		}
		if _, ok := index[m.Path]; !ok {
			index[m.Path] = len(components)
			components = append(components, component{name: m.Path, version: m.Version})
		}
		c := &components[index[m.Path]]
		for dir := p.Dir; !seen[dir]; dir = filepath.Dir(dir) {
			seen[dir] = true
			texts, err := licenseTexts(m.Dir, dir)
			if err != nil {
				return nil, err
			}
			c.texts = append(c.texts, texts...)
			if dir == m.Dir {
				break
			}
		}
	}
	for i, c := range components {
		components[i] = goLicensed(c.name, c.version, c.texts)
	}
	sort.Slice(components, func(i, j int) bool { return components[i].name < components[j].name })
	return components, nil
}

// goLicensed fills in the license, which Go modules don't state, from the
// wording of the LICENSE file at the module's root.
func goLicensed(name, version string, texts []text) component {
	c := component{name: name, version: version, texts: texts}
	for _, t := range texts {
		switch strings.ToLower(t.file) {
		case "license", "license.txt", "license.md", "copying":
			c.license = licenseOf(t.body)
		}
	}
	return c
}
