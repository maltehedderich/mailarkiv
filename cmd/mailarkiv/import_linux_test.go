package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The report reaches stdout only after the original, its directory entries,
// and the catalog commit are on disk.
func TestImportSyscallOrder(t *testing.T) {
	stracePath, err := exec.LookPath("strace")
	if err != nil {
		t.Fatalf("this test needs strace: %v", err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(root, "data")
	createAdmin(t, dataDir)
	content := []byte("From: sender@example.test\r\nTo: admin@example.test\r\nSubject: Traced import\r\n\r\nBody.\r\n")
	archivePath := filepath.Join(root, "traced.tar.gz")
	if err := os.WriteFile(archivePath, tarGz(t, regular("traced.eml", content)), 0o600); err != nil {
		t.Fatal(err)
	}
	traceFile := filepath.Join(root, "trace")
	stdoutPath := filepath.Join(root, "stdout")
	stdout, err := os.Create(stdoutPath)
	if err != nil {
		t.Fatal(err)
	}
	defer stdout.Close()

	ctx, cancel := context.WithTimeout(context.Background(), processTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, stracePath, "-f", "-y", "-s", "256",
		"-e", "trace=fsync,fdatasync,rename,renameat,renameat2,write",
		"-o", traceFile,
		serverBinary, "import", "--data-dir", dataDir, "--source", importLabel, archivePath)
	cmd.Stdout = stdout
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the traced import: %v\n%s", err, stderr.String())
	}

	read, err := os.ReadFile(traceFile)
	if err != nil {
		t.Fatal(err)
	}
	calls := parseTrace(string(read))
	blob := blobPath(dataDir, contentHash(content))
	leaf := filepath.Dir(blob)
	assertTraceOrder(t, calls, []traceStep{
		tempFileSync(dataDir),
		{"rename to blobs/ab/cd/<hash>", func(c traceCall) bool { return isRename(c) && c.path == blob }, true},
		{"fsync of blobs/ab/cd", syncOf(leaf), true},
		{"fsync of blobs/ab", syncOf(filepath.Dir(leaf)), true},
		{"fsync of blobs", syncOf(filepath.Join(dataDir, "blobs")), true},
		{"fsync of the data dir", syncOf(dataDir), false},
		{"fsync of catalog.db-wal", syncOf(filepath.Join(dataDir, "catalog.db-wal")), false},
		{"write of the report to stdout", func(c traceCall) bool {
			return c.name == "write" && c.path == stdoutPath && strings.HasPrefix(c.data, "Imported:")
		}, true},
	})
	if report, err := os.ReadFile(stdoutPath); err != nil || string(report) != counts(1, 0, 0) {
		t.Errorf("stdout = %q, %v; want %q", report, err, counts(1, 0, 0))
	}
}
