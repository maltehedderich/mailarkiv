package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/export"
)

// exportJSON is an export's record as the API writes it.
type exportJSON struct {
	ID          string        `json:"id"`
	FileName    string        `json:"file_name"`
	FileAddress string        `json:"file_address"`
	StartedAt   string        `json:"started_at"`
	State       string        `json:"state"`
	Selected    int           `json:"selected"`
	Done        int           `json:"done"`
	Exported    int           `json:"exported"`
	LeftOut     []leftOutJSON `json:"left_out"`
	BytesSent   int64         `json:"bytes_sent"`
	// Reason is null unless the export stopped or didn't start.
	Reason *string `json:"reason"`
}

type leftOutJSON struct {
	ID     int64  `json:"id"`
	Reason string `json:"reason"`
}

func encodeExport(view export.View) exportJSON {
	leftOut := make([]leftOutJSON, len(view.LeftOut))
	for i, message := range view.LeftOut {
		leftOut[i] = leftOutJSON{ID: message.MessageID, Reason: message.Reason.String()}
	}
	var reason *string
	if name := view.Reason.String(); name != "" {
		reason = &name
	}
	return exportJSON{
		ID:          view.ID,
		FileName:    view.FileName,
		FileAddress: "/api/exports/" + view.ID + "/file",
		StartedAt:   formatTime(view.StartedAt),
		State:       view.State.String(),
		Selected:    view.Selected,
		Done:        view.Done,
		Exported:    view.Exported,
		LeftOut:     leftOut,
		BytesSent:   view.BytesSent,
		Reason:      reason,
	}
}

func writeExport(w http.ResponseWriter, status int, view export.View) {
	writeJSON(w, status, struct {
		Export exportJSON `json:"export"`
	}{encodeExport(view)})
}

// exportRequest is the POST's body. message_ids stays raw, so each entry's
// spelling can be checked before it becomes a number.
type exportRequest struct {
	MessageIDs json.RawMessage `json:"message_ids"`
}

// parseMessageIDs applies the selection's rules in a fixed order and returns
// the IDs, or the error code of the first rule broken.
func parseMessageIDs(raw json.RawMessage) ([]int64, string) {
	var entries []json.RawMessage
	if len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, &entries) != nil {
		return nil, "bad_message_id"
	}
	switch {
	case len(entries) == 0:
		return nil, "no_messages"
	case len(entries) > export.MaxMessages:
		return nil, "too_many_messages"
	}
	ids := make([]int64, len(entries))
	for i, entry := range entries {
		if !positiveInt.Match(entry) {
			return nil, "bad_message_id"
		}
		id, err := strconv.ParseInt(string(entry), 10, 64)
		if err != nil {
			return nil, "bad_message_id"
		}
		ids[i] = id
	}
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			return nil, "repeated_message_id"
		}
		seen[id] = true
	}
	return ids, ""
}

// startExport answers POST /api/exports. A body that breaks a rule is
// refused before anything is read from the catalog, and nothing is logged.
func startExport(s *server, w http.ResponseWriter, r *http.Request) {
	request, ok := decodeBody[exportRequest](w, r, export.MaxBody)
	if !ok {
		return
	}
	ids, code := parseMessageIDs(request.MessageIDs)
	if code != "" {
		writeError(w, http.StatusBadRequest, code)
		return
	}

	started, err := s.exports.Start(r.Context(), signedInSession(r), ids)
	if unknown, ok := errors.AsType[*archive.UnknownMessagesError](err); ok {
		// The browser removes these from its selection and asks again, so
		// a deletion it missed never exports a silent subset.
		writeJSON(w, http.StatusConflict, struct {
			Error string  `json:"error"`
			IDs   []int64 `json:"removed_ids"`
		}{"unknown_message", unknown.IDs})
		return
	}
	if unavailable, ok := errors.AsType[*export.UnavailableError](err); ok {
		s.writeUnavailable(w, r, unavailable.Messages)
		return
	}
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	writeExport(w, http.StatusCreated, started.View())
}

// writeUnavailable names each message whose original failed the check
// before the download, as a list row, so the page can name it the way the
// list does.
func (s *server) writeUnavailable(w http.ResponseWriter, r *http.Request, unavailable []archive.Unavailable) {
	ids := make([]int64, len(unavailable))
	for i, message := range unavailable {
		ids[i] = message.MessageID
	}
	messages, err := s.archive.Rows(r.Context(), ids)
	if err == nil && len(messages) != len(ids) {
		err = fmt.Errorf("read %d of %d rows", len(messages), len(ids))
	}
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	rows, err := s.encodeMessages(r.Context(), messages)
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}

	type failed struct {
		Reason string      `json:"reason"`
		Row    messageJSON `json:"row"`
	}
	answer := struct {
		Error    string   `json:"error"`
		Messages []failed `json:"messages"`
	}{Error: "originals_unavailable", Messages: make([]failed, len(rows))}
	for i, row := range rows {
		answer.Messages[i] = failed{Reason: unavailable[i].Category.String(), Row: row}
	}
	writeJSON(w, http.StatusConflict, answer)
}

// readExport answers GET /api/exports/{id}. Any signed-in administrator may
// read any export whose ID they have.
func readExport(s *server, w http.ResponseWriter, r *http.Request) {
	view, ok := s.exports.View(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	writeExport(w, http.StatusOK, view)
}

// downloadExport answers GET /api/exports/{id}/file with the export's ZIP
// file, once, to the session that started it. The length isn't known until
// the last original has passed its check, so the answer is chunked, and a
// failure after the headers ends the connection before the last chunk.
func downloadExport(s *server, w http.ResponseWriter, r *http.Request) {
	// A browser sends this header. A request from another site, or one the
	// user typed into the address bar, didn't come from MailArkiv's page.
	switch r.Header.Get("Sec-Fetch-Site") {
	case "cross-site", "same-site", "none":
		writeError(w, http.StatusForbidden, "cross_origin")
		return
	}

	// The server's 30 second WriteTimeout started when the headers were read.
	if !s.setWriteDeadline(w, r, export.NoProgress) {
		return
	}
	// Named before the claim, so a refusal leaves the export claimable. The
	// record then also names messages that the file leaves out.
	id, key := r.PathValue("id"), signedInSession(r).Key
	ids, err := s.exports.Selected(id, key)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if !s.recordMessages(w, r, ids) {
		return
	}
	claimed, err := s.exports.Claim(id, key)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}

	header := w.Header()
	header.Set("Content-Type", "application/zip")
	header.Set("Content-Disposition", `attachment; filename="`+claimed.FileName()+`"`)
	w.WriteHeader(http.StatusOK)
	// A failed flush means the client left, and the first write reports that.
	controller := http.NewResponseController(w)
	_ = controller.Flush()

	if err := s.exports.Send(r.Context(), claimed, exportConn{body: w, controller: controller}); err != nil {
		// The headers are out, so no status can report this. Ending the
		// connection makes the client see a broken transfer, not a short file.
		panic(http.ErrAbortHandler)
	}
}

// exportConn is the response as an export.Conn. It hides the response's
// ReadFrom, which would send a whole entry with no deadline in between.
type exportConn struct {
	body       http.ResponseWriter
	controller *http.ResponseController
}

func (c exportConn) Write(p []byte) (int, error)        { return c.body.Write(p) }
func (c exportConn) Flush() error                       { return c.controller.Flush() }
func (c exportConn) SetWriteDeadline(t time.Time) error { return c.controller.SetWriteDeadline(t) }
