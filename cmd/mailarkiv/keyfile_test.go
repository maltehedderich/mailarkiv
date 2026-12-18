package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/passwordkey"
)

// keyMarker sits in invalid key files, so a log that quotes one is easy to
// find.
const keyMarker = "MARKER-KEY-7d2e"

// keyLine is a key line holding raw as its key bytes, whatever their number.
func keyLine(raw []byte) string {
	return "mailarkiv-key-v1:" + base64.StdEncoding.EncodeToString(raw) + "\n"
}

// dirEntries lists the names in dir.
func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// writeKeyFile writes content to a new file outside any data directory.
func writeKeyFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Contract: serve refuses a misplaced, missing, unreadable, or invalid key
// before it takes the lock, with cause key and the reason, and the log never
// quotes the file.
func TestServeKeyRefusals(t *testing.T) {
	thirtyOne := []byte(keyMarker + "-0123456789abcdef")[:31]
	tests := []struct {
		name string
		// key makes the key file and returns its path. The data directory
		// doesn't exist yet, unless key makes it.
		key    func(t *testing.T, dataDir string) string
		reason string
		// secret is part of the file that must not reach the log.
		secret string
	}{
		{
			name: "a key in the data directory",
			key: func(t *testing.T, dataDir string) string {
				if err := os.Mkdir(dataDir, 0o700); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(dataDir, "key")
				if err := passwordkey.Create(path); err != nil {
					t.Fatal(err)
				}
				return path
			},
			reason: "inside_data_dir",
		},
		{
			name:   "no file",
			key:    func(t *testing.T, _ string) string { return filepath.Join(t.TempDir(), "key") },
			reason: "missing",
		},
		{
			name: "a directory at the path",
			key: func(t *testing.T, _ string) string {
				path := filepath.Join(t.TempDir(), "key")
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				return path
			},
			reason: "unreadable",
		},
		{
			name:   "1,025 bytes",
			key:    func(t *testing.T, _ string) string { return writeKeyFile(t, strings.Repeat(keyMarker, 69)[:1025]) },
			reason: "invalid",
			secret: keyMarker,
		},
		{
			name: "a wrong prefix",
			key: func(t *testing.T, _ string) string {
				return writeKeyFile(t, keyMarker+":"+base64.StdEncoding.EncodeToString(make([]byte, 32))+"\n")
			},
			reason: "invalid",
			secret: keyMarker,
		},
		{
			name:   "31 key bytes",
			key:    func(t *testing.T, _ string) string { return writeKeyFile(t, keyLine(thirtyOne)) },
			reason: "invalid",
			secret: base64.StdEncoding.EncodeToString(thirtyOne),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			path := tt.key(t, dataDir)
			var before []string
			if _, err := os.Stat(dataDir); err == nil {
				before = dirEntries(t, dataDir)
			}

			code, stderr := runToExit(t, "serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0", "--key-file", path)

			if code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}
			entry := startupFailure(t, stderr)
			if entry["msg"] != "startup failed" || entry["cause"] != "key" || entry["reason"] != tt.reason {
				t.Errorf("log entry = %v, want startup failed with cause key and reason %s", entry, tt.reason)
			}
			if tt.reason == "invalid" && entry["error"] != nil {
				t.Errorf("the entry for an invalid key has an error field: %v", entry["error"])
			}
			if tt.secret != "" && strings.Contains(stderr, tt.secret) {
				t.Errorf("the log quotes the key file:\n%s", stderr)
			}
			if after := dirEntries(t, dataDir); !slices.Equal(after, before) {
				t.Errorf("the data directory holds %q, want %q", after, before)
			}
		})
	}
}

// runToExitWithEnv runs the binary with extra environment variables until it
// exits by itself.
func runToExitWithEnv(t *testing.T, env []string, args ...string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), processTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, serverBinary, args...)
	cmd.Env = append(os.Environ(), env...)
	var output bytes.Buffer
	cmd.Stderr = &output

	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("mailarkiv %v didn't exit within %s:\n%s", args, processTimeout, output.String())
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("mailarkiv %v: %v", args, err)
	}
	return cmd.ProcessState.ExitCode(), output.String()
}

