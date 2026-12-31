// Package exporttest checks MailArkiv export files the way a recipient opens
// them: it extracts each file with unzip and with bsdtar, checks SHA256SUMS
// with sha256sum and shasum, and reads the layout, the local headers, and
// manifest.json against format version 1. Only test files import it.
package exporttest

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

const (
	toolsHint = "install unzip and bsdtar: sudo apt-get install unzip libarchive-tools"

	// maxEntries is 10,000 messages, SHA256SUMS, and manifest.json.
	maxEntries   = 10_002
	maxSelected  = 10_000
	sumsName     = "SHA256SUMS"
	manifestName = "manifest.json"

	localHeaderSignature   = 0x04034b50
	centralHeaderSignature = 0x02014b50
	localHeaderLength      = 30
	dataDescriptorFlag     = 0x8
)

var (
	emlName     = regexp.MustCompile(`^messages/([0-9a-f]{64})\.eml$`)
	hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// A JSON string such as "2026-12-06T14:03:22.418Z".
	timePattern = regexp.MustCompile(`^"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z"$`)
)

// Manifest is manifest.json at format version 1, with every field the
// contract defines.
type Manifest struct {
	Format           string    `json:"format"`
	FormatVersion    int       `json:"format_version"`
	MailarkivVersion string    `json:"mailarkiv_version"`
	ExportID         string    `json:"export_id"`
	StartedAt        time.Time `json:"started_at"`
	ExportedBy       string    `json:"exported_by"`
	Result           string    `json:"result"`
	Counts           Counts    `json:"counts"`
	Messages         []Message `json:"messages"`
}

type Counts struct {
	Selected int `json:"selected"`
	Exported int `json:"exported"`
	LeftOut  int `json:"left_out"`
}

// Message is one selected message. Path is nil when it was left out.
type Message struct {
	Path            *string        `json:"path"`
	SHA256          string         `json:"sha256"`
	Size            int64          `json:"size"`
	MessageID       int64          `json:"message_id"`
	FirstArchivedAt time.Time      `json:"first_archived_at"`
	Status          string         `json:"status"`
	History         []HistoryEntry `json:"history"`
}

// HistoryEntry is an import, a collection, or an archive import. The other
// kinds' fields are absent from the JSON and zero here.
type HistoryEntry struct {
	Kind       string    `json:"kind"`
	RecordedAt time.Time `json:"recorded_at"`
	// Import only. FileName is nil when the browser sent no name.
	AccountEmail string  `json:"account_email"`
	FileName     *string `json:"file_name"`
	// Collection and delivery only. A delivery's source has no server and no
	// user name.
	Source *Source `json:"source"`
	// Collection only. ReceivedAt is nil when the server didn't say.
	Folder     string     `json:"folder"`
	ReceivedAt *time.Time `json:"received_at"`
	// Archive import only.
	SourceLabel string `json:"source_label"`
	ArchiveName string `json:"archive_name"`
	EntryPath   string `json:"entry_path"`
	// Delivery only. It is nil when the sender gave none.
	EnvelopeSender *string `json:"envelope_sender"`
}

type Source struct {
	Name     string `json:"name"`
	Server   string `json:"server"`
	UserName string `json:"user_name"`
	Removed  bool   `json:"removed"`
}

// Result is a complete export file that passed every check.
type Result struct {
	// Messages holds each messages/<sha256>.eml entry's bytes, in the file's
	// order.
	Messages [][]byte
	Manifest Manifest
}

// CutResult describes a file that was cut short.
type CutResult struct {
	// Entries names each entry whose local header and data are all present,
	// in order.
	Entries []string
	// Manifest is true when a complete manifest.json is among them.
	Manifest bool
}

// Check fails the test unless file is a complete export file that unzip,
// bsdtar, sha256sum, shasum, and Go's zip reader all accept, and whose
// layout, local headers, SHA256SUMS, and manifest agree with each other and
// with the contract.
func Check(t testing.TB, file []byte) Result {
	t.Helper()
	requireTools(t)
	entries, result, err := inspect(file)
	if err != nil {
		t.Fatalf("the export file breaks its contract: %v", err)
	}
	if err := extract(t.Context(), t.TempDir(), file, entries); err != nil {
		t.Fatal(err)
	}
	return result
}

