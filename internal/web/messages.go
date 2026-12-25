package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/maltehedderich/mailarkiv/internal/archive"
)

// messageJSON is a message row as the contract writes it in the list, in
// search results, and in an import's answer.
type messageJSON struct {
	ID                    int64       `json:"id"`
	ContentHash           string      `json:"content_hash"`
	Size                  int64       `json:"size"`
	Processing            string      `json:"processing"`
	ListDate              string      `json:"list_date"`
	ListDateIsArchiveTime bool        `json:"list_date_is_archive_time"`
	Sender                *senderJSON `json:"sender"`
	Subject               *string     `json:"subject"`
	HasAttachments        bool        `json:"has_attachments"`
	ObservationCount      int         `json:"observation_count"`
	Latest                any         `json:"latest"`
}

// senderJSON is a row's sender. Name is nil when the sender gave none, and
// Address is nil when From wasn't a list of addresses.
type senderJSON struct {
	Name    *string `json:"name"`
	Address *string `json:"address"`
	More    int     `json:"more"`
}

func encodeRow(message archive.Message, latest any) messageJSON {
	row := messageJSON{
		ID:                    message.ID,
		ContentHash:           message.ContentHash,
		Size:                  message.Size,
		Processing:            message.Processing.String(),
		ListDate:              formatTime(message.ListDate),
		ListDateIsArchiveTime: message.ListDateIsArchiveTime,
		ObservationCount:      message.ObservationCount,
		Latest:                latest,
	}
	if summary := message.Summary; summary != nil {
		row.Subject = summary.Subject
		row.HasAttachments = summary.HasAttachments
		if summary.SenderName != nil || summary.SenderAddress != nil {
			row.Sender = &senderJSON{Name: summary.SenderName, Address: summary.SenderAddress, More: summary.MoreSenders}
		}
	}
	return row
}

type importEntryJSON struct {
	SourceType   string  `json:"source_type"`
	ObservedAt   string  `json:"observed_at"`
	AccountEmail string  `json:"account_email"`
	FileName     *string `json:"file_name"`
}

type collectionEntryJSON struct {
	SourceType string               `json:"source_type"`
	ObservedAt string               `json:"observed_at"`
	Source     collectionSourceJSON `json:"source"`
	Folder     string               `json:"folder"`
	ReceivedAt *string              `json:"received_at"`
}

type archiveImportEntryJSON struct {
	SourceType  string `json:"source_type"`
	ObservedAt  string `json:"observed_at"`
	SourceLabel string `json:"source_label"`
	ArchiveName string `json:"archive_name"`
	EntryPath   string `json:"entry_path"`
}

type deliveryEntryJSON struct {
	SourceType     string             `json:"source_type"`
	ObservedAt     string             `json:"observed_at"`
	Source         deliverySourceJSON `json:"source"`
	EnvelopeSender *string            `json:"envelope_sender"`
}

type deliverySourceJSON struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Removed bool   `json:"removed"`
}

type collectionSourceJSON struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	UserName string `json:"user_name"`
	Removed  bool   `json:"removed"`
}

// encodeMessages writes messages as the contract does, with one label lookup
// for all of them.
func (s *server) encodeMessages(ctx context.Context, messages []archive.Message) ([]messageJSON, error) {
	latest := make([]archive.Entry, len(messages))
	for i, message := range messages {
		latest[i] = message.Latest
	}
	entries, err := s.encodeEntries(ctx, latest)
	if err != nil {
		return nil, err
	}
	encoded := make([]messageJSON, len(messages))
	for i, message := range messages {
		encoded[i] = encodeRow(message, entries[i])
	}
	return encoded, nil
}

