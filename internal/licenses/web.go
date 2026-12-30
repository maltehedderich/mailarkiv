package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// webReport is what Vite's build.license option writes. vite.config.ts names
// the file.
const webReport = "frontend/.svelte-kit/output/client/.vite/license.json"

const nodeModules = "frontend/node_modules"

// lucideLicense is the LICENSE file of github.com/lucide-icons/lucide. The npm
// package with the icons leaves it out.
//
//go:embed texts/lucide.txt
var lucideLicense string

// webComponents returns the packages in the built interface. Vite's report
// covers the bundled packages and fonts. It leaves out icons, because
// unplugin-icons turns them into components of ours, and the helper that Vite
// itself adds to the bundle.
func webComponents() ([]component, error) {
	data, err := os.ReadFile(webReport)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s is missing. Run mise run frontend:build first", webReport)
	}
	if err != nil {
		return nil, err
	}
	components, err := reportComponents(data)
	if err != nil {
		return nil, err
	}
	icons, err := iconComponent()
	if err != nil {
		return nil, err
	}
	vite, err := viteComponent()
	if err != nil {
		return nil, err
	}
	return append(components, icons, vite), nil
}

func reportComponents(data []byte) ([]component, error) {
	var packages []struct {
		Name       string `json:"name"`
		Version    string `json:"version"`
		Identifier string `json:"identifier"`
		Text       string `json:"text"`
	}
	if err := json.Unmarshal(data, &packages); err != nil {
		return nil, fmt.Errorf("read %s: %w", webReport, err)
	}
	if len(packages) == 0 {
		return nil, fmt.Errorf("%s lists no packages", webReport)
	}
	var components []component
	for _, p := range packages {
		components = append(components, component{p.Name, p.Version, p.Identifier, []text{{"LICENSE", p.Text}}})
	}
	return components, nil
}

func iconComponent() (component, error) {
	sets, err := filepath.Glob(filepath.Join(nodeModules, "@iconify-json", "*"))
	if err != nil {
		return component{}, err
	}
	if len(sets) != 1 || filepath.Base(sets[0]) != "lucide" {
		return component{}, fmt.Errorf("the icon sets are %q, but web.go has a license text only for lucide", sets)
	}
	return npmComponent("@iconify-json/lucide", lucideLicense)
}

func viteComponent() (component, error) {
	path := filepath.Join(nodeModules, "vite", "LICENSE.md")
	data, err := os.ReadFile(path)
	if err != nil {
		return component{}, err
	}
	// The rest is about packages inside Vite, which don't reach our bundle.
	own, _, found := strings.Cut(string(data), "\n# Licenses of bundled dependencies")
	if !found {
		return component{}, fmt.Errorf("%s no longer separates Vite's own license from the others", path)
	}
	return npmComponent("vite", own)
}

func npmComponent(name, license string) (component, error) {
	path := filepath.Join(nodeModules, filepath.FromSlash(name), "package.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return component{}, err
	}
	var p struct {
		Version string `json:"version"`
		License string `json:"license"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return component{}, fmt.Errorf("read %s: %w", path, err)
	}
	return component{name, p.Version, p.License, []text{{"LICENSE", license}}}, nil
}