// CheckCut fails the test unless unzip, bsdtar, and Go's zip reader all
// refuse partial, a file cut short. It walks the local headers from the start,
// as a streaming reader would, and reports which entries are complete.
//
// A file cut inside the central directory holds every entry whole. bsdtar
// then reads the entries from the start, stops at the central directory, and
// lists and extracts them all, so CheckCut doesn't ask bsdtar to refuse it.
// That is the known gap Result.Manifest reports.
func CheckCut(t testing.TB, partial []byte) CutResult {
	t.Helper()
	requireTools(t)
	result, err := walkCut(partial)
	if err != nil {
		t.Fatalf("the cut file breaks its contract: %v", err)
	}
	if _, err := zip.NewReader(bytes.NewReader(partial), int64(len(partial))); err == nil {
		t.Error("Go's zip reader opened the cut file")
	}
	path := filepath.Join(t.TempDir(), "cut.zip")
	if err := os.WriteFile(path, partial, 0o600); err != nil {
		t.Fatal(err)
	}
	commands := [][]string{{"unzip", "-t", path}}
	if !result.Manifest {
		commands = append(commands, []string{"bsdtar", "-tf", path})
	}
	for _, command := range commands {
		if err := run(t.Context(), "", command...); err == nil {
			t.Errorf("%s accepted the cut file", strings.Join(command, " "))
		}
	}
	return result
}

func requireTools(t testing.TB) {
	t.Helper()
	for _, tool := range []string{"unzip", "bsdtar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("%s isn't installed; %s", tool, toolsHint)
		}
	}
}

func run(ctx context.Context, dir string, command ...string) error {
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w\n%s", strings.Join(command, " "), err, output)
	}
	return nil
}

type entry struct {
	name string
	data []byte
}

// inspect checks everything Go can read without the outside tools.
func inspect(file []byte) ([]entry, Result, error) {
	reader, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		return nil, Result{}, fmt.Errorf("the Go zip reader refused it: %w", err)
	}
	if err := checkLayout(reader.File); err != nil {
		return nil, Result{}, err
	}
	if err := checkLocalHeaders(file, reader.File); err != nil {
		return nil, Result{}, err
	}

	entries := make([]entry, len(reader.File))
	for i, f := range reader.File {
		data, err := readEntry(file, f)
		if err != nil {
			return nil, Result{}, err
		}
		entries[i] = entry{name: f.Name, data: data}
	}
	emls := entries[:len(entries)-2]
	var sums bytes.Buffer
	for _, eml := range emls {
		sum := sha256.Sum256(eml.data)
		hash := hex.EncodeToString(sum[:])
		if eml.name != "messages/"+hash+".eml" {
			return nil, Result{}, fmt.Errorf("%s holds bytes whose SHA-256 is %s", eml.name, hash)
		}
		fmt.Fprintf(&sums, "%s  %s\n", hash, eml.name)
	}
	if got := entries[len(entries)-2].data; !bytes.Equal(got, sums.Bytes()) {
		return nil, Result{}, fmt.Errorf("%s is\n%q\nwant one line per .eml entry, in order:\n%q", sumsName, got, sums.Bytes())
	}

	manifest, err := decodeManifest(entries[len(entries)-1].data)
	if err != nil {
		return nil, Result{}, err
	}
	if err := checkManifest(manifest, emls); err != nil {
		return nil, Result{}, err
	}
	result := Result{Manifest: manifest, Messages: make([][]byte, len(emls))}
	for i, eml := range emls {
		result.Messages[i] = eml.data
	}
	return entries, result, nil
}