// encodeEntries writes history entries, taking the labels of collection
// entries from one call, and those of deliveries from another.
func (s *server) encodeEntries(ctx context.Context, entries []archive.Entry) ([]any, error) {
	var folderIDs, smtpSourceIDs []int64
	for _, entry := range entries {
		switch entry := entry.(type) {
		case archive.CollectionEntry:
			folderIDs = append(folderIDs, entry.FolderID)
		case archive.DeliveryEntry:
			smtpSourceIDs = append(smtpSourceIDs, entry.SourceID)
		}
	}
	labels, err := s.collect.Labels(ctx, folderIDs)
	if err != nil {
		return nil, err
	}
	smtpLabels, err := s.intake.Labels(ctx, smtpSourceIDs)
	if err != nil {
		return nil, err
	}

	encoded := make([]any, len(entries))
	for i, entry := range entries {
		switch entry := entry.(type) {
		case archive.ImportEntry:
			encoded[i] = importEntryJSON{
				SourceType:   "manual_import",
				ObservedAt:   formatTime(entry.ObservedAt),
				AccountEmail: entry.AccountEmail,
				FileName:     entry.FileName,
			}
		case archive.CollectionEntry:
			label, ok := labels[entry.FolderID]
			if !ok {
				return nil, fmt.Errorf("folder %d has no label", entry.FolderID)
			}
			encoded[i] = collectionEntryJSON{
				SourceType: "imap_collection",
				ObservedAt: formatTime(entry.ObservedAt),
				Source: collectionSourceJSON{
					ID:       label.Source.ID,
					Name:     label.Source.Name,
					Host:     label.Source.Host,
					UserName: label.Source.UserName,
					Removed:  label.Source.Removed,
				},
				Folder:     label.Folder,
				ReceivedAt: optionalTime(entry.ReceivedAt),
			}
		case archive.ArchiveImportEntry:
			encoded[i] = archiveImportEntryJSON{
				SourceType:  "archive_import",
				ObservedAt:  formatTime(entry.ObservedAt),
				SourceLabel: entry.SourceLabel,
				ArchiveName: entry.ArchiveName,
				EntryPath:   entry.EntryPath,
			}
		case archive.DeliveryEntry:
			label, ok := smtpLabels[entry.SourceID]
			if !ok {
				return nil, fmt.Errorf("SMTP source %d has no label", entry.SourceID)
			}
			encoded[i] = deliveryEntryJSON{
				SourceType:     "smtp_delivery",
				ObservedAt:     formatTime(entry.ObservedAt),
				Source:         deliverySourceJSON{ID: entry.SourceID, Name: label.Name, Removed: label.Removed},
				EnvelopeSender: entry.EnvelopeSender,
			}
		default:
			return nil, fmt.Errorf("unknown entry %T", entry)
		}
	}
	return encoded, nil
}

// listMessages answers GET /api/messages?page=N. A page past the end has no
// items and the real total, so the client can move to the last page.
func listMessages(s *server, w http.ResponseWriter, r *http.Request) {
	writePage(s, w, r, s.archive.List)
}

// listProcessingProblems answers GET /api/processing-problems?page=N as
// listMessages does, with only the messages processed with problems or that
// couldn't be read.
func listProcessingProblems(s *server, w http.ResponseWriter, r *http.Request) {
	writePage(s, w, r, s.archive.ProblemList)
}

// writePage reads the query's page from list and writes it.
func writePage(s *server, w http.ResponseWriter, r *http.Request, list func(context.Context, int) (archive.Page, error)) {
	page := 1
	if values, given := r.URL.Query()["page"]; given {
		if len(values) != 1 || !positiveInt.MatchString(values[0]) {
			writeError(w, http.StatusBadRequest, "bad_page")
			return
		}
		number, err := strconv.Atoi(values[0])
		if err != nil {
			// Only a number too large for an int gets here.
			writeError(w, http.StatusBadRequest, "bad_page")
			return
		}
		page = number
	}

	listed, err := list(r.Context(), page)
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	items, err := s.encodeMessages(r.Context(), listed.Items)
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Items    []messageJSON `json:"items"`
		Page     int           `json:"page"`
		PageSize int           `json:"page_size"`
		Total    int           `json:"total"`
	}{items, page, archive.PageSize, listed.Total})
}

// readHistory answers GET /api/messages/{id} with the full content hash and
// every entry, newest first.
func readHistory(s *server, w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	history, err := s.archive.History(r.Context(), id)
	if errors.Is(err, archive.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	observations, err := s.encodeEntries(r.Context(), history.Entries)
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		ID           int64  `json:"id"`
		ContentHash  string `json:"content_hash"`
		Size         int64  `json:"size"`
		Observations []any  `json:"observations"`
	}{history.ID, history.ContentHash, history.Size, observations})
}
