package export

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/buildinfo"
	"github.com/maltehedderich/mailarkiv/internal/collect"
	"github.com/maltehedderich/mailarkiv/internal/intake"
)

const (
	formatName    = "mailarkiv-export"
	formatVersion = 1
)

// mailarkivVersion names the build in the manifest.
var mailarkivVersion = buildinfo.Version()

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

// historyEntry is one import, collection, archive import, or delivery of a
// message's bytes: importHistory, collectionHistory, archiveImportHistory, or
// deliveryHistory.
type historyEntry interface{ isHistoryEntry() }

type importHistory struct {
	Kind         string       `json:"kind"`
	RecordedAt   manifestTime `json:"recorded_at"`
	AccountEmail string       `json:"account_email"`
	// FileName is nil when the browser sent none.
	FileName *string `json:"file_name"`
}

// collectionHistory names its source and folder as they were when the export
// started. A removed source keeps its names.
type collectionHistory struct {
	Kind       string        `json:"kind"`
	RecordedAt manifestTime  `json:"recorded_at"`
	Source     historySource `json:"source"`
	Folder     string        `json:"folder"`
	// ReceivedAt is nil when the server reported no time.
	ReceivedAt *manifestTime `json:"received_at"`
}

type historySource struct {
	Name     string `json:"name"`
	Server   string `json:"server"`
	UserName string `json:"user_name"`
	Removed  bool   `json:"removed"`
}

type archiveImportHistory struct {
	Kind        string       `json:"kind"`
	RecordedAt  manifestTime `json:"recorded_at"`
	SourceLabel string       `json:"source_label"`
	ArchiveName string       `json:"archive_name"`
	EntryPath   string       `json:"entry_path"`
}

// deliveryHistory leaves out the source's address, which works like a
// password, and its networks.
type deliveryHistory struct {
	Kind       string         `json:"kind"`
	RecordedAt manifestTime   `json:"recorded_at"`
	Source     deliverySource `json:"source"`
	// EnvelopeSender is nil when the sender gave none.
	EnvelopeSender *string `json:"envelope_sender"`
}

type deliverySource struct {
	Name    string `json:"name"`
	Removed bool   `json:"removed"`
}

func (importHistory) isHistoryEntry()        {}
func (collectionHistory) isHistoryEntry()    {}
func (archiveImportHistory) isHistoryEntry() {}
func (deliveryHistory) isHistoryEntry()      {}

// historyLabels name what the entries refer to by ID.
type historyLabels struct {
	folders     map[int64]collect.Label
	smtpSources map[int64]intake.SourceLabel
}

// writeHistory turns a message's entries into its manifest history, oldest
// first, as the entries are. labels must hold every folder and SMTP source
// the entries name.
func writeHistory(entries []archive.Entry, labels historyLabels) ([]historyEntry, error) {
	written := make([]historyEntry, len(entries))
	for i, entry := range entries {
		switch entry := entry.(type) {
		case archive.ImportEntry:
			written[i] = importHistory{
				Kind:         "import",
				RecordedAt:   manifestTime(entry.ObservedAt),
				AccountEmail: entry.AccountEmail,
				FileName:     entry.FileName,
			}
		case archive.CollectionEntry:
			label, ok := labels.folders[entry.FolderID]
			if !ok {
				return nil, fmt.Errorf("folder %d has no label", entry.FolderID)
			}
			var receivedAt *manifestTime
			if entry.ReceivedAt != nil {
				at := manifestTime(*entry.ReceivedAt)
				receivedAt = &at
			}
			written[i] = collectionHistory{
				Kind:       "collection",
				RecordedAt: manifestTime(entry.ObservedAt),
				Source: historySource{
					Name:     label.Source.Name,
					Server:   label.Source.Host,
					UserName: label.Source.UserName,
					Removed:  label.Source.Removed,
				},
				Folder:     label.Folder,
				ReceivedAt: receivedAt,
			}
		case archive.ArchiveImportEntry:
			written[i] = archiveImportHistory{
				Kind:        "archive_import",
				RecordedAt:  manifestTime(entry.ObservedAt),
				SourceLabel: entry.SourceLabel,
				ArchiveName: entry.ArchiveName,
				EntryPath:   entry.EntryPath,
			}
		case archive.DeliveryEntry:
			label, ok := labels.smtpSources[entry.SourceID]
			if !ok {
				return nil, fmt.Errorf("SMTP source %d has no label", entry.SourceID)
			}
			written[i] = deliveryHistory{
				Kind:           "smtp_delivery",
				RecordedAt:     manifestTime(entry.ObservedAt),
				Source:         deliverySource{Name: label.Name, Removed: label.Removed},
				EnvelopeSender: entry.EnvelopeSender,
			}
		default:
			return nil, fmt.Errorf("unknown history entry %T", entry)
		}
	}
	return written, nil
}

// manifestTime is written in UTC with milliseconds, such as
// "2026-12-06T14:03:22.418Z".
type manifestTime time.Time

func (t manifestTime) MarshalJSON() ([]byte, error) {
	return []byte(`"` + time.Time(t).UTC().Format("2006-01-02T15:04:05.000Z") + `"`), nil
}

// writeManifest writes the manifest for people as well as programs: indented
// with two spaces, ending in a line feed, and with <, >, and & as recorded.
// It encodes one message at a time, so the manifest of a large export is
// never held whole. The bytes are those of encoding the manifest at once.
func writeManifest(w io.Writer, m manifest) error {
	messages := m.Messages
	m.Messages = []manifestMessage{}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(m); err != nil {
		return fmt.Errorf("encode the manifest: %w", err)
	}
	if len(messages) == 0 {
		_, err := w.Write(buffer.Bytes())
		return err
	}
	// Messages is the last field, so its empty list ends the document.
	head, ok := bytes.CutSuffix(buffer.Bytes(), []byte("[]\n}\n"))
	if !ok {
		return fmt.Errorf("the manifest doesn't end with its list of messages: %q", buffer.Bytes())
	}
	if _, err := w.Write(head); err != nil {
		return err
	}

	// A message sits two levels in: four spaces before its braces and six
	// before its fields.
	encoder.SetIndent("    ", "  ")
	before := "[\n    "
	for _, message := range messages {
		buffer.Reset()
		if err := encoder.Encode(message); err != nil {
			return fmt.Errorf("encode message %d in the manifest: %w", message.MessageID, err)
		}
		if _, err := io.WriteString(w, before); err != nil {
			return err
		}
		if _, err := w.Write(bytes.TrimSuffix(buffer.Bytes(), []byte("\n"))); err != nil {
			return err
		}
		before = ",\n    "
	}
	_, err := io.WriteString(w, "\n  ]\n}\n")
	return err
}