// checkLayout checks the central directory's entries. The names are pinned,
// so every name is ASCII and no entry is a directory.
func checkLayout(files []*zip.File) error {
	if len(files) < 2 || len(files) > maxEntries {
		return fmt.Errorf("the file has %d entries, want 2 to %d", len(files), maxEntries)
	}
	seen := map[string]bool{}
	for i, f := range files {
		switch i {
		case len(files) - 2:
			if f.Name != sumsName {
				return fmt.Errorf("entry %d is named %q, want %s second to last", i, f.Name, sumsName)
			}
		case len(files) - 1:
			if f.Name != manifestName {
				return fmt.Errorf("entry %d is named %q, want %s last", i, f.Name, manifestName)
			}
		default:
			if !emlName.MatchString(f.Name) {
				return fmt.Errorf("entry %d is named %q, want messages/<sha256>.eml", i, f.Name)
			}
		}
		if seen[f.Name] {
			return fmt.Errorf("%s appears twice", f.Name)
		}
		seen[f.Name] = true
		if f.Method != zip.Store {
			return fmt.Errorf("%s has method %d, want 0, stored", f.Name, f.Method)
		}
		if f.Flags&dataDescriptorFlag != 0 {
			return fmt.Errorf("%s has a data descriptor", f.Name)
		}
		if creator := f.CreatorVersion >> 8; creator != 0 {
			return fmt.Errorf("%s was made on system %d, want 0, MS-DOS", f.Name, creator)
		}
		if mode := f.ExternalAttrs >> 16; mode != 0 {
			return fmt.Errorf("%s has the Unix mode %o", f.Name, mode)
		}
	}
	return nil
}

// checkLocalHeaders walks the local headers from offset 0 and checks that
// each holds the entry's CRC-32 and both sizes, so a streaming reader needs
// nothing else.
func checkLocalHeaders(file []byte, files []*zip.File) error {
	var offset int64
	for _, f := range files {
		header, err := readLocalHeader(file, offset)
		if err != nil {
			return fmt.Errorf("the local header for %s at offset %d: %w", f.Name, offset, err)
		}
		dataOffset, err := f.DataOffset()
		if err != nil {
			return fmt.Errorf("find %s's data: %w", f.Name, err)
		}
		switch {
		case header.name != f.Name:
			return fmt.Errorf("the local header at offset %d is for %q, want %s", offset, header.name, f.Name)
		case header.dataOffset != dataOffset:
			return fmt.Errorf("%s's data starts at %d after its local header, but at %d by the central directory", f.Name, header.dataOffset, dataOffset)
		case header.flags&dataDescriptorFlag != 0:
			return fmt.Errorf("%s's local header announces a data descriptor", f.Name)
		case header.method != zip.Store:
			return fmt.Errorf("%s's local header has method %d, want 0, stored", f.Name, header.method)
		case header.crc32 != f.CRC32:
			return fmt.Errorf("%s's local header has CRC-32 %08x, want %08x", f.Name, header.crc32, f.CRC32)
		case uint64(header.compressedSize) != f.UncompressedSize64 || uint64(header.size) != f.UncompressedSize64 ||
			f.CompressedSize64 != f.UncompressedSize64:
			return fmt.Errorf("%s's local header has sizes %d and %d, want %d for both",
				f.Name, header.compressedSize, header.size, f.UncompressedSize64)
		}
		offset = header.dataOffset + int64(header.size)
	}
	if offset+4 > int64(len(file)) || binary.LittleEndian.Uint32(file[offset:]) != centralHeaderSignature {
		return fmt.Errorf("the central directory doesn't start where the last entry ends, at offset %d", offset)
	}
	return nil
}

var errNotLocalHeader = errors.New("no local header signature")

type localHeader struct {
	flags, method        uint16
	crc32                uint32
	compressedSize, size uint32
	name                 string
	dataOffset           int64
}

// readLocalHeader returns io.ErrUnexpectedEOF when the file ends inside the
// header.
func readLocalHeader(file []byte, offset int64) (localHeader, error) {
	if offset+localHeaderLength > int64(len(file)) {
		return localHeader{}, io.ErrUnexpectedEOF
	}
	b := file[offset:]
	if binary.LittleEndian.Uint32(b) != localHeaderSignature {
		return localHeader{}, errNotLocalHeader
	}
	nameLength := int64(binary.LittleEndian.Uint16(b[26:]))
	extraLength := int64(binary.LittleEndian.Uint16(b[28:]))
	dataOffset := offset + localHeaderLength + nameLength + extraLength
	if dataOffset > int64(len(file)) {
		return localHeader{}, io.ErrUnexpectedEOF
	}
	return localHeader{
		flags:          binary.LittleEndian.Uint16(b[6:]),
		method:         binary.LittleEndian.Uint16(b[8:]),
		crc32:          binary.LittleEndian.Uint32(b[14:]),
		compressedSize: binary.LittleEndian.Uint32(b[18:]),
		size:           binary.LittleEndian.Uint32(b[22:]),
		name:           string(b[localHeaderLength : localHeaderLength+nameLength]),
		dataOffset:     dataOffset,
	}, nil
}

