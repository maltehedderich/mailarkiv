package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/passwordkey"
	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
)

const keyInsideData = "The key must be outside the data directory.\n"

// keyMarker sits in invalid key files, so a log that quotes one is easy to
// find.
const keyMarker = "MARKER-KEY-7d2e"

// The second mailbox some tests collect, with its own marker password.
const (
	otherMailboxUser     = "ben@example.test"
	otherMailboxPassword = "MARKER-PW-9b3e"
)

// assertNoFile checks that nothing exists at path.
func assertNoFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s exists or can't be checked: %v", path, err)
	}
}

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

// listedSources reads GET /api/sources: its collection field, and each
// source by ID.
func (p *serverProcess) listedSources(token string) (collection string, sources map[int64]map[string]any) {
	p.t.Helper()
	response, body := p.request(http.MethodGet, "/api/sources", "", token)
	if response.StatusCode != http.StatusOK {
		p.t.Fatalf("GET /api/sources = %d %s, want 200", response.StatusCode, body)
	}
	var answer struct {
		Collection string           `json:"collection"`
		Sources    []map[string]any `json:"sources"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		p.t.Fatalf("the list isn't JSON: %q: %v", body, err)
	}
	sources = map[int64]map[string]any{}
	for _, source := range answer.Sources {
		id, ok := source["id"].(float64)
		if !ok {
			p.t.Fatalf("a source has no numeric id: %s", body)
		}
		sources[int64(id)] = source
	}
	return answer.Collection, sources
}

// assertPasswordUnreadable checks that source needs attention because its
// password can't be read, found between from and to.
func assertPasswordUnreadable(t *testing.T, source map[string]any, from, to time.Time) {
	t.Helper()
	if source["state"] != "needs_attention" || source["next_sync_at"] != nil {
		t.Errorf("source = %v, want needs_attention with no next sync", source)
	}
	failure, ok := source["failure"].(map[string]any)
	if !ok || failure["category"] != "password_unreadable" {
		t.Fatalf("failure = %v, want password_unreadable", source["failure"])
	}
	since, err := time.Parse(time.RFC3339Nano, fmt.Sprint(failure["since"]))
	if err != nil || since.Before(from.Truncate(time.Millisecond)) || since.After(to) {
		t.Errorf("since = %v, want a time from %v to %v", failure["since"], from, to)
	}
	for _, field := range []string{"failed_attempts", "last_at", "reply"} {
		if value, present := failure[field]; !present || value != nil {
			t.Errorf("failure %s = %v (present %t), want null", field, value, present)
		}
	}
}

// collectOnce starts the binary with the key, adds a source for each body,
// waits for each to sync, and stops it. It returns the IDs in order.
func collectOnce(t *testing.T, dataDir, keyPath, caFile string, bodies ...string) []int64 {
	t.Helper()
	server := startServerWith(t, serverOpts{dataDir: dataDir, keyFile: keyPath, caFile: caFile})
	_, token := attemptSignIn(server, adminAddress, accountPassword)
	var ids []int64
	for _, body := range bodies {
		id := server.addSource(token, body)
		server.waitForSuccessAfter(token, id, "")
		ids = append(ids, id)
	}
	stopServer(t, server)
	return ids
}

// encodedForms returns marker and the ways an encoder could have written it:
// lowercase and uppercase hex, and standard and URL-safe base64 at each of
// the three byte offsets a longer encoded value could hold it at.
func encodedForms(marker string) []string {
	hexForm := hex.EncodeToString([]byte(marker))
	forms := []string{marker, hexForm, strings.ToUpper(hexForm)}
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
		for offset := range 3 {
			encoded := encoding.EncodeToString(append(make([]byte, offset), marker...))
			// The first group of four holds bytes from before the marker,
			// and the last group bytes from after it.
			start := 0
			if offset > 0 {
				start = 4
			}
			forms = append(forms, encoded[start:len(encoded)-4])
		}
	}
	return forms
}

// copyTree copies every regular file under from to the same path under to.
func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Contract: key create writes a key only its owner can read, never inside
// the data directory, never over a file, and never into a missing directory.
func TestKeyCreate(t *testing.T) {
	t.Run("creates a key only its owner can read or write", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		path := filepath.Join(t.TempDir(), "key")

		res := runCLI(t, cliOpts{args: []string{"key", "create", "--data-dir", dataDir, path}})

		if res.code != 0 || res.stderr != "" {
			t.Fatalf("key create = %d, stderr %q, want 0 and nothing", res.code, res.stderr)
		}
		want := "Created the key at " + path + ". Back it up apart from the data directory. " +
			"Without it, every IMAP password must be saved again, and every Google mailbox connected again.\n"
		if res.stdout != want {
			t.Errorf("stdout = %q, want %q", res.stdout, want)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("key mode = %o, want 600", got)
		}
		if _, err := passwordkey.Load(path); err != nil {
			t.Errorf("the key doesn't load: %v", err)
		}
	})

	t.Run("refuses a path inside the data directory", func(t *testing.T) {
		dataDir := t.TempDir()
		path := filepath.Join(dataDir, "key")

		res := runCLI(t, cliOpts{args: []string{"key", "create", "--data-dir", dataDir, path}})

		if res.code != 1 || res.stdout != "" || res.stderr != keyInsideData {
			t.Errorf("key create = %d, stdout %q, stderr %q, want 1 and %q", res.code, res.stdout, res.stderr, keyInsideData)
		}
		assertNoFile(t, path)
	})

	t.Run("refuses a path through a symbolic link into the data directory", func(t *testing.T) {
		dataDir := t.TempDir()
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(dataDir, link); err != nil {
			t.Fatal(err)
		}

		res := runCLI(t, cliOpts{args: []string{"key", "create", "--data-dir", dataDir, filepath.Join(link, "key")}})

		if res.code != 1 || res.stdout != "" || res.stderr != keyInsideData {
			t.Errorf("key create = %d, stdout %q, stderr %q, want 1 and %q", res.code, res.stdout, res.stderr, keyInsideData)
		}
		assertNoFile(t, filepath.Join(dataDir, "key"))
	})

	t.Run("never replaces a file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "key")
		const existing = "an operator's file\n"
		if err := os.WriteFile(path, []byte(existing), 0o600); err != nil {
			t.Fatal(err)
		}

		res := runCLI(t, cliOpts{args: []string{"key", "create", "--data-dir", t.TempDir(), path}})

		want := "A file already exists at " + path + ". MailArkiv never replaces a key.\n"
		if res.code != 1 || res.stdout != "" || res.stderr != want {
			t.Errorf("key create = %d, stdout %q, stderr %q, want 1 and %q", res.code, res.stdout, res.stderr, want)
		}
		if content, err := os.ReadFile(path); err != nil || string(content) != existing {
			t.Errorf("the file holds %q, %v, want %q", content, err, existing)
		}
	})

	t.Run("doesn't create a missing parent directory", func(t *testing.T) {
		parent := filepath.Join(t.TempDir(), "missing")
		path := filepath.Join(parent, "key")

		res := runCLI(t, cliOpts{args: []string{"key", "create", "--data-dir", t.TempDir(), path}})

		const prefix = "The key couldn't be written: "
		cause, found := strings.CutPrefix(res.stderr, prefix)
		if res.code != 1 || res.stdout != "" || !found || strings.TrimSpace(cause) == "" {
			t.Errorf("key create = %d, stdout %q, stderr %q, want 1 and %q with a cause", res.code, res.stdout, res.stderr, prefix)
		}
		assertNoFile(t, parent)
	})

	t.Run("a missing path exits 2 with the usage text", func(t *testing.T) {
		res := runCLI(t, cliOpts{args: []string{"key", "create", "--data-dir", t.TempDir()}})

		if res.code != 2 || res.stdout != "" || !strings.Contains(res.stderr, "Usage:") {
			t.Errorf("key create = %d, stdout %q, stderr %q, want 2 and the usage text", res.code, res.stdout, res.stderr)
		}
	})

	t.Run("--stdout prints a loadable key and nothing on stderr", func(t *testing.T) {
		first := runCLI(t, cliOpts{args: []string{"key", "create", "--stdout"}})
		if first.code != 0 || first.stderr != "" {
			t.Fatalf("key create --stdout = %d, stderr %q, want 0 and nothing", first.code, first.stderr)
		}
		if len(first.stdout) != 62 || !strings.HasPrefix(first.stdout, "mailarkiv-key-v1:") || !strings.HasSuffix(first.stdout, "\n") {
			t.Fatalf("stdout holds %d bytes %q, want a 62-byte key line", len(first.stdout), first.stdout)
		}

		second := runCLI(t, cliOpts{args: []string{"key", "create", "--stdout"}})
		if second.code != 0 || second.stderr != "" {
			t.Fatalf("second key create --stdout = %d, stderr %q, want 0 and nothing", second.code, second.stderr)
		}
		if first.stdout == second.stdout {
			t.Error("two --stdout keys are the same")
		}

		path := filepath.Join(t.TempDir(), "mailarkiv.key")
		if err := os.WriteFile(path, []byte(first.stdout), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := passwordkey.Load(path); err != nil {
			t.Errorf("the printed key doesn't load: %v", err)
		}
	})

	t.Run("--stdout rejects --data-dir and path arguments", func(t *testing.T) {
		dataDir := t.TempDir()
		path := filepath.Join(t.TempDir(), "mailarkiv.key")
		tests := []struct {
			name string
			args []string
		}{
			{"with --data-dir", []string{"key", "create", "--stdout", "--data-dir", dataDir}},
			{"with empty --data-dir", []string{"key", "create", "--stdout", "--data-dir", ""}},
			{"with path", []string{"key", "create", "--stdout", path}},
			{"with --data-dir and path", []string{"key", "create", "--stdout", "--data-dir", dataDir, path}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				res := runCLI(t, cliOpts{args: tt.args})
				if res.code != 2 || res.stdout != "" || !strings.Contains(res.stderr, "Usage:") {
					t.Errorf("%v = %d, stdout %q, stderr %q, want 2 and the usage text", tt.args, res.code, res.stdout, res.stderr)
				}
				assertNoFile(t, path)
			})
		}
	})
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

			res := runCLI(t, cliOpts{args: []string{"serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0", "--key-file", path}})

			if res.code != 1 {
				t.Errorf("exit code = %d, want 1", res.code)
			}
			entry := startupFailure(t, res.stderr)
			if entry["msg"] != "startup failed" || entry["cause"] != "key" || entry["reason"] != tt.reason {
				t.Errorf("log entry = %v, want startup failed with cause key and reason %s", entry, tt.reason)
			}
			if tt.reason == "invalid" && entry["error"] != nil {
				t.Errorf("the entry for an invalid key has an error field: %v", entry["error"])
			}
			if tt.secret != "" && strings.Contains(res.stderr, tt.secret) {
				t.Errorf("the log quotes the key file:\n%s", res.stderr)
			}
			if after := dirEntries(t, dataDir); !slices.Equal(after, before) {
				t.Errorf("the data directory holds %q, want %q", after, before)
			}
		})
	}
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

				server := startServerWith(t, serverOpts{dataDir: dataDir, env: []string{keyFileEnv + "=" + keyPath}})
				_, token := attemptSignIn(server, adminAddress, accountPassword)

				collection, _ := server.listedSources(token)
				if collection != "available" {
					t.Errorf("collection = %q, want available", collection)
				}
				stopServer(t, server)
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

				res := runCLI(t, cliOpts{
					env:  []string{keyFileEnv + "=" + path},
					args: []string{"serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0"},
				})

				if res.code != 1 {
					t.Errorf("exit code = %d, want 1", res.code)
				}
				entry := startupFailure(t, res.stderr)
				if entry["msg"] != "startup failed" || entry["cause"] != "key" || entry["reason"] != tt.reason {
					t.Errorf("log entry = %v, want startup failed with cause key and reason %s", entry, tt.reason)
				}
				if tt.reason == "invalid" && entry["error"] != nil {
					t.Errorf("the entry for an invalid key has an error field: %v", entry["error"])
				}
				if tt.secret != "" && strings.Contains(res.stderr, tt.secret) {
					t.Errorf("the log quotes the key file:\n%s", res.stderr)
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

			server := startServerWith(t, serverOpts{
				dataDir: dataDir,
				keyFile: validPath,
				env:     []string{keyFileEnv + "=" + missingPath},
			})
			_, token := attemptSignIn(server, adminAddress, accountPassword)

			collection, _ := server.listedSources(token)
			if collection != "available" {
				t.Errorf("collection = %q, want available", collection)
			}
			stopServer(t, server)
		})

		t.Run("missing flag overrides valid env", func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			validPath := createKey(t, dataDir)
			missingPath := filepath.Join(t.TempDir(), "missing.key")

			res := runCLI(t, cliOpts{
				env:  []string{keyFileEnv + "=" + validPath},
				args: []string{"serve", "--data-dir", dataDir, "--listen", "127.0.0.1:0", "--key-file", missingPath},
			})
			if res.code != 1 {
				t.Errorf("exit code = %d, want 1", res.code)
			}
			entry := startupFailure(t, res.stderr)
			if entry["cause"] != "key" || entry["reason"] != "missing" {
				t.Errorf("log entry = %v, want cause key and reason missing", entry)
			}
		})

		t.Run("empty flag disables collection despite valid env", func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			createAdmin(t, dataDir)
			validPath := createKey(t, dataDir)

			server := startServerWith(t, serverOpts{
				dataDir: dataDir,
				args:    []string{"--key-file", ""},
				env:     []string{keyFileEnv + "=" + validPath},
			})
			_, token := attemptSignIn(server, adminAddress, accountPassword)

			collection, _ := server.listedSources(token)
			if collection != "no_key" {
				t.Errorf("collection = %q, want no_key", collection)
			}
			stopServer(t, server)
		})
	})

	t.Run("empty MAILARKIV_KEY_FILE behaves like unset", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		createAdmin(t, dataDir)

		server := startServerWith(t, serverOpts{dataDir: dataDir, env: []string{keyFileEnv + "="}})
		_, token := attemptSignIn(server, adminAddress, accountPassword)

		collection, _ := server.listedSources(token)
		if collection != "no_key" {
			t.Errorf("collection = %q, want no_key", collection)
		}
		stopServer(t, server)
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

// Without a key, collection is unavailable and the rest works. A source
// saved under an earlier start needs attention, and nothing signs in.
func TestNoKey(t *testing.T) {
	double, caFile := newProcessDouble(t)
	dataDir := filepath.Join(t.TempDir(), "data")
	keyPath := createKey(t, dataDir)
	createAdmin(t, dataDir)
	id := collectOnce(t, dataDir, keyPath, caFile, sourceRequest(t, double, "INBOX"))[0]
	logins := doubleLogins(double)

	started := time.Now()
	server := startServerWith(t, serverOpts{dataDir: dataDir, caFile: caFile})
	_, token := attemptSignIn(server, adminAddress, accountPassword)

	var unavailable int
	for _, entry := range logEntries(t, server.stderr()) {
		if entry["msg"] == "collection unavailable" {
			unavailable++
			if entry["level"] != "INFO" || entry["reason"] != "no key file given" {
				t.Errorf("log entry = %v, want INFO with reason no key file given", entry)
			}
		}
	}
	if unavailable != 1 {
		t.Errorf("the log has %d collection unavailable lines, want 1:\n%s", unavailable, server.stderr())
	}

	collection, sources := server.listedSources(token)
	if collection != "no_key" {
		t.Errorf("collection = %q, want no_key", collection)
	}
	source, ok := sources[id]
	if !ok {
		t.Fatalf("source %d isn't listed: %v", id, sources)
	}
	assertPasswordUnreadable(t, source, started, time.Now())

	response, body := server.request(http.MethodPost, "/api/sources", sourceRequestFor(t, double, "Again", "carla@example.test", "another", "INBOX"), token)
	if response.StatusCode != http.StatusConflict || body != `{"error":"no_key"}` {
		t.Errorf("POST /api/sources = %d %s, want 409 no_key", response.StatusCode, body)
	}

	content := []byte("From: carla@example.test\r\nSubject: Imported without a key\r\n\r\nStill works\r\n")
	importedID := server.importMail(token, content)
	response, original := server.request(http.MethodGet, "/api/messages/"+strconv.FormatInt(importedID, 10)+"/original", "", token)
	if response.StatusCode != http.StatusOK || original != string(content) {
		t.Errorf("the download = %d with %d bytes, want 200 with the imported %d bytes", response.StatusCode, len(original), len(content))
	}

	if got := doubleLogins(double); got != logins {
		t.Errorf("LOGIN count = %d, want %d", got, logins)
	}
}

// Started with another key, no stored password opens: each source needs
// attention, the log says so once per source, and nothing signs in.
func TestWrongKey(t *testing.T) {
	anna := newMailServer(t, mailboxUser, mailboxPassword)
	ben := newMailServer(t, otherMailboxUser, otherMailboxPassword)
	caFile := writeCAs(t, anna, ben)
	dataDir := filepath.Join(t.TempDir(), "data")
	keyPath := createKey(t, dataDir)
	createAdmin(t, dataDir)
	ids := collectOnce(t, dataDir, keyPath, caFile,
		sourceRequest(t, anna, "INBOX"),
		sourceRequestFor(t, ben, "Ben", otherMailboxUser, otherMailboxPassword, "INBOX"))
	before := map[*imaptest.Server]int{anna: doubleLogins(anna), ben: doubleLogins(ben)}

	started := time.Now()
	server := startServerWith(t, serverOpts{dataDir: dataDir, keyFile: createKey(t, dataDir), caFile: caFile})
	_, token := attemptSignIn(server, adminAddress, accountPassword)

	collection, sources := server.listedSources(token)
	if collection != "available" {
		t.Errorf("collection = %q, want available", collection)
	}
	checked := time.Now()
	for _, id := range ids {
		source, ok := sources[id]
		if !ok {
			t.Fatalf("source %d isn't listed: %v", id, sources)
		}
		assertPasswordUnreadable(t, source, started, checked)
	}

	logged := map[int64]int{}
	for _, entry := range logEntries(t, server.stderr()) {
		if entry["msg"] != "password unreadable" {
			continue
		}
		if entry["level"] != "WARN" || entry["category"] != "password_unreadable" {
			t.Errorf("log entry = %v, want WARN with category password_unreadable", entry)
		}
		id, _ := entry["source_id"].(float64)
		logged[int64(id)]++
	}
	if len(logged) != len(ids) || logged[ids[0]] != 1 || logged[ids[1]] != 1 {
		t.Errorf("password unreadable lines by source = %v, want one for each of %v", logged, ids)
	}

	for double, n := range before {
		if got := doubleLogins(double); got != n {
			t.Errorf("LOGIN count = %d, want %d", got, n)
		}
	}
}

// A copy of the data directory taken while the server runs, with the WAL and
// any temp files, holds no mailbox password in any form, and neither does
// the log. Started with another key, the server opens none of them.
func TestNoPasswordInDataDir(t *testing.T) {
	anna := newMailServer(t, mailboxUser, mailboxPassword)
	ben := newMailServer(t, otherMailboxUser, otherMailboxPassword)
	caFile := writeCAs(t, anna, ben)
	dataDir := filepath.Join(t.TempDir(), "data")
	keyPath := createKey(t, dataDir)
	createAdmin(t, dataDir)
	server := startServerWith(t, serverOpts{dataDir: dataDir, keyFile: keyPath, caFile: caFile})
	_, token := attemptSignIn(server, adminAddress, accountPassword)
	ids := []int64{
		server.addSource(token, sourceRequest(t, anna, "INBOX")),
		server.addSource(token, sourceRequestFor(t, ben, "Ben", otherMailboxUser, otherMailboxPassword, "INBOX")),
	}
	for _, id := range ids {
		server.waitForSuccessAfter(token, id, "")
	}

	copied := filepath.Join(t.TempDir(), "copy")
	copyTree(t, dataDir, copied)
	files := map[string][]byte{"the log": []byte(server.stderr())}
	var walFound bool
	err := filepath.WalkDir(copied, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		walFound = walFound || strings.HasSuffix(path, "-wal")
		files[path], err = os.ReadFile(path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !walFound {
		t.Errorf("the copy holds no WAL file, so it isn't the running server's: %v", files)
	}

	for _, password := range []string{mailboxPassword, otherMailboxPassword} {
		for _, form := range encodedForms(password) {
			for name, content := range files {
				if bytes.Contains(content, []byte(form)) {
					t.Errorf("%s holds %q, a form of the password %q", name, form, password)
				}
			}
		}
	}

	t.Run("another key opens no password", func(t *testing.T) {
		stopServer(t, server)
		started := time.Now()
		restarted := startServerWith(t, serverOpts{dataDir: dataDir, keyFile: createKey(t, dataDir), caFile: caFile})
		_, token := attemptSignIn(restarted, adminAddress, accountPassword)

		_, sources := restarted.listedSources(token)
		checked := time.Now()
		for _, id := range ids {
			source, ok := sources[id]
			if !ok {
				t.Fatalf("source %d isn't listed: %v", id, sources)
			}
			assertPasswordUnreadable(t, source, started, checked)
		}
	})
}
