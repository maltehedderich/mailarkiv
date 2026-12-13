package main

import (
	"bytes"
	"fmt"
	"slices"
	"syscall"
	"testing"
)

// importCrashSize is each entry's size, enough for capture to write it in
// more than one piece.
const importCrashSize = 256 << 10

// The import is killed at each capture step of its first entry. A normal
// rerun then leaves every entry archived once, with one history entry for
// the label, and a server start finds nothing amiss.
func TestImportCrashMatrix(t *testing.T) {
	tests := []struct {
		point string
		// leftover is the temp files the kill leaves for a server start to
		// remove. The import itself never removes another run's files.
		leftover int
		// duplicates is the entries the killed run had already committed.
		duplicates int
	}{
		{"before-temp-create", 0, 0},
		{"mid-temp-write", 1, 0},
		{"after-temp-fsync", 1, 0},
		{"after-rename", 0, 0},
		{"after-dir-fsync", 0, 0},
		{"before-commit", 0, 0},
		{"after-commit", 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.point, func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			createAdmin(t, dataDir)
			var mail [][]byte
			var entries []tarEntry
			var want []archiveImportRow
			for i := range 3 {
				head := fmt.Sprintf("From: sender@example.test\r\nSubject: Entry %d at %s\r\n\r\n", i+1, tt.point)
				content := append([]byte(head), bytes.Repeat([]byte("z"), importCrashSize-len(head))...)
				name := fmt.Sprintf("crash/%d.eml", i+1)
				mail = append(mail, content)
				entries = append(entries, regular(name, content))
				want = append(want, archiveImportRow{contentHash(content), importLabel, "crash.tar.gz", name})
			}
			path := writeArchiveFile(t, "crash.tar.gz", tarGz(t, entries...))

			killed := runImport(t, faultsBinary, tt.point+"=kill", "--data-dir", dataDir, "--source", importLabel, path)

			assertKilled(t, killed.state, killed.stderr)
			if killed.stdout != "" {
				t.Errorf("the killed import printed %q", killed.stdout)
			}

			importFileInto(t, dataDir, path).assertEnded(t, 0, counts(len(mail)-tt.duplicates, tt.duplicates, 0), wantChecking)

			assertStored(t, dataDir, mail...)
			messages, observations, imports := catalogCounts(t, dataDir)
			if messages != len(mail) || observations != len(mail) || !slices.Equal(imports, want) {
				t.Errorf("the catalog holds %d messages, %d history entries, and imports %v; want %d, %d, and %v",
					messages, observations, imports, len(mail), len(mail), want)
			}
			if left := tempFiles(t, dataDir); len(left) != tt.leftover {
				t.Errorf("tmp/ holds %v, want %d files", left, tt.leftover)
			}

			server := restart(t, dataDir)
			token := signInOverHTTP(t, server.baseURL, adminAddress)
			status := server.status(token)
			assertNoProblems(t, status)
			if status.Recovery.TempFilesRemoved != tt.leftover || status.Recovery.UnreferencedFound != 0 {
				t.Errorf("recovery = %+v, want %d temp files removed and nothing unreferenced", status.Recovery, tt.leftover)
			}
			assertNoTempFiles(t, dataDir)
			if code := server.stop(syscall.SIGTERM); code != 0 {
				t.Errorf("exit = %d, want 0:\n%s", code, server.stderr())
			}
		})
	}
}
