package testutil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// FindRepoRoot walks up from the working directory to the directory holding
// go.mod.
func FindRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("no go.mod above the working directory")
		}
		dir = parent
	}
}

// RepoRoot returns the repository root directory or fails t.
func RepoRoot(t testing.TB) string {
	t.Helper()
	dir, err := FindRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// SearchBinary returns the path to bin/mailarkiv-search or fails t.
func SearchBinary(t testing.TB) string {
	t.Helper()
	return builtBinary(t, filepath.Join("bin", "mailarkiv-search"), "search:build")
}

// FaultsSearchBinary returns the path to bin/faults/mailarkiv-search or fails t.
func FaultsSearchBinary(t testing.TB) string {
	t.Helper()
	return builtBinary(t, filepath.Join("bin", "faults", "mailarkiv-search"), "search:build:faults")
}

func builtBinary(t testing.TB, rel, task string) string {
	t.Helper()
	program := filepath.Join(RepoRoot(t), rel)
	if _, err := os.Stat(program); err != nil {
		t.Fatalf("%s is missing; run mise run %s", program, task)
	}
	return program
}
