package export

import (
	"bytes"
	"encoding/json"
	"time"
)

const (
	formatName    = "mailarkiv-export"
	formatVersion = 1
	// mailarkivVersion names the build in the manifest.
	mailarkivVersion = "(devel)"
)

// manifest is manifest.json at format version 1. The field order is the
// contract's.
type manifest struct {
	Format           string            `json:"format"`
	FormatVersion    int               `json:"format_version"`
	MailarkivVersion string            `json:"mailarkiv_version"`
	ExportID         string            `json:"export_id"`
	StartedAt        manifestTime      `json:"started_at"`
	ExportedBy       string            `json:"exported_by"`
	Result           string            `json:"result"`
	Counts           manifestCounts    `json:"counts"`
	Messages         []manifestMessage `json:"messages"`
}

type manifestCounts struct {
	Selected int `json:"selected"`
	Exported int `json:"exported"`
	LeftOut  int `json:"left_out"`
}

// manifestMessage is one selected message. Path is nil when it was left out.
type manifestMessage struct {
	Path            *string        `json:"path"`
	SHA256          string         `json:"sha256"`
	Size            int64          `json:"size"`
	MessageID       int64          `json:"message_id"`
	FirstArchivedAt manifestTime   `json:"first_archived_at"`
	Status          string         `json:"status"`
	History         []historyEntry `json:"history"`
}

// historyEntry is one import or collection of a message's bytes.
type historyEntry interface{ isHistoryEntry() }

// manifestTime is written in UTC with milliseconds, such as
// "2026-12-06T14:03:22.418Z".
type manifestTime time.Time

func (t manifestTime) MarshalJSON() ([]byte, error) {
	return []byte(`"` + time.Time(t).UTC().Format("2006-01-02T15:04:05.000Z") + `"`), nil
}

// encodeManifest writes the manifest for people as well as programs: indented
// with two spaces, ending in a line feed, and with <, >, and & as recorded.
func encodeManifest(m manifest) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(m); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
