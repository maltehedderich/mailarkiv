package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/identity"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// restoreInto restores backup into target.
func restoreInto(ctx context.Context, target string, backup []byte) (RestoreResult, error) {
	return Restore(ctx, RestoreOptions{DataDir: target, Input: bytes.NewReader(backup), Now: time.Now, Progress: func(RestoreProgress) {}})
}

// target names a directory that doesn't exist yet, in one that does.
func target(t *testing.T) string {
	return filepath.Join(t.TempDir(), "restored")
}

// sampleBackup is a backup of three messages, one of them seen twice.
func sampleBackup(t *testing.T) (*fixture, []byte) {
	t.Helper()
	f := newFixture(t)
	f.store(t, mail(1))
	f.store(t, mail(2))
	f.store(t, mail(3))
	f.store(t, mail(2))
	backup, _ := backupOf(t, f.dataDir)
	return f, backup
}

// files names every path under dir with its permissions.
func files(t *testing.T, dir string) map[string]fs.FileMode {
	t.Helper()
	found := map[string]fs.FileMode{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		found[filepath.ToSlash(relative)] = info.Mode()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func openRestored(t *testing.T, dir string) *sql.DB {
	t.Helper()
	db, _, err := sqlitedb.OpenReadOnly(context.Background(), filepath.Join(dir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestRestoreRoundTrip(t *testing.T) {
	f, backup := sampleBackup(t)
	dir := target(t)

	result, err := restoreInto(context.Background(), dir, backup)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}

	restored := openRestored(t, dir)
	for _, table := range []string{"account", "message", "source_observation", "sqlite_sequence"} {
		if got, want := rows(t, restored, table), rows(t, f.db.Reader, table); !slices.Equal(got, want) || len(want) == 0 {
			t.Errorf("the restored %s holds %v, want %v", table, got, want)
		}
	}
	var wantBytes int64
	for _, content := range [][]byte{mail(1), mail(2), mail(3)} {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(blobName(content))))
		if err != nil || !bytes.Equal(got, content) {
			t.Errorf("the restored original %s is %d bytes, %v; want the original's %d", testutil.SHA256Hex(content), len(got), err, len(content))
		}
		wantBytes += int64(len(content))
	}

	modes := files(t, dir)
	var names []string
	for name, mode := range modes {
		names = append(names, name)
		want := fs.FileMode(0o600)
		if mode.IsDir() {
			want = fs.ModeDir | 0o700
		}
		if mode != want {
			t.Errorf("%s has mode %s, want %s", name, mode, want)
		}
	}
	slices.Sort(names)
	want := []string{".", "blobs", "catalog.db"}
	for _, content := range [][]byte{mail(1), mail(2), mail(3)} {
		name := blobName(content)
		want = append(want, name[:8], name[:11], name)
	}
	slices.Sort(want)
	want = slices.Compact(want)
	if !slices.Equal(names, want) {
		t.Errorf("the restored directory holds %v, want %v", names, want)
	}

	info, err := os.Stat(filepath.Join(dir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	wantBytes += info.Size()
	if result.MessagesInCatalog != 3 || result.OriginalsRestored != 3 || result.OriginalsOmitted != 0 || result.BytesWritten != wantBytes {
		t.Errorf("result = %+v, want 3 messages, 3 originals, and %d bytes", result, wantBytes)
	}
}

// A restore must not let someone back in whom the operator had shut out before
// the backup.
func TestRestoreKeepsADisabledAccountDisabled(t *testing.T) {
	const address, password = "leaver@example.test", "correct horse battery"
	ctx := context.Background()
	f := newFixture(t)
	accounts := identity.New(f.db, time.Now)
	if err := accounts.SeedTestAccount(ctx, address, password); err != nil {
		t.Fatal(err)
	}
	if err := accounts.Disable(ctx, address); err != nil {
		t.Fatal(err)
	}
	backup, _ := backupOf(t, f.dataDir)
	dir := target(t)
	if _, err := restoreInto(ctx, dir, backup); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	db, err := sqlitedb.Open(filepath.Join(dir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restored := identity.New(db, time.Now)
	if _, err := restored.SignIn(ctx, address, password); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Errorf("SignIn after the restore = %v, want ErrInvalidCredentials", err)
	}
	// Enable refuses an account that isn't disabled, so this shows that the
	// mark, and not a lost password, kept the sign-in out.
	if err := restored.Enable(ctx, address); err != nil {
		t.Fatalf("Enable after the restore = %v", err)
	}
	if _, err := restored.SignIn(ctx, address, password); err != nil {
		t.Errorf("SignIn after Enable = %v, want success", err)
	}
}

// After a restore, the provider opens the account it opened before, also one
// that has no password to fall back on.
func TestRestoreKeepsALinkAndAnAccountWithoutAPassword(t *testing.T) {
	const address = "new@example.test"
	who := identity.ProviderIdentity{Issuer: "https://provider.example.test", Subject: "1"}
	ctx := context.Background()
	f := newFixture(t)
	accounts := identity.New(f.db, time.Now)
	if err := accounts.CreateAccountWithoutPassword(ctx, address); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.LinkAndSignIn(ctx, who, address); err != nil {
		t.Fatal(err)
	}
	backup, _ := backupOf(t, f.dataDir)
	dir := target(t)
	if _, err := restoreInto(ctx, dir, backup); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	db, err := sqlitedb.Open(filepath.Join(dir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restored := identity.New(db, time.Now)
	if _, err := restored.SignIn(ctx, address, "correct horse battery"); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Errorf("SignIn after the restore = %v, want ErrInvalidCredentials", err)
	}
	token, err := restored.SignInLinked(ctx, who)
	if err != nil {
		t.Fatalf("SignInLinked after the restore = %v", err)
	}
	session, err := restored.LookupSession(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if session.Account.Email != address {
		t.Errorf("the link opens %q, want %q", session.Account.Email, address)
	}
}

// Who opened what before the backup stays known after the restore, and so does
// that recording was on, which the account commands ask before a server starts.
func TestRestoreKeepsTheAccessLog(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	records := accesslog.New(f.db, time.Now)
	if err := records.SetRecording(ctx, true); err != nil {
		t.Fatal(err)
	}
	opened := accesslog.Request{AccountID: f.accountID, Action: accesslog.MessageOpen, MessageID: 7}
	if _, err := records.Begin(ctx, opened); err != nil {
		t.Fatal(err)
	}
	want, err := records.List(ctx, accesslog.Filter{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	backup, _ := backupOf(t, f.dataDir)
	dir := target(t)
	if _, err := restoreInto(ctx, dir, backup); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	db, err := sqlitedb.Open(filepath.Join(dir, "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restored := accesslog.New(db, time.Now)
	if got, err := restored.List(ctx, accesslog.Filter{}, 1); err != nil || got.Total != 2 || !reflect.DeepEqual(got, want) {
		t.Errorf("the restored access log = %+v, %v, want %+v", got, err, want)
	}
	if _, err := restored.Begin(ctx, opened); err != nil {
		t.Errorf("Begin after the restore = %v, want recording to be on", err)
	}
}

func TestRestoreIntoAnEmptyDirectory(t *testing.T) {
	_, backup := sampleBackup(t)
	dir := filepath.Join(t.TempDir(), "empty")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreInto(context.Background(), dir, backup); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("the directory has mode %s, want 0700", info.Mode())
	}
}

// A trailing slash changes neither where the target's parent is nor whether
// the target is a symbolic link.
func TestRestoreTargetWithATrailingSlash(t *testing.T) {
	_, backup := sampleBackup(t)
	fresh := target(t) + "/"
	if _, err := CheckRestoreTarget(fresh); err != nil {
		t.Errorf("CheckRestoreTarget = %v for a new directory", err)
	}
	if _, err := restoreInto(context.Background(), fresh, backup); err != nil {
		t.Errorf("Restore = %v for a new directory", err)
	}

	link := target(t)
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreInto(context.Background(), link+"/", backup); !errors.Is(err, ErrTargetSymlink) {
		t.Errorf("Restore = %v for a symbolic link, want ErrTargetSymlink", err)
	}
}

// tarOf writes one regular file per name and body.
func tarOf(t *testing.T, named ...string) []byte {
	t.Helper()
	var entries []entry
	for i := 0; i+1 < len(named); i += 2 {
		entries = append(entries, entry{&tar.Header{Name: named[i], Typeflag: tar.TypeReg}, []byte(named[i+1])})
	}
	archive, _ := writeEntries(t, entries)
	return archive
}

func gzipped(t *testing.T, content []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	writer := gzip.NewWriter(&out)
	if _, err := writer.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// A refused restore changes nothing: the target stays as it was, and no
// marker is written.
func TestRestorePreflightRefusals(t *testing.T) {
	_, backup := sampleBackup(t)
	headerOf := func(json string) []byte {
		return tarOf(t, "backup-header.json", json, "catalog.db", "not reached")
	}
	for _, tt := range []struct {
		name    string
		prepare func(t *testing.T, target string)
		input   []byte
		want    error
	}{
		{"the target is a file", func(t *testing.T, target string) {
			if err := os.WriteFile(target, []byte("file"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, backup, ErrTargetNotDir},
		{"the target is a symlink to an empty directory", func(t *testing.T, target string) {
			empty := filepath.Join(filepath.Dir(target), "elsewhere")
			if err := os.Mkdir(empty, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(empty, target); err != nil {
				t.Fatal(err)
			}
		}, backup, ErrTargetSymlink},
		{"the target holds a file", func(t *testing.T, target string) {
			if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(target, "notes.txt"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}, backup, ErrTargetNotEmpty},
		{"the target holds an unfinished restore", func(t *testing.T, target string) {
			if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(target, archive.RestoreInProgressFile), []byte("unfinished"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, backup, archive.ErrRestoreInProgress},
		{"the target's parent is missing", func(t *testing.T, target string) {}, backup, ErrTargetParentMissing},
		{"gzip", nil, gzipped(t, backup), ErrNotBackup},
		{"zstd", nil, append([]byte{0x28, 0xb5, 0x2f, 0xfd}, bytes.Repeat([]byte{0}, 2048)...), ErrNotBackup},
		{"nothing", nil, nil, ErrNotBackup},
		{"text", nil, []byte("From: a@example.test\r\n\r\nNot a backup.\r\n"), ErrNotBackup},
		{"a tar without the header first", nil, tarOf(t, "catalog.db", "x", "backup-header.json", `{"format":"mailarkiv-backup","format_version":1}`), ErrNotBackup},
		{"another format", nil, headerOf(`{"format":"other-backup","format_version":1}`), ErrNotBackup},
		{"format version 0", nil, headerOf(`{"format":"mailarkiv-backup","format_version":0}`), ErrNotBackup},
		{"format version 2", nil, headerOf(`{"format":"mailarkiv-backup","format_version":2}`), ErrNewerFormat},
		{"a header that is too large", nil, headerOf(`{"format":"mailarkiv-backup","format_version":1,"padding":"` + strings.Repeat("x", 70_000) + `"}`), ErrNotBackup},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := target(t)
			if strings.Contains(tt.name, "parent is missing") {
				dir = filepath.Join(t.TempDir(), "missing", "restored")
			}
			if tt.prepare != nil {
				tt.prepare(t, dir)
			}
			parent := filepath.Dir(dir)
			var before map[string]fs.FileMode
			if _, err := os.Stat(parent); err == nil {
				before = files(t, parent)
			}

			_, err := restoreInto(context.Background(), dir, tt.input)

			if !errors.Is(err, tt.want) {
				t.Errorf("Restore = %v, want %v", err, tt.want)
			}
			if before != nil {
				if after := files(t, parent); !maps.Equal(after, before) {
					t.Errorf("the refusal changed the target:\nbefore %v\nafter  %v", before, after)
				}
			} else if _, err := os.Stat(parent); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the refusal created the missing parent: %v", err)
			}
		})
	}
	if !strings.Contains(archive.ErrRestoreInProgress.Error(), "unfinished restore") {
		t.Errorf("the refusal %q doesn't name the unfinished restore", archive.ErrRestoreInProgress)
	}
}

// writeEntries writes entries as a tar archive and returns it with the offset
// of each entry's first header block.
func writeEntries(t *testing.T, entries []entry) ([]byte, []int) {
	t.Helper()
	var out bytes.Buffer
	writer := tar.NewWriter(&out)
	var offsets []int
	for _, e := range entries {
		if err := writer.Flush(); err != nil {
			t.Fatal(err)
		}
		offsets = append(offsets, out.Len())
		header := *e.header
		header.Format = tar.FormatPAX
		if header.Mode == 0 {
			header.Mode = 0o600
		}
		if header.ModTime.IsZero() {
			header.ModTime = time.Unix(1_800_000_000, 0)
		}
		if header.Typeflag == tar.TypeReg {
			header.Size = int64(len(e.body))
		}
		if err := writer.WriteHeader(&header); err != nil {
			t.Fatalf("write %q: %v", header.Name, err)
		}
		if _, err := writer.Write(e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes(), offsets
}

// reseal recomputes the completion record's checksums and original count from
// entries, so a change to the entries breaks no other check. It keeps the
// message count and the omitted counts.
func reseal(t *testing.T, entries []entry) []entry {
	t.Helper()
	sealed := completionOf(t, entries)
	digest := newOriginalsDigest()
	sealed.OriginalsIncluded = 0
	for _, e := range entries {
		kind, hash := parseEntryName(e.header.Name)
		switch {
		case e.header.Name == "backup-header.json":
			sealed.HeaderSHA256 = sha256Hex(e.body)
		case kind == blobEntry:
			digest.add(hash, int64(len(e.body)))
			sealed.OriginalsIncluded++
		case kind == catalogEntry:
			sealed.CatalogSHA256 = sha256Hex(e.body)
			sealed.CatalogSize = int64(len(e.body))
		}
	}
	sealed.OriginalsDigest = digest.sum()
	return withCompletion(t, entries, func(*completion) {}, sealed)
}

// withCompletion replaces the completion record with sealed after change.
func withCompletion(t *testing.T, entries []entry, change func(*completion), sealed ...completion) []entry {
	t.Helper()
	record := completionOf(t, entries)
	if len(sealed) > 0 {
		record = sealed[0]
	}
	change(&record)
	encoded, err := encodeRecord(record)
	if err != nil {
		t.Fatal(err)
	}
	changed := slices.Clone(entries)
	changed[len(changed)-1] = entry{changed[len(changed)-1].header, encoded}
	return changed
}

// flip changes one byte of body in the middle.
func flip(body []byte) []byte {
	changed := bytes.Clone(body)
	changed[len(changed)/2] ^= 0x20
	return changed
}

// damageCases are backups that go wrong only once restore has started to
// write: each must fail and leave the marker.
func damageCases(t *testing.T, backup []byte) map[string][]byte {
	t.Helper()
	entries := readEntries(t, backup)
	whole, offsets := writeEntries(t, entries)
	if !bytes.Equal(whole, backup) {
		t.Fatal("rewriting the backup's entries gives other bytes, so the cases would test the rewrite")
	}
	// Entries 1 to 3 are blobs, 4 is the catalog, and 5 the completion record.
	if names := entryNames(entries); len(names) != 6 || names[4] != "catalog.db" {
		t.Fatalf("the sample backup holds %v, want three blobs", names)
	}
	rebuilt := func(entries []entry) []byte {
		out, _ := writeEntries(t, entries)
		return out
	}
	changed := func(i int, body []byte) []entry {
		out := slices.Clone(entries)
		out[i] = entry{out[i].header, body}
		return out
	}
	without := func(i int) []entry { return slices.Delete(slices.Clone(entries), i, i+1) }
	inserted := func(i int, e entry) []entry { return slices.Insert(slices.Clone(entries), i, e) }
	// A name no other entry has, so only the type is wrong.
	unused := blobName(mail(98))
	special := func(typeflag byte, linkname string) entry {
		return entry{&tar.Header{Name: unused, Typeflag: typeflag, Linkname: linkname}, nil}
	}
	completionEnd := offsets[5] + 512 + len(entries[5].body)
	if len(entries[5].body)%512 == 0 {
		t.Fatal("the completion record fills its last block, so no cut falls in its padding")
	}
	extra := mail(99)
	withExtra := inserted(1, entry{&tar.Header{Name: blobName(extra), Typeflag: tar.TypeReg}, extra})
	slices.SortFunc(withExtra[1:5], func(a, b entry) int { return strings.Compare(a.header.Name, b.header.Name) })
	reordered := slices.Clone(entries)
	reordered[1], reordered[2] = reordered[2], reordered[1]
	blobAfterCatalog := []entry{entries[0], entries[1], entries[2], entries[4], entries[3], entries[5]}
	header := bytes.Replace(entries[0].body, []byte(`"format_version": 1`), []byte(`"format_version": 1, "note": "x"`), 1)

	return map[string][]byte{
		"cut inside a blob":                   backup[:offsets[2]+512+10],
		"cut inside a header block":           backup[:offsets[4]+100],
		"cut before the catalog":              backup[:offsets[4]],
		"cut before the completion record":    backup[:offsets[5]],
		"cut inside the completion's padding": backup[:completionEnd+1],
		"a changed byte in a blob":            rebuilt(changed(2, flip(entries[2].body))),
		"a changed byte in the catalog":       rebuilt(changed(4, flip(entries[4].body))),
		"a catalog that isn't one, resealed":  rebuilt(reseal(t, changed(4, append([]byte("x"), entries[4].body[1:]...)))),
		"a changed header":                    rebuilt(changed(0, header)),
		"a dropped blob":                      rebuilt(without(2)),
		"a dropped blob, resealed":            rebuilt(reseal(t, without(2))),
		"a duplicated blob":                   rebuilt(reseal(t, inserted(2, entries[2]))),
		"reordered blobs, resealed":           rebuilt(reseal(t, reordered)),
		"an extra blob, resealed":             rebuilt(reseal(t, withExtra)),
		"a blob after the catalog":            rebuilt(blobAfterCatalog),
		"an entry after the completion":       rebuilt(append(slices.Clone(entries), entries[1])),
		"a second completion record":          rebuilt(append(slices.Clone(entries), entries[5])),
		"a symlink":                           rebuilt(inserted(2, special(tar.TypeSymlink, "/etc/passwd"))),
		"a hard link":                         rebuilt(inserted(2, special(tar.TypeLink, entries[1].header.Name))),
		"a directory":                         rebuilt(inserted(1, entry{&tar.Header{Name: "blobs/", Typeflag: tar.TypeDir, Mode: 0o700}, nil})),
		"a character device":                  rebuilt(inserted(2, special(tar.TypeChar, ""))),
		"a block device":                      rebuilt(inserted(2, special(tar.TypeBlock, ""))),
		"a FIFO":                              rebuilt(inserted(2, special(tar.TypeFifo, ""))),
		"a path out of the directory":         rebuilt(inserted(2, entry{&tar.Header{Name: "../escape", Typeflag: tar.TypeReg}, []byte("escape")})),
		"an absolute path":                    rebuilt(inserted(2, entry{&tar.Header{Name: "/tmp/escape", Typeflag: tar.TypeReg}, []byte("escape")})),
		"counts the catalog doesn't match":    rebuilt(withCompletion(t, entries, func(c *completion) { c.MessagesInCatalog++; c.OriginalsOmitted++; c.OmittedByReason.Missing++ })),
		"counts that don't add up":            rebuilt(withCompletion(t, entries, func(c *completion) { c.MessagesInCatalog++ })),
		"a wrong original count":              rebuilt(withCompletion(t, entries, func(c *completion) { c.OriginalsIncluded-- })),
		"a wrong omitted count":               rebuilt(withCompletion(t, entries, func(c *completion) { c.OmittedByReason.Damaged++ })),
		"a wrong catalog checksum":            rebuilt(withCompletion(t, entries, func(c *completion) { c.CatalogSHA256 = strings.Repeat("0", 64) })),
		"a wrong catalog size":                rebuilt(withCompletion(t, entries, func(c *completion) { c.CatalogSize++ })),
		"a wrong originals digest":            rebuilt(withCompletion(t, entries, func(c *completion) { c.OriginalsDigest = strings.Repeat("0", 64) })),
		"an unknown completion field":         rebuilt(changed(5, bytes.Replace(entries[5].body, []byte(`"format": `), []byte(`"extra": 1, "format": `), 1))),
		"a completion with trailing text":     rebuilt(changed(5, append(bytes.Clone(entries[5].body), []byte("{}\n")...))),
	}
}

func TestRestoreRefusesADamagedBackup(t *testing.T) {
	_, backup := sampleBackup(t)
	for name, damaged := range damageCases(t, backup) {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, "restored")

			_, err := restoreInto(context.Background(), dir, damaged)

			t.Log(err)
			if !errors.Is(err, ErrDamaged) {
				t.Errorf("Restore = %v, want ErrDamaged", err)
			}
			if _, err := os.Stat(filepath.Join(dir, archive.RestoreInProgressFile)); err != nil {
				t.Errorf("the marker is gone after a failed restore: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(parent, "escape")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the restore wrote outside its directory: %v", err)
			}
			if err != nil && (strings.Contains(err.Error(), "blobs/") || strings.Contains(err.Error(), "escape") || strings.Contains(err.Error(), "passwd")) {
				t.Errorf("the error %q names an entry", err)
			}
		})
	}
}

// An input that fails or stalls says nothing about the backup, so restore
// ends with the input's error or the cancellation. It has created the
// directory and its marker only if it got past the header.
func TestRestoreWhenItsInputStops(t *testing.T) {
	_, backup := sampleBackup(t)
	for _, tt := range []struct {
		name    string
		offset  int
		started bool
	}{
		{"in the header", 100, false},
		// The header and its block take the first 1,024 bytes.
		{"in an original", 1024 + 512 + 10, true},
	} {
		assertStops := func(t *testing.T, ctx context.Context, rest readerFunc, want error) {
			t.Helper()
			dir := target(t)
			input := io.MultiReader(bytes.NewReader(backup[:tt.offset]), rest)

			_, err := Restore(ctx, RestoreOptions{DataDir: dir, Input: input, Now: time.Now, Progress: func(RestoreProgress) {}})

			if !errors.Is(err, want) {
				t.Errorf("Restore = %v, want %v", err, want)
			}
			for _, path := range []string{dir, filepath.Join(dir, archive.RestoreInProgressFile)} {
				if _, err := os.Stat(path); (err == nil) != tt.started {
					t.Errorf("%s: %v; want it there: %t", filepath.Base(path), err, tt.started)
				}
			}
		}
		t.Run("fails "+tt.name, func(t *testing.T) {
			assertStops(t, context.Background(), func([]byte) (int, error) { return 0, syscall.EIO }, syscall.EIO)
		})
		t.Run("stalls "+tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			release := make(chan struct{})
			defer close(release)
			assertStops(t, ctx, func(p []byte) (int, error) {
				cancel()
				// The race detector reports a restore that still uses p.
				clear(p)
				select {
				case <-release:
				case <-time.After(10 * time.Second):
				}
				return 0, io.EOF
			}, context.Canceled)
		})
	}
}

// A restored catalog that can't be opened is damage only if SQLite says so.
func TestRestoreWhenItsCatalogIsGone(t *testing.T) {
	_, backup := sampleBackup(t)
	dir := target(t)
	// Restore asks for the tar's last two blocks once the catalog is written.
	end := len(backup) - 1024
	input := io.MultiReader(bytes.NewReader(backup[:end]), readerFunc(func([]byte) (int, error) {
		if err := os.Remove(filepath.Join(dir, "catalog.db")); err != nil {
			t.Error(err)
		}
		return 0, io.EOF
	}), bytes.NewReader(backup[end:]))

	_, err := Restore(context.Background(), RestoreOptions{DataDir: dir, Input: input, Now: time.Now, Progress: func(RestoreProgress) {}})

	if errors.Is(err, ErrDamaged) || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Restore = %v, want fs.ErrNotExist and not ErrDamaged", err)
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// A backup that omitted originals restores, and says how many.
func TestRestoreWithOmittedOriginals(t *testing.T) {
	f := newFixture(t)
	f.store(t, mail(1))
	lost := mail(2)
	f.store(t, lost)
	if err := os.Remove(f.blobPath(lost)); err != nil {
		t.Fatal(err)
	}
	backup, _ := backupOf(t, f.dataDir)
	dir := target(t)

	result, err := restoreInto(context.Background(), dir, backup)

	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if result.MessagesInCatalog != 2 || result.OriginalsRestored != 1 || result.OriginalsOmitted != 1 {
		t.Errorf("result = %+v, want 2 messages, 1 original restored, and 1 omitted", result)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(blobName(lost)))); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the omitted original exists after restore: %v", err)
	}
}

// Restore leaves the catalog's version to the server that starts on it, so a
// catalog from a newer binary in format 1 restores.
func TestRestoreOfANewerCatalog(t *testing.T) {
	_, backup := sampleBackup(t)
	entries := readEntries(t, backup)
	newer := sqlitedb.SchemaVersion() + 1
	catalog := bytes.Clone(entries[4].body)
	binary.BigEndian.PutUint32(catalog[60:64], uint32(newer))
	entries[4] = entry{entries[4].header, catalog}
	var record map[string]any
	if err := json.Unmarshal(entries[0].body, &record); err != nil {
		t.Fatal(err)
	}
	record["catalog_schema_version"] = newer
	headerJSON, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	entries[0] = entry{entries[0].header, append(headerJSON, '\n')}
	changed, _ := writeEntries(t, reseal(t, entries))
	dir := target(t)

	if _, err := restoreInto(context.Background(), dir, changed); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if _, version, err := sqlitedb.OpenReadOnly(context.Background(), filepath.Join(dir, "catalog.db")); err != nil || version != newer {
		t.Errorf("the restored catalog has version %d, %v; want %d", version, err, newer)
	}
}