// startWithEnv runs serve with args and extra environment variables.
func startWithEnv(t *testing.T, env []string, args ...string) *serverProcess {
	t.Helper()
	cmd := exec.Command(serverBinary, args...)
	cmd.Env = append(os.Environ(), env...)
	return startProcess(t, cmd)
}

// Contract: serve reads MAILARKIV_KEY_FILE when --key-file isn't given, with
// the same validation and fail-fast rules, and --key-file overrides it.
func TestServeKeyFileEnv(t *testing.T) {
	t.Run("loads a valid key file with LF, no newline, or CRLF", func(t *testing.T) {
		generated, err := passwordkey.Generate()
		if err != nil {
			t.Fatal(err)
		}
		bare := strings.TrimSuffix(generated, "\n")

		for _, tt := range []struct {
			name    string
			content string
		}{
			{"LF", generated},
			{"no final newline", bare},
			{"CRLF", bare + "\r\n"},
		} {
			t.Run(tt.name, func(t *testing.T) {
				dataDir := filepath.Join(t.TempDir(), "data")
				createAdmin(t, dataDir)
				keyPath := writeKeyFile(t, tt.content)

				server := startWithEnv(t, []string{keyFileEnv + "=" + keyPath},
					"serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0")
				_, token := attemptSignIn(server, adminAddress, accountPassword)

				collection, _ := server.listedSources(token)
				if collection != "available" {
					t.Errorf("collection = %q, want available", collection)
				}
				if code := server.stop(syscall.SIGTERM); code != 0 {
					t.Fatalf("exit code = %d, want 0:\n%s", code, server.stderr())
				}
				for _, entry := range logEntries(t, server.stderr()) {
					if entry["msg"] == "collection unavailable" {
						t.Errorf("unexpected log entry: %v", entry)
					}
				}
			})
		}
	})

	t.Run("refuses bad key files via MAILARKIV_KEY_FILE", func(t *testing.T) {
		tests := []struct {
			name   string
			key    func(t *testing.T, dataDir string) string
			reason string
			secret string
		}{
			{
				name: "inside data dir",
				key: func(t *testing.T, dataDir string) string {
					if err := os.Mkdir(dataDir, 0o700); err != nil {
						t.Fatal(err)
					}
					path := filepath.Join(dataDir, "key")
					if err := passwordkey.Create(path); err != nil {
						t.Fatal(err)
					}
					return path
				},
				reason: "inside_data_dir",
			},
			{
				name:   "missing",
				key:    func(t *testing.T, _ string) string { return filepath.Join(t.TempDir(), "missing.key") },
				reason: "missing",
			},
			{
				name: "unreadable directory",
				key: func(t *testing.T, _ string) string {
					path := filepath.Join(t.TempDir(), "dir")
					if err := os.Mkdir(path, 0o700); err != nil {
						t.Fatal(err)
					}
					return path
				},
				reason: "unreadable",
			},
			{
				name: "invalid",
				key: func(t *testing.T, _ string) string {
					return writeKeyFile(t, keyMarker+":"+base64.StdEncoding.EncodeToString(make([]byte, 32))+"\n")
				},
				reason: "invalid",
				secret: keyMarker,
			},
			{
				name: "raw key value instead of path",
				key: func(t *testing.T, _ string) string {
					return "mailarkiv-key-v1:" + keyMarker + "AAAAAAAAAAAAAAAAAAAAAAAAAAA="
				},
				reason: "missing",
				secret: keyMarker,
			},
			{
				name: "overlong secret value instead of path",
				key: func(t *testing.T, _ string) string {
					return strings.Repeat(keyMarker, 20)
				},
				reason: "unreadable",
				secret: keyMarker,
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				dataDir := filepath.Join(t.TempDir(), "data")
				path := tt.key(t, dataDir)
				var before []string
				if _, err := os.Stat(dataDir); err == nil {
					before = dirEntries(t, dataDir)
				}

				code, stderr := runToExitWithEnv(t, []string{keyFileEnv + "=" + path},
					"serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0")

				if code != 1 {
					t.Errorf("exit code = %d, want 1", code)
				}
				entry := startupFailure(t, stderr)
				if entry["msg"] != "startup failed" || entry["cause"] != "key" || entry["reason"] != tt.reason {
					t.Errorf("log entry = %v, want startup failed with cause key and reason %s", entry, tt.reason)
				}
				if tt.reason == "invalid" && entry["error"] != nil {
					t.Errorf("the entry for an invalid key has an error field: %v", entry["error"])
				}
				if tt.secret != "" && strings.Contains(stderr, tt.secret) {
					t.Errorf("the log quotes the key file:\n%s", stderr)
				}
				if after := dirEntries(t, dataDir); !slices.Equal(after, before) {
					t.Errorf("the data directory holds %q, want %q", after, before)
				}
			})
		}
	})

	t.Run("--key-file overrides MAILARKIV_KEY_FILE", func(t *testing.T) {
		t.Run("valid flag overrides missing env", func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			createAdmin(t, dataDir)
			validPath := createKey(t, dataDir)
			missingPath := filepath.Join(t.TempDir(), "missing.key")

			server := startWithEnv(t, []string{keyFileEnv + "=" + missingPath},
				"serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0", "--key-file", validPath)
			_, token := attemptSignIn(server, adminAddress, accountPassword)

			collection, _ := server.listedSources(token)
			if collection != "available" {
				t.Errorf("collection = %q, want available", collection)
			}
			if code := server.stop(syscall.SIGTERM); code != 0 {
				t.Fatalf("exit code = %d, want 0:\n%s", code, server.stderr())
			}
		})

		t.Run("missing flag overrides valid env", func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			validPath := createKey(t, dataDir)
			missingPath := filepath.Join(t.TempDir(), "missing.key")

			code, stderr := runToExitWithEnv(t, []string{keyFileEnv + "=" + validPath},
				"serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0", "--key-file", missingPath)
			if code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}
			entry := startupFailure(t, stderr)
			if entry["cause"] != "key" || entry["reason"] != "missing" {
				t.Errorf("log entry = %v, want cause key and reason missing", entry)
			}
		})

		t.Run("empty flag disables collection despite valid env", func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			createAdmin(t, dataDir)
			validPath := createKey(t, dataDir)

			server := startWithEnv(t, []string{keyFileEnv + "=" + validPath},
				"serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0", "--key-file", "")
			_, token := attemptSignIn(server, adminAddress, accountPassword)

			collection, _ := server.listedSources(token)
			if collection != "no_key" {
				t.Errorf("collection = %q, want no_key", collection)
			}
			if code := server.stop(syscall.SIGTERM); code != 0 {
				t.Fatalf("exit code = %d, want 0:\n%s", code, server.stderr())
			}
		})
	})

	t.Run("empty MAILARKIV_KEY_FILE behaves like unset", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		createAdmin(t, dataDir)

		server := startWithEnv(t, []string{keyFileEnv + "="},
			"serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0")
		_, token := attemptSignIn(server, adminAddress, accountPassword)

		collection, _ := server.listedSources(token)
		if collection != "no_key" {
			t.Errorf("collection = %q, want no_key", collection)
		}
		if code := server.stop(syscall.SIGTERM); code != 0 {
			t.Fatalf("exit code = %d, want 0:\n%s", code, server.stderr())
		}
		var found bool
		for _, entry := range logEntries(t, server.stderr()) {
			if entry["msg"] == "collection unavailable" && entry["reason"] == "no key file given" {
				found = true
			}
		}
		if !found {
			t.Errorf("expected collection unavailable log entry:\n%s", server.stderr())
		}
	})
}
