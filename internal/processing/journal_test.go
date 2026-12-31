package processing

import (
	"context"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// journaledSummary is the row of the message inside each good report.
func journaledSummary(unwrapped bool) *archive.Summary {
	return &archive.Summary{
		SenderName: typed("Greta Sommer"), SenderAddress: typed("greta@example.test"),
		Subject: typed("Angebot Werkhalle"), DateHeader: typed("Tue, 10 Nov 2026 16:42:00 +0000"),
		HasAttachments: true, Unwrapped: unwrapped,
	}
}

// reportSummary is the row of a report that shows as received.
func reportSummary(subject string, hasAttachments bool) *archive.Summary {
	return &archive.Summary{
		SenderName: typed("Journal"), SenderAddress: typed("journaling@example.test"),
		Subject: &subject, DateHeader: typed("Wed, 11 Nov 2026 08:05:00 +0000"), HasAttachments: hasAttachments,
	}
}

func (f *processingFixture) assertResult(id int64, state string, summary *archive.Summary, listDate time.Time, problems ...storedProblem) {
	f.t.Helper()
	if got := f.processing(id).state; got != state {
		f.t.Errorf("state %s, want %s", got, state)
	}
	row := f.row(id)
	if !reflect.DeepEqual(row.Summary, summary) {
		f.t.Errorf("summary %+v, want %+v", row.Summary, summary)
	}
	if !row.ListDate.Equal(listDate) {
		f.t.Errorf("list date %s, want %s", row.ListDate, listDate)
	}
	if got := f.problems(id); !reflect.DeepEqual(got, problems) {
		f.t.Errorf("problems %s, want %s", describeProblems(got), describeProblems(problems))
	}
}

var (
	journaledDate = time.Date(2026, 11, 10, 16, 42, 0, 0, time.UTC)
	reportDate    = time.Date(2026, 11, 11, 8, 5, 0, 0, time.UTC)
)

func TestImportedReport(t *testing.T) {
	malformed := storedProblem{kind: "malformed_journal_report"}
	tests := []struct {
		fixture  string
		state    string
		summary  *archive.Summary
		listDate time.Time
		problems []storedProblem
	}{
		{"journaled.eml", "processed", journaledSummary(false), journaledDate, nil},
		{"exchange.eml", "processed", journaledSummary(true), journaledDate, nil},
		{"workmail.eml", "processed", journaledSummary(true), journaledDate, nil},
		{"unknown-line.eml", "processed_with_problems", journaledSummary(true), journaledDate,
			[]storedProblem{{kind: "unknown_envelope_line"}}},
		{"no-message.eml", "processed_with_problems", reportSummary("Journalbericht ohne Nachricht", false), reportDate,
			[]storedProblem{malformed}},
		{"two-messages.eml", "processed_with_problems", reportSummary("Journalbericht mit zwei Nachrichten", true), reportDate,
			[]storedProblem{malformed}},
		{"unreadable-envelope.eml", "processed_with_problems", reportSummary("Journalbericht ohne Absenderzeile", true), reportDate,
			[]storedProblem{malformed}},
	}
	f := newProcessingFixture(t)
	ids := make([]int64, len(tests))
	for i, tt := range tests {
		ids[i] = f.importBytes(journalFixture(t, tt.fixture)).Message.ID
	}
	f.runOnce(f.processor)
	for i, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			f.t = t
			f.assertResult(ids[i], tt.state, tt.summary, tt.listDate, tt.problems...)
		})
	}
}

// A report from a mail server marked as sending journal reports shows as the
// same bytes do when an administrator imports them. A message that isn't a
// report shows as any other.
func TestDeliveredReport(t *testing.T) {
	for _, tt := range []struct {
		fixture string
		report  bool
	}{
		{"exchange.eml", true},
		{"workmail.eml", true},
		{"journaled.eml", false},
	} {
		t.Run(tt.fixture, func(t *testing.T) {
			// SMTP sends every line ending as CR LF.
			original := testutil.CRLF(journalFixture(t, tt.fixture))
			delivery, reference := newProcessingFixture(t), newProcessingFixture(t)
			delivered := delivery.deliverBytes(original, true)
			imported := reference.importBytes(original).Message.ID
			delivery.runOnce(delivery.processor)
			reference.runOnce(reference.processor)

			delivery.assertResult(delivered, "processed", journaledSummary(tt.report), journaledDate)
			got, want := delivery.shown(delivered), reference.shown(imported)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the delivered message shows as %+v, want %+v", got, want)
			}
			if (got.Parsed.Envelope != nil) != tt.report {
				t.Errorf("the delivered message has the envelope %+v, want one: %t", got.Parsed.Envelope, tt.report)
			}
			if got.Text == "" || len(got.Attachments) == 0 {
				t.Errorf("the delivered message shows as %+v, want its text and attachment", got)
			}
		})
	}
}

