package web

import (
	"context"
	"encoding/csv"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
	"github.com/maltehedderich/mailarkiv/internal/identity"
)

// accessCSVHeader names the file's columns. An action about several messages
// takes a row for each, with the same record_id. messages says how many
// messages it was about, also when the file is about only one of them.
var accessCSVHeader = []string{
	"record_id", "recorded_at_utc", "actor", "account_email", "action", "outcome", "message_id", "messages",
	"about_account_email", "source_type", "source_id", "source_name",
}

// downloadAccessRecords answers GET /api/access-log/csv, with the list's
// filters, with every record from before this request, newest first.
func downloadAccessRecords(s *server, w http.ResponseWriter, r *http.Request) {
	if !s.accessLogReadable(w) {
		return
	}
	filter, ok := parseAccessFilter(w, r)
	if !ok {
		return
	}
	// The server's 30 second WriteTimeout started when the headers were read.
	if !s.setWriteDeadline(w, r, transferStall) {
		return
	}
	accounts, err := s.identity.Accounts(r.Context())
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	entries, err := s.accessLog.Records.Older(r.Context(), filter, requestRecord(r).ID())
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}

	header := w.Header()
	header.Set("Content-Type", "text/csv; charset=utf-8")
	header.Set("Content-Disposition", `attachment; filename="mailarkiv-access-log.csv"`)
	w.WriteHeader(http.StatusOK)
	// A failed flush means the client left, and the first write reports that.
	controller := http.NewResponseController(w)
	_ = controller.Flush()

	sink := &stallWriter{body: w, controller: controller}
	if err := s.writeAccessCSV(r.Context(), sink, filter, entries, accounts); err != nil {
		// Unless the client left, reading the catalog failed.
		if !sink.failed && r.Context().Err() == nil {
			s.logFailure(r, err)
		}
		// The headers are out, so no status can report this. Ending the
		// connection makes the client see a broken transfer, not a short file.
		panic(http.ErrAbortHandler)
	}
}

// writeAccessCSV writes entries, and then every older record that matches.
func (s *server) writeAccessCSV(ctx context.Context, sink io.Writer, filter accesslog.Filter, entries []accesslog.Entry, accounts []identity.Account) error {
	// Without this mark, Excel takes the file for the system's old encoding.
	if _, err := io.WriteString(sink, "\ufeff"); err != nil {
		return err
	}
	out := csv.NewWriter(sink)
	if err := out.Write(accessCSVHeader); err != nil {
		return err
	}
	for len(entries) > 0 {
		items, err := s.encodeAccessRecords(ctx, entries, accounts)
		if err != nil {
			return err
		}
		for i, item := range items {
			ids, err := s.accessCSVMessages(ctx, filter, entries[i])
			if err != nil {
				return err
			}
			for _, id := range ids {
				if err := out.Write(accessCSVRow(item, entries[i].At, id)); err != nil {
					return err
				}
			}
		}
		if entries, err = s.accessLog.Records.Older(ctx, filter, entries[len(entries)-1].ID); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

// accessCSVMessages returns the messages that a record takes a row for, or 0
// alone for a record about none. A file about one message leaves out what else
// was exported or deleted with it.
func (s *server) accessCSVMessages(ctx context.Context, filter accesslog.Filter, entry accesslog.Entry) ([]int64, error) {
	switch {
	case filter.MessageID != 0:
		return []int64{filter.MessageID}, nil
	case entry.Messages == 0:
		return []int64{0}, nil
	case entry.MessageID != nil:
		return []int64{*entry.MessageID}, nil
	default:
		return s.accessLog.Records.Messages(ctx, entry.ID)
	}
}

func accessCSVRow(item accessRecordJSON, at time.Time, messageID int64) []string {
	number := func(n int64) string {
		if n == 0 {
			return ""
		}
		return strconv.FormatInt(n, 10)
	}
	text := func(s *string) string {
		if s == nil {
			return ""
		}
		return csvText(*s)
	}
	row := []string{
		// A form that spreadsheets read as a time. They don't read a zone.
		number(item.ID), at.UTC().Format(time.DateTime), item.Actor, text(item.AccountEmail), item.Action, item.Outcome,
		number(messageID), strconv.Itoa(item.Messages), text(item.AboutAccountEmail), "", "", "",
	}
	if source := item.Source; source != nil {
		row[9], row[10], row[11] = source.Type, number(source.ID), text(source.Name)
	}
	return row
}

// csvText keeps a spreadsheet from running a name that someone chose as a
// formula. An apostrophe in front marks it as text.
func csvText(value string) string {
	if value != "" && strings.ContainsRune("=+-@\t\r", rune(value[0])) {
		return "'" + value
	}
	return value
}