// readEntry returns a stored entry's bytes where they lie in file, so a
// large entry isn't held twice. Go's reader reads the entry too, to check its
// CRC-32. checkLocalHeaders has checked where the data starts and that it
// is stored.
func readEntry(file []byte, f *zip.File) ([]byte, error) {
	reader, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", f.Name, err)
	}
	defer reader.Close()
	if _, err := io.Copy(io.Discard, reader); err != nil {
		return nil, fmt.Errorf("read %s: %w", f.Name, err)
	}
	offset, err := f.DataOffset()
	if err != nil {
		return nil, fmt.Errorf("find %s's data: %w", f.Name, err)
	}
	end := offset + int64(f.UncompressedSize64)
	return file[offset:end:end], nil
}

// extract extracts the file with each tool, compares what it wrote with the
// entries, and checks SHA256SUMS in the extracted folder.
func extract(ctx context.Context, dir string, file []byte, entries []entry) error {
	path := filepath.Join(dir, "export.zip")
	if err := os.WriteFile(path, file, 0o600); err != nil {
		return err
	}
	emlCount := len(entries) - 2
	for _, tool := range []struct {
		name string
		args func(out string) []string
	}{
		{"unzip", func(out string) []string { return []string{"unzip", "-q", path, "-d", out} }},
		{"bsdtar", func(out string) []string { return []string{"bsdtar", "-xf", path, "-C", out} }},
	} {
		out := filepath.Join(dir, tool.name)
		if err := os.Mkdir(out, 0o700); err != nil {
			return err
		}
		if err := run(ctx, "", tool.args(out)...); err != nil {
			return fmt.Errorf("%s couldn't extract the file: %w", tool.name, err)
		}
		if err := compareTree(out, entries); err != nil {
			return fmt.Errorf("%s extracted something else: %w", tool.name, err)
		}
	}
	if emlCount == 0 {
		// sha256sum -c refuses a file with no lines, and inspect already found
		// this one empty.
		return nil
	}
	// Both trees hold the same bytes by now, so one is enough.
	for _, command := range [][]string{{"sha256sum", "-c", sumsName}, {"shasum", "-a", "256", "-c", sumsName}} {
		if err := run(ctx, filepath.Join(dir, "unzip"), command...); err != nil {
			return fmt.Errorf("checking the extracted files: %w", err)
		}
	}
	return nil
}

// fileSum hashes a file without holding it.
func fileSum(path string) ([32]byte, error) {
	var sum [32]byte
	file, err := os.Open(path)
	if err != nil {
		return sum, err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return sum, err
	}
	hash.Sum(sum[:0])
	return sum, nil
}

// compareTree checks that dir holds exactly one regular file per entry, with
// the entry's bytes.
func compareTree(dir string, entries []entry) error {
	want := map[string][32]byte{}
	for _, e := range entries {
		want[e.name] = sha256.Sum256(e.data)
	}
	var found []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(relative)
		found = append(found, name)
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s isn't a regular file", name)
		}
		sum, known := want[name]
		if !known {
			return fmt.Errorf("%s isn't an entry", name)
		}
		got, err := fileSum(path)
		if err != nil {
			return err
		}
		if got != sum {
			return fmt.Errorf("%s's bytes differ from the entry's", name)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(found) != len(want) {
		slices.Sort(found)
		return fmt.Errorf("found %d files, %v, want %d", len(found), found, len(want))
	}
	return nil
}

// walkCut walks the local headers of a cut file from offset 0 and stops at
// the first entry that isn't all there, or at the central directory.
func walkCut(partial []byte) (CutResult, error) {
	result := CutResult{}
	var offset int64
	for {
		header, err := readLocalHeader(partial, offset)
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, errNotLocalHeader) {
			return result, nil
		}
		if err != nil {
			return result, err
		}
		if header.flags&dataDescriptorFlag != 0 || header.method != zip.Store {
			return result, fmt.Errorf("%s isn't stored with its size in its local header", header.name)
		}
		end := header.dataOffset + int64(header.compressedSize)
		if end > int64(len(partial)) {
			return result, nil
		}
		if crc := crc32.ChecksumIEEE(partial[header.dataOffset:end]); crc != header.crc32 {
			return result, fmt.Errorf("%s is all there but its CRC-32 is %08x, want %08x", header.name, crc, header.crc32)
		}
		result.Entries = append(result.Entries, header.name)
		if header.name == manifestName {
			result.Manifest = true
		}
		offset = end
	}
}