// Anyone can send a crafted report to an ordinary mailbox, or to a user of a
// mail server that delivers plain copies. It must not pass for archived mail,
// and a report that isn't trusted has nothing wrong with it.
func TestUntrustedReport(t *testing.T) {
	collected := func(f *processingFixture, report []byte) int64 { return f.collectBytes(report) }
	delivered := func(f *processingFixture, report []byte) int64 { return f.deliverBytes(testutil.CRLF(report), false) }
	for _, tt := range []struct {
		name    string
		fixture string
		arrive  func(f *processingFixture, report []byte) int64
		summary *archive.Summary
	}{
		{"collected", "exchange.eml", collected, reportSummary("Journalbericht Exchange", true)},
		{"collected", "no-message.eml", collected, reportSummary("Journalbericht ohne Nachricht", false)},
		{"delivered", "exchange.eml", delivered, reportSummary("Journalbericht Exchange", true)},
		{"delivered", "no-message.eml", delivered, reportSummary("Journalbericht ohne Nachricht", false)},
	} {
		t.Run(tt.name+" "+tt.fixture, func(t *testing.T) {
			f := newProcessingFixture(t)
			id := tt.arrive(f, journalFixture(t, tt.fixture))
			f.runOnce(f.processor)
			f.assertResult(id, "processed", tt.summary, reportDate)

			content, err := f.processor.Read(context.Background(), id, true, f.row(id).Summary.Unwrapped)
			if err != nil {
				t.Fatal(err)
			}
			if want := []Address{{Name: "Journal", Address: "journaling@example.test"}}; !slices.Equal(content.From, want) {
				t.Errorf("From %+v, want %+v", content.From, want)
			}
			if want := []Address{{Address: "archiv@example.test"}}; !slices.Equal(content.Recipients, want) {
				t.Errorf("recipients %+v, want %+v", content.Recipients, want)
			}
		})
	}
}

// The journal report setting of a mail server decides how the reports it
// already delivered show, and removing the server changes nothing.
func TestJournalSettingOfAMailServer(t *testing.T) {
	f := newProcessingFixture(t)
	journaled := testutil.CRLF(journalFixture(t, "journaled.eml"))
	id := f.deliverBytes(testutil.CRLF(journalFixture(t, "exchange.eml")), false)
	f.runOnce(f.processor)
	received := f.shown(id)
	if received.Summary.Unwrapped || received.Parsed.Envelope != nil || received.Attachments["2"] != string(journaled) {
		t.Fatalf("the report shows as %+v, want it as received, with the message inside it as an attachment", received)
	}

	f.markSMTPSource(true)
	if taken := f.runOnce(f.processor); taken != 1 {
		t.Fatalf("after marking the source, %d messages were read again, want 1", taken)
	}
	f.assertResult(id, "processed", journaledSummary(true), journaledDate)
	if got := f.shown(id); got.Parsed.Envelope == nil {
		t.Errorf("the report shows as %+v, want the message inside it with its envelope", got)
	}

	f.markSMTPSource(false)
	if taken := f.runOnce(f.processor); taken != 1 {
		t.Fatalf("after unmarking the source, %d messages were read again, want 1", taken)
	}
	if got := f.shown(id); !reflect.DeepEqual(got, received) {
		t.Errorf("the report shows as %+v, want it as received again: %+v", got, received)
	}

	f.markSMTPSource(true)
	f.runOnce(f.processor)
	unwrapped := f.shown(id)
	if _, err := f.db.Writer.Exec("UPDATE smtp_source SET removed_at = 1, address_key = NULL WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if taken := f.runOnce(f.processor); taken != 0 {
		t.Errorf("after the removal, %d messages were read again, want none", taken)
	}
	if got := f.shown(id); !got.Summary.Unwrapped || !reflect.DeepEqual(got, unwrapped) {
		t.Errorf("after the removal, the report shows as %+v, want no change from %+v", got, unwrapped)
	}
}

// shownMessage is everything that reads one message's original again after
// its result is recorded, with the row it must agree with.
type shownMessage struct {
	Summary  archive.Summary
	ListDate time.Time
	Parsed   Parsed
	Text     string
	HTML     string
	// Attachments holds the bytes at each position asked for.
	Attachments map[string]string
	Indexed     Content
}

