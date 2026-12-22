package backup

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"regexp"
	"strconv"
	"time"
)

// The format is described in docs/adr/0018-backup-archive-format.md. Format 1
// is a plain tar of four kinds of entry, always in this order: the header, the
// originals by content hash, the catalog, and the completion record.
const (
	FormatName    = "mailarkiv-backup"
	FormatVersion = 1

	headerName     = "backup-header.json"
	catalogName    = "catalog.db"
	completionName = "backup-complete.json"

	// maxRecordSize caps the header and the completion record.
	maxRecordSize = 64 << 10
)

var (
	// ErrNotBackup refuses input that isn't a MailArkiv backup.
	ErrNotBackup = errors.New("the input isn't a MailArkiv backup")
	// ErrNewerFormat refuses a backup written in a format this binary doesn't
	// know.
	ErrNewerFormat = errors.New("the backup was made by a newer MailArkiv in a format this version can't read")
	// ErrDamaged refuses a backup that is cut short, changed, or
	// incomplete.
	ErrDamaged = errors.New("the backup is damaged or incomplete")
)

// timestamp is a time in UTC with milliseconds, as the records hold it.
type timestamp struct{ time.Time }

const timestampLayout = "2006-01-02T15:04:05.000Z"

func (t timestamp) MarshalJSON() ([]byte, error) {
	return json.Marshal(t.UTC().Format(timestampLayout))
}

func (t *timestamp) UnmarshalJSON(raw []byte) error {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return err
	}
	parsed, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return err
	}
	t.Time = parsed
	return nil
}

// header is backup-header.json, the first entry.
type header struct {
	Format               string    `json:"format"`
	FormatVersion        int       `json:"format_version"`
	MailArkivVersion     string    `json:"mailarkiv_version"`
	CatalogSchemaVersion int       `json:"catalog_schema_version"`
	CreatedAt            timestamp `json:"created_at"`
}

// OmittedCounts counts the originals a backup left out, by reason.
type OmittedCounts struct {
	Missing             int64 `json:"missing"`
	Damaged             int64 `json:"damaged"`
	DeletedDuringBackup int64 `json:"deleted_during_backup"`
}

// Total is the number of originals left out.
func (c OmittedCounts) Total() int64 { return c.Missing + c.Damaged + c.DeletedDuringBackup }

// completion is backup-complete.json, the last entry. A backup without it is
// unfinished.
type completion struct {
	Format            string        `json:"format"`
	FormatVersion     int           `json:"format_version"`
	MailArkivVersion  string        `json:"mailarkiv_version"`
	CompletedAt       timestamp     `json:"completed_at"`
	HeaderSHA256      string        `json:"header_sha256"`
	CatalogSHA256     string        `json:"catalog_sha256"`
	CatalogSize       int64         `json:"catalog_size"`
	MessagesInCatalog int64         `json:"messages_in_catalog"`
	OriginalsIncluded int64         `json:"originals_included"`
	OriginalsOmitted  int64         `json:"originals_omitted"`
	OmittedByReason   OmittedCounts `json:"omitted_by_reason"`
	OriginalsDigest   string        `json:"originals_digest"`
}

// encodeRecord writes a record with two-space indents and a final newline.
func encodeRecord(record any) ([]byte, error) {
	encoded, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

// decodeHeader reads the header. It reads the format and its version first,
// because a newer format may change every other field, and it ignores fields
// it doesn't know.
func decodeHeader(raw []byte) (header, error) {
	var named struct {
		Format        *string `json:"format"`
		FormatVersion *int    `json:"format_version"`
	}
	if err := json.Unmarshal(raw, &named); err != nil || named.Format == nil || named.FormatVersion == nil {
		return header{}, ErrNotBackup
	}
	if *named.Format != FormatName || *named.FormatVersion < 1 {
		return header{}, ErrNotBackup
	}
	if *named.FormatVersion > FormatVersion {
		return header{}, fmt.Errorf("%w: format %d", ErrNewerFormat, *named.FormatVersion)
	}
	var decoded header
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return header{}, ErrNotBackup
	}
	return decoded, nil
}

// decodeCompletion reads the completion record strictly: one object, no
// unknown field, and nothing after it.
func decodeCompletion(raw []byte) (completion, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var decoded completion
	if err := decoder.Decode(&decoded); err != nil {
		return completion{}, fmt.Errorf("%w: the completion record can't be read", ErrDamaged)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return completion{}, fmt.Errorf("%w: the completion record has more after it", ErrDamaged)
	}
	if decoded.Format != FormatName || decoded.FormatVersion != FormatVersion {
		return completion{}, fmt.Errorf("%w: the completion record names another format", ErrDamaged)
	}
	return decoded, nil
}

type entryKind int

const (
	notAnEntry entryKind = iota
	headerEntry
	blobEntry
	catalogEntry
	completionEntry
)

// blobEntryPath matches blobs/<h[0:2]>/<h[2:4]>/<h>. RE2's $ matches only at
// the end of the text.
var blobEntryPath = regexp.MustCompile(`^blobs/([0-9a-f]{2})/([0-9a-f]{2})/([0-9a-f]{64})$`)

// validHash matches a content hash: lowercase hex SHA-256.
var validHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// parseEntryName returns the kind of entry name is, and an original's
// content hash. Any other name, including one with ./, .., a leading /, a
// backslash, or a shard that doesn't match the hash, is notAnEntry.
func parseEntryName(name string) (entryKind, string) {
	switch name {
	case headerName:
		return headerEntry, ""
	case catalogName:
		return catalogEntry, ""
	case completionName:
		return completionEntry, ""
	}
	match := blobEntryPath.FindStringSubmatch(name)
	if match == nil || match[1] != match[3][0:2] || match[2] != match[3][2:4] {
		return notAnEntry, ""
	}
	return blobEntry, match[3]
}

func blobEntryName(contentHash string) string {
	return "blobs/" + contentHash[0:2] + "/" + contentHash[2:4] + "/" + contentHash
}

// entryHeader describes a regular file that says nothing about the host's
// users. A whole-second time keeps the header in plain ustar, so PAX records
// appear only for a file larger than 8 GiB.
func entryHeader(name string, size int64, modTime time.Time) *tar.Header {
	return &tar.Header{
		Name:     name,
		Typeflag: tar.TypeReg,
		Mode:     0o600,
		Size:     size,
		ModTime:  modTime.UTC().Truncate(time.Second),
		Format:   tar.FormatPAX,
	}
}

// originalsDigest is the SHA-256 of "<content_hash> <size>\n" for each
// original, in archive order.
type originalsDigest struct{ sum256 hash.Hash }

func newOriginalsDigest() originalsDigest { return originalsDigest{sha256.New()} }

func (d originalsDigest) add(contentHash string, size int64) {
	// A hash.Hash never returns an error from Write.
	_, _ = io.WriteString(d.sum256, contentHash+" "+strconv.FormatInt(size, 10)+"\n")
}

func (d originalsDigest) sum() string { return hex.EncodeToString(d.sum256.Sum(nil)) }