// rule says whether a manifest field may be null and whether it is a time.
type rule struct{ null, time bool }

var (
	topFields = map[string]rule{
		"format": {}, "format_version": {}, "mailarkiv_version": {}, "export_id": {},
		"started_at": {time: true}, "exported_by": {}, "result": {}, "counts": {}, "messages": {},
	}
	countsFields  = map[string]rule{"selected": {}, "exported": {}, "left_out": {}}
	messageFields = map[string]rule{
		"path": {null: true}, "sha256": {}, "size": {}, "message_id": {},
		"first_archived_at": {time: true}, "status": {}, "history": {},
	}
	importFields = map[string]rule{
		"kind": {}, "recorded_at": {time: true}, "account_email": {}, "file_name": {null: true},
	}
	collectionFields = map[string]rule{
		"kind": {}, "recorded_at": {time: true}, "source": {}, "folder": {},
		"received_at": {null: true, time: true},
	}
	archiveImportFields = map[string]rule{
		"kind": {}, "recorded_at": {time: true}, "source_label": {}, "archive_name": {}, "entry_path": {},
	}
	deliveryFields = map[string]rule{
		"kind": {}, "recorded_at": {time: true}, "source": {}, "envelope_sender": {null: true},
	}
	sourceFields         = map[string]rule{"name": {}, "server": {}, "user_name": {}, "removed": {}}
	deliverySourceFields = map[string]rule{"name": {}, "removed": {}}
)

// decodeManifest refuses invalid UTF-8, which encoding/json would replace,
// and any object whose fields differ from the contract's, before it decodes.
func decodeManifest(data []byte) (Manifest, error) {
	if !utf8.Valid(data) {
		return Manifest{}, fmt.Errorf("%s isn't valid UTF-8", manifestName)
	}
	top, err := object(data, "manifest", topFields)
	if err != nil {
		return Manifest{}, err
	}
	if _, err := object(top["counts"], "counts", countsFields); err != nil {
		return Manifest{}, err
	}
	messages, err := list(top["messages"], "messages")
	if err != nil {
		return Manifest{}, err
	}
	for i, raw := range messages {
		where := fmt.Sprintf("messages[%d]", i)
		message, err := object(raw, where, messageFields)
		if err != nil {
			return Manifest{}, err
		}
		history, err := list(message["history"], where+".history")
		if err != nil {
			return Manifest{}, err
		}
		for j, raw := range history {
			if err := checkHistoryEntry(raw, fmt.Sprintf("%s.history[%d]", where, j)); err != nil {
				return Manifest{}, err
			}
		}
	}

	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("decode %s: %w", manifestName, err)
	}
	return manifest, nil
}

func checkHistoryEntry(raw json.RawMessage, where string) error {
	var kind struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(raw, &kind); err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	switch kind.Kind {
	case "import":
		_, err := object(raw, where, importFields)
		return err
	case "collection":
		entry, err := object(raw, where, collectionFields)
		if err != nil {
			return err
		}
		_, err = object(entry["source"], where+".source", sourceFields)
		return err
	case "archive_import":
		_, err := object(raw, where, archiveImportFields)
		return err
	case "smtp_delivery":
		entry, err := object(raw, where, deliveryFields)
		if err != nil {
			return err
		}
		_, err = object(entry["source"], where+".source", deliverySourceFields)
		return err
	default:
		return fmt.Errorf("%s has kind %q, want import, collection, archive_import, or smtp_delivery", where, kind.Kind)
	}
}