func (f *processingFixture) shown(id int64) shownMessage {
	f.t.Helper()
	ctx := context.Background()
	viewer := NewViewer(f.archive, f.pool, slogDiscard())
	row := f.row(id)
	view, err := viewer.Content(ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	shown := shownMessage{Summary: *row.Summary, ListDate: row.ListDate, Parsed: *view.Parsed, Attachments: map[string]string{}}
	if shown.Text, err = viewer.Text(ctx, id); err != nil {
		f.t.Fatal(err)
	}
	if shown.HTML, err = viewer.HTML(ctx, id); err != nil && !errors.Is(err, ErrNoBody) {
		f.t.Fatal(err)
	}
	for _, position := range []string{"2", "3"} {
		var content strings.Builder
		err := viewer.Attachment(ctx, id, position, func(AttachmentFile) (io.Writer, error) { return &content, nil })
		if err == nil {
			shown.Attachments[position] = content.String()
		} else if !errors.Is(err, ErrNoAttachment) {
			f.t.Fatal(err)
		}
	}
	if shown.Indexed, err = f.processor.Read(ctx, id, true, row.Summary.Unwrapped); err != nil {
		f.t.Fatal(err)
	}
	return shown
}

// Between a change of trust and the new result, every reader still shows the
// earlier one. Otherwise the list would name one message and the page another.
func TestReadersFollowTheResult(t *testing.T) {
	const pdf = "--journaled-boundary\nContent-Type: application/pdf"
	const page = "--journaled-boundary\nContent-Type: text/html; charset=utf-8\n\n<p>Hallo Nora</p>\n"
	withHTML := func(name string) []byte {
		return []byte(strings.Replace(string(journalFixture(t, name)), pdf, page+pdf, 1))
	}
	f := newProcessingFixture(t)
	report := f.collectBytes(withHTML("exchange.eml"))
	alone := f.importBytes(withHTML("journaled.eml")).Message.ID
	f.runOnce(f.processor)

	received := f.shown(report)
	if received.Summary.Unwrapped || *received.Summary.Subject != "Journalbericht Exchange" ||
		*received.Parsed.Subject != "Journalbericht Exchange" || !strings.HasPrefix(received.Text, "Sender: buero@example.test") ||
		received.HTML != "" || received.Attachments["2"] != string(withHTML("journaled.eml")) ||
		*received.Indexed.Subject != "Journalbericht Exchange" {
		t.Fatalf("the collected report shows as %+v, want it as received", received)
	}

	f.importLater(report)
	if trusted, err := f.archive.Trusted(t.Context(), report); err != nil || !trusted {
		t.Fatalf("after the import, Trusted = %t, %v; want true", trusted, err)
	}
	if got := f.shown(report); !reflect.DeepEqual(got, received) {
		t.Errorf("before it is read again, the report shows as %+v, want %+v", got, received)
	}

	if taken := f.runOnce(f.processor); taken != 1 {
		t.Fatalf("reading again took %d messages, want 1", taken)
	}
	// Only the envelope sets it apart from the same message on its own.
	want := f.shown(alone)
	want.Summary.Unwrapped = true
	want.Parsed.Envelope = &Envelope{
		Sender: typed("buero@example.test"), OnBehalfOf: typed("leitung@example.test"),
		Recipients: []EnvelopeRecipient{
			{Type: "to", Address: "nora@example.test"},
			{Type: "to", Address: "tom@example.test", Redirection: &Redirection{Kind: "expanded", Address: "vertrieb@example.test"}},
			{Type: "cc", Address: "paul@example.test", Redirection: &Redirection{Kind: "forwarded", Address: "empfang@example.test"}},
			{Type: "bcc", Address: "revision@example.test"},
			{Type: "recipient", Address: "lager@example.test"},
		},
	}
	want.Indexed.From = append(want.Indexed.From, Address{Address: "buero@example.test"}, Address{Address: "leitung@example.test"})
	for _, address := range []string{
		"nora@example.test", "tom@example.test", "vertrieb@example.test", "paul@example.test",
		"empfang@example.test", "revision@example.test", "lager@example.test",
	} {
		want.Indexed.Recipients = append(want.Indexed.Recipients, Address{Address: address})
	}
	if want.HTML == "" || want.Attachments["3"] == "" {
		t.Fatalf("the journaled message alone shows as %+v, want an HTML body and an attachment at 3", want)
	}
	if got := f.shown(report); !reflect.DeepEqual(got, want) {
		t.Errorf("after it is read again, the report shows as %+v, want %+v", got, want)
	}
	f.assertIndexUpdates(report)
}
