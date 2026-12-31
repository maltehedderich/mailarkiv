package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
	"github.com/maltehedderich/mailarkiv/internal/intake"
)

// editSMTPWriteDeadline covers a change of the journal report setting. It
// queues each of the source's messages to be read again, which can take 2
// minutes with 5,000,000 of them.
const editSMTPWriteDeadline = 130 * time.Second

// smtpSourceRequest holds each field undecoded, so a field of the wrong type
// breaks only its own rule.
type smtpSourceRequest struct {
	Name           json.RawMessage `json:"name"`
	Networks       json.RawMessage `json:"networks"`
	JournalReports json.RawMessage `json:"journal_reports"`
}

// addSMTPSource answers POST /api/sources/smtp.
func addSMTPSource(s *server, w http.ResponseWriter, r *http.Request) {
	request, ok := decodeBody[smtpSourceRequest](w, r, maxSourceBody)
	if !ok {
		return
	}
	reports, ok := decodeJournalSetting(w, "journal_reports", request.JournalReports)
	if !ok {
		return
	}
	source, err := s.intake.Add(r.Context(), intake.SourceInput{
		Name:           decodeField[string](request.Name),
		Networks:       decodeField[[]string](request.Networks),
		JournalReports: reports != nil && *reports,
	})
	if err != nil {
		s.writeSMTPSourceError(w, r, err)
		return
	}
	s.recordResult(r, func(ctx context.Context, record *accesslog.Record) error {
		return record.SetSMTPSource(ctx, source.ID)
	})
	writeJSON(w, http.StatusCreated, newSMTPSourceDetailJSON(source))
}

// readSMTPSource answers GET /api/sources/smtp/{id}.
func readSMTPSource(s *server, w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	source, err := s.intake.Source(r.Context(), id)
	if err != nil {
		s.writeSMTPSourceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newSMTPSourceDetailJSON(source))
}

// editSMTPSource answers PATCH /api/sources/smtp/{id}. A field the request
// leaves out stays.
func editSMTPSource(s *server, w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	request, ok := decodeBody[smtpSourceRequest](w, r, maxSourceBody)
	if !ok {
		return
	}
	reports, ok := decodeJournalSetting(w, "journal_reports", request.JournalReports)
	if !ok || !s.setWriteDeadline(w, r, editSMTPWriteDeadline) {
		return
	}
	source, err := s.intake.Edit(r.Context(), id, intake.EditInput{
		Name:           optional[string](request.Name),
		Networks:       optional[[]string](request.Networks),
		JournalReports: reports,
	})
	if err != nil {
		s.writeSMTPSourceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newSMTPSourceDetailJSON(source))
}

// replaceSMTPAddress answers POST /api/sources/smtp/{id}/replace-address. It
// takes no body.
func replaceSMTPAddress(s *server, w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	source, err := s.intake.ReplaceAddress(r.Context(), id)
	if err != nil {
		s.writeSMTPSourceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newSMTPSourceDetailJSON(source))
}

// removeSMTPSource answers DELETE /api/sources/smtp/{id}.
func removeSMTPSource(s *server, w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(w, r)
	if !ok {
		return
	}
	if err := s.intake.Remove(r.Context(), id); err != nil {
		s.writeSMTPSourceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) writeSMTPSourceError(w http.ResponseWriter, r *http.Request, err error) {
	if invalid, ok := errors.AsType[*intake.InvalidFieldsError](err); ok {
		writeInvalidFields(w, invalid.Fields)
		return
	}
	switch {
	case errors.Is(err, intake.ErrOff):
		writeError(w, http.StatusConflict, "intake_off")
	case errors.Is(err, intake.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	default:
		s.writeInternalError(w, r, err)
	}
}

// smtpSourceJSON is a mail server's list entry. It leaves out the address,
// which works like a password.
type smtpSourceJSON struct {
	Type           string   `json:"type"`
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	Networks       []string `json:"networks"`
	JournalReports bool     `json:"journal_reports"`
	CreatedAt      string   `json:"created_at"`
	Archived       int      `json:"archived"`
	LastDeliveryAt *string  `json:"last_delivery_at"`
	Quiet          bool     `json:"quiet"`
}

type smtpSourceDetailJSON struct {
	smtpSourceJSON
	Address string               `json:"address"`
	Refused []waitingRefusalJSON `json:"refused"`
}

type waitingRefusalJSON struct {
	Reason string `json:"reason"`
	LastAt string `json:"last_at"`
}

func newSMTPSourceJSON(source intake.Source) smtpSourceJSON {
	networks := make([]string, len(source.Networks))
	for i, network := range source.Networks {
		networks[i] = network.String()
	}
	return smtpSourceJSON{
		Type:           "smtp",
		ID:             source.ID,
		Name:           source.Name,
		Networks:       networks,
		JournalReports: source.JournalReports,
		CreatedAt:      formatTime(source.CreatedAt),
		Archived:       source.Archived,
		LastDeliveryAt: optionalTime(source.LastDeliveryAt),
		Quiet:          source.QuietSince != nil,
	}
}

func newSMTPSourceDetailJSON(source intake.SourceDetails) smtpSourceDetailJSON {
	refused := make([]waitingRefusalJSON, len(source.Refused))
	for i, refusal := range source.Refused {
		refused[i] = waitingRefusalJSON{Reason: refusal.Reason.String(), LastAt: formatTime(refusal.LastAt)}
	}
	return smtpSourceDetailJSON{newSMTPSourceJSON(source.Source), source.Address, refused}
}