// object decodes raw as a JSON object with exactly the given fields, each
// null only where its rule allows, and each time in the manifest's form.
func object(raw []byte, where string, fields map[string]rule) (map[string]json.RawMessage, error) {
	var found map[string]json.RawMessage
	if err := json.Unmarshal(raw, &found); err != nil || found == nil {
		return nil, fmt.Errorf("%s isn't a JSON object", where)
	}
	for name := range found {
		if _, defined := fields[name]; !defined {
			return nil, fmt.Errorf("%s has the field %q, which format version 1 doesn't define", where, name)
		}
	}
	for name, rule := range fields {
		value, present := found[name]
		if !present {
			return nil, fmt.Errorf("%s lacks the field %q", where, name)
		}
		null := string(value) == "null"
		if null && !rule.null {
			return nil, fmt.Errorf("%s.%s is null", where, name)
		}
		if rule.time && !null && !timePattern.Match(value) {
			return nil, fmt.Errorf("%s.%s is %s, want a UTC time with milliseconds such as \"2026-12-06T14:03:22.418Z\"", where, name, value)
		}
	}
	return found, nil
}

func list(raw json.RawMessage, where string) ([]json.RawMessage, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("%s isn't a JSON list", where)
	}
	return items, nil
}

// checkManifest checks the manifest against the .eml entries, in order.
func checkManifest(m Manifest, emls []entry) error {
	switch {
	case m.Format != "mailarkiv-export":
		return fmt.Errorf("format is %q, want mailarkiv-export", m.Format)
	case m.FormatVersion != 1:
		return fmt.Errorf("format_version is %d, want 1", m.FormatVersion)
	case m.Counts.Selected < 1 || m.Counts.Selected > maxSelected:
		return fmt.Errorf("counts.selected is %d, want 1 to %d", m.Counts.Selected, maxSelected)
	case len(m.Messages) != m.Counts.Selected:
		return fmt.Errorf("the manifest lists %d messages, but counts.selected is %d", len(m.Messages), m.Counts.Selected)
	case m.Counts.Exported != len(emls):
		return fmt.Errorf("counts.exported is %d, but the file has %d .eml entries", m.Counts.Exported, len(emls))
	case m.Counts.LeftOut != m.Counts.Selected-m.Counts.Exported:
		return fmt.Errorf("counts.left_out is %d, want selected minus exported, %d", m.Counts.LeftOut, m.Counts.Selected-m.Counts.Exported)
	}
	switch m.Result {
	case "complete":
		if m.Counts.LeftOut != 0 {
			return fmt.Errorf("result is complete with %d left out", m.Counts.LeftOut)
		}
	case "incomplete":
		if m.Counts.LeftOut == 0 {
			return errors.New("result is incomplete with nothing left out")
		}
	default:
		return fmt.Errorf("result is %q, want complete or incomplete", m.Result)
	}

	ids := map[int64]bool{}
	hashes := map[string]bool{}
	next := 0
	for i, message := range m.Messages {
		where := fmt.Sprintf("messages[%d], message %d,", i, message.MessageID)
		if !hashPattern.MatchString(message.SHA256) {
			return fmt.Errorf("%s has sha256 %q, want 64 lowercase hex digits", where, message.SHA256)
		}
		if ids[message.MessageID] || hashes[message.SHA256] {
			return fmt.Errorf("%s appears twice", where)
		}
		ids[message.MessageID] = true
		hashes[message.SHA256] = true

		switch message.Status {
		case "exported":
			want := "messages/" + message.SHA256 + ".eml"
			if message.Path == nil || *message.Path != want {
				return fmt.Errorf("%s has path %v, want %s", where, pathText(message.Path), want)
			}
			if next == len(emls) || emls[next].name != want {
				return fmt.Errorf("%s isn't the file's next .eml entry", where)
			}
			if int64(len(emls[next].data)) != message.Size {
				return fmt.Errorf("%s has size %d, but its entry holds %d bytes", where, message.Size, len(emls[next].data))
			}
			next++
		case "left_out_original_missing", "left_out_original_damaged":
			if message.Path != nil {
				return fmt.Errorf("%s was left out but has path %s", where, *message.Path)
			}
		default:
			return fmt.Errorf("%s has status %q", where, message.Status)
		}
	}
	if next != len(emls) {
		return fmt.Errorf("the file has %d .eml entries, but the manifest lists %d as exported", len(emls), next)
	}
	return nil
}

func pathText(path *string) string {
	if path == nil {
		return "null"
	}
	return *path
}
