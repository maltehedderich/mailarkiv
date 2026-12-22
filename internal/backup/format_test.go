package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"
)

var recordTime = time.Date(2026, 12, 21, 13, 45, 0, 123_000_000, time.UTC)

// The records are what a person reads with tar -xO, so their layout is part of
// the format: two-space indents, the keys in this order, and a final newline.
func TestRecordsEncodeAsTheFormatSays(t *testing.T) {
	encoded, err := encodeRecord(header{
		Format:               FormatName,
		FormatVersion:        1,
		MailArkivVersion:     "2026.12.0",
		CatalogSchemaVersion: 6,
		CreatedAt:            timestamp{recordTime.In(time.FixedZone("CET", 3600))},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "format": "mailarkiv-backup",
  "format_version": 1,
  "mailarkiv_version": "2026.12.0",
  "catalog_schema_version": 6,
  "created_at": "2026-12-21T13:45:00.123Z"
}
`
	if string(encoded) != want {
		t.Errorf("the header is\n%s\nwant\n%s", encoded, want)
	}
	decoded, err := decodeHeader(encoded)
	if err != nil || decoded.FormatVersion != 1 || decoded.CatalogSchemaVersion != 6 ||
		decoded.MailArkivVersion != "2026.12.0" || !decoded.CreatedAt.Equal(recordTime) {
		t.Errorf("decodeHeader = %+v, %v; want the header back", decoded, err)
	}

	sealed := completion{
		Format:            FormatName,
		FormatVersion:     1,
		MailArkivVersion:  "2026.12.0",
		CompletedAt:       timestamp{recordTime.Add(12*time.Second + 222*time.Millisecond)},
		HeaderSHA256:      strings.Repeat("a", 64),
		CatalogSHA256:     strings.Repeat("b", 64),
		CatalogSize:       122880,
		MessagesInCatalog: 100,
		OriginalsIncluded: 99,
		OriginalsOmitted:  1,
		OmittedByReason:   OmittedCounts{DeletedDuringBackup: 1},
		OriginalsDigest:   strings.Repeat("c", 64),
	}
	encoded, err = encodeRecord(sealed)
	if err != nil {
		t.Fatal(err)
	}
	want = `{
  "format": "mailarkiv-backup",
  "format_version": 1,
  "mailarkiv_version": "2026.12.0",
  "completed_at": "2026-12-21T13:45:12.345Z",
  "header_sha256": "` + strings.Repeat("a", 64) + `",
  "catalog_sha256": "` + strings.Repeat("b", 64) + `",
  "catalog_size": 122880,
  "messages_in_catalog": 100,
  "originals_included": 99,
  "originals_omitted": 1,
  "omitted_by_reason": {
    "missing": 0,
    "damaged": 0,
    "deleted_during_backup": 1
  },
  "originals_digest": "` + strings.Repeat("c", 64) + `"
}
`
	if string(encoded) != want {
		t.Errorf("the completion record is\n%s\nwant\n%s", encoded, want)
	}
	back, err := decodeCompletion(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !back.CompletedAt.Equal(sealed.CompletedAt.Time) {
		t.Errorf("completed_at = %s, want %s", back.CompletedAt, sealed.CompletedAt)
	}
	back.CompletedAt = sealed.CompletedAt
	if back != sealed {
		t.Errorf("decodeCompletion = %+v, want %+v", back, sealed)
	}
}

func TestEntryNames(t *testing.T) {
	hash := strings.Repeat("0123456789abcdef", 4)
	blob := "blobs/01/23/" + hash
	if got := blobEntryName(hash); got != blob {
		t.Fatalf("blobEntryName = %q, want %q", got, blob)
	}
	for _, tt := range []struct {
		name string
		kind entryKind
	}{
		{"backup-header.json", headerEntry},
		{blob, blobEntry},
		{"catalog.db", catalogEntry},
		{"backup-complete.json", completionEntry},
		{"blobs/01/24/" + hash, notAnEntry},
		{"blobs/00/23/" + hash, notAnEntry},
		{"blobs/01/23/" + strings.ToUpper(hash), notAnEntry},
		{"blobs/01/23/" + hash[:63], notAnEntry},
		{"blobs/01/23/" + hash + "0", notAnEntry},
		{"blobs/01/23/" + hash + "/", notAnEntry},
		{"blobs/01/" + hash, notAnEntry},
		{"./" + blob, notAnEntry},
		{"/" + blob, notAnEntry},
		{"blobs/01/23/../23/" + hash, notAnEntry},
		{"../catalog.db", notAnEntry},
		{"/catalog.db", notAnEntry},
		{"blobs\\01\\23\\" + hash, notAnEntry},
		{"catalog.db\x00", notAnEntry},
		{"catalog.db-wal", notAnEntry},
		{"index/1/meta.json", notAnEntry},
		{"", notAnEntry},
	} {
		if kind, contentHash := parseEntryName(tt.name); kind != tt.kind || (kind == blobEntry) != (contentHash == hash) {
			t.Errorf("parseEntryName(%q) = %v, %q; want %v", tt.name, kind, contentHash, tt.kind)
		}
	}
}

func TestHeaderRefusals(t *testing.T) {
	for _, tt := range []struct {
		name string
		json string
		want error
	}{
		{"not JSON", "PK\x03\x04", ErrNotBackup},
		{"another format", `{"format":"other-backup","format_version":1,"mailarkiv_version":"x","catalog_schema_version":6,"created_at":"2026-12-21T13:45:00.000Z"}`, ErrNotBackup},
		{"no format", `{"format_version":1,"mailarkiv_version":"x","catalog_schema_version":6,"created_at":"2026-12-21T13:45:00.000Z"}`, ErrNotBackup},
		{"version 0", `{"format":"mailarkiv-backup","format_version":0,"mailarkiv_version":"x","catalog_schema_version":6,"created_at":"2026-12-21T13:45:00.000Z"}`, ErrNotBackup},
		{"no version", `{"format":"mailarkiv-backup","mailarkiv_version":"x","catalog_schema_version":6,"created_at":"2026-12-21T13:45:00.000Z"}`, ErrNotBackup},
		{"version 2", `{"format":"mailarkiv-backup","format_version":2,"mailarkiv_version":"x","catalog_schema_version":6,"created_at":"2026-12-21T13:45:00.000Z"}`, ErrNewerFormat},
		// A newer format may change every other field, so the version wins.
		{"version 2 with other fields", `{"format":"mailarkiv-backup","format_version":2,"created_at":{"unix":1}}`, ErrNewerFormat},
		{"a creation time that isn't one", `{"format":"mailarkiv-backup","format_version":1,"created_at":"yesterday"}`, ErrNotBackup},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := decodeHeader([]byte(tt.json)); !errors.Is(err, tt.want) {
				t.Errorf("decodeHeader = %v, want %v", err, tt.want)
			}
		})
	}
}

// Format 1 requires only format and format_version, and a later binary of the
// same format may add fields.
func TestHeaderIgnoresUnknownFields(t *testing.T) {
	decoded, err := decodeHeader([]byte(`{"format":"mailarkiv-backup","format_version":1,"host":"x","catalog_schema_version":9}`))
	if err != nil || decoded.CatalogSchemaVersion != 9 {
		t.Errorf("decodeHeader = %+v, %v; want the known fields", decoded, err)
	}
}

func TestCompletionParsingIsStrict(t *testing.T) {
	valid := `{"format":"mailarkiv-backup","format_version":1,"mailarkiv_version":"x",` +
		`"completed_at":"2026-12-21T13:45:12.345Z","header_sha256":"a","catalog_sha256":"b","catalog_size":1,` +
		`"messages_in_catalog":0,"originals_included":0,"originals_omitted":0,` +
		`"omitted_by_reason":{"missing":0,"damaged":0,"deleted_during_backup":0},"originals_digest":"c"}`
	if _, err := decodeCompletion([]byte(valid)); err != nil {
		t.Fatalf("decodeCompletion(valid) = %v", err)
	}
	for _, tt := range []struct {
		name string
		json string
	}{
		{"unknown field", strings.Replace(valid, `"format":`, `"extra":1,"format":`, 1)},
		{"unknown reason", strings.Replace(valid, `"missing":0`, `"missing":0,"lost":0`, 1)},
		{"trailing value", valid + `{}`},
		{"trailing text", valid + ` x`},
		{"two objects", valid + "\n" + valid},
		{"bad time", strings.Replace(valid, `2026-12-21T13:45:12.345Z`, `yesterday`, 1)},
		{"not an object", `[]`},
		{"empty", ``},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := decodeCompletion([]byte(tt.json)); !errors.Is(err, ErrDamaged) {
				t.Errorf("decodeCompletion = %v, want ErrDamaged", err)
			}
		})
	}
}

func TestOriginalsDigest(t *testing.T) {
	empty := sha256.Sum256(nil)
	if got := newOriginalsDigest().sum(); got != hex.EncodeToString(empty[:]) {
		t.Errorf("the digest of no originals = %s, want the SHA-256 of nothing", got)
	}

	first, second := strings.Repeat("1", 64), strings.Repeat("2", 64)
	digest := newOriginalsDigest()
	digest.add(first, 10)
	digest.add(second, 2048)
	want := sha256.Sum256([]byte(first + " 10\n" + second + " 2048\n"))
	if got := digest.sum(); got != hex.EncodeToString(want[:]) {
		t.Errorf("digest = %s, want %x", got, want)
	}
}
