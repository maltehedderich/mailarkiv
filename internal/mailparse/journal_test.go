package mailparse

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// to is a recipient on a To line without a redirection.
func to(address string) EnvelopeRecipient {
	return EnvelopeRecipient{Type: RecipientTo, Address: address}
}

func TestEnvelope(t *testing.T) {
	const sender = "Sender: sender@example.com\r\n"
	const recipient = "To: member@example.com\r\n"
	good := &Envelope{Sender: text("sender@example.com"), Recipients: []EnvelopeRecipient{to("member@example.com")}}
	tests := []struct {
		name, text string
		want       foundEnvelope
	}{
		{
			name: "the example of MS-XJRNL",
			text: "Sender: sender@example.com\r\n" +
				"Subject: Sample Message\r\n" +
				"Message-ID: <12345@example.com>\r\n" +
				"To: dl-to-member1@example.com, Expanded: dl-to@example.com\r\n" +
				"Cc: fwd@example.com, Forwarded: user@example.com\r\n" +
				"Bcc: dl-bcc-member@example.com, Expanded: dl-bcc@example.com\r\n" +
				"Recipient: user-unk@example.com\r\n",
			want: foundEnvelope{envelope: &Envelope{
				Sender: text("sender@example.com"),
				Recipients: []EnvelopeRecipient{
					{Type: "to", Address: "dl-to-member1@example.com", Redirection: &Redirection{Kind: "expanded", Address: "dl-to@example.com"}},
					{Type: "cc", Address: "fwd@example.com", Redirection: &Redirection{Kind: "forwarded", Address: "user@example.com"}},
					{Type: "bcc", Address: "dl-bcc-member@example.com", Redirection: &Redirection{Kind: "expanded", Address: "dl-bcc@example.com"}},
					{Type: "recipient", Address: "user-unk@example.com"},
				},
			}},
		},
		{
			name: "every line name in another order and letter case",
			text: "RECEIVED: 11/10/2026 4:42:01 PM\r\n" +
				"receivedutc: 11/10/2026 4:42:01 PM\r\n" +
				"Sent: 11/10/2026 4:42:00 PM\r\n" +
				"SentUtc: 11/10/2026 4:42:00 PM\r\n" +
				"Mailbox: mailbox@example.com\r\n" +
				"Label: Internal\r\n" +
				"recipient: r@example.com\r\n" +
				"BCC: b@example.com, EXPANDED: list@example.com\r\n" +
				"cc: c@example.com, forwarded: old@example.com\r\n" +
				"TO: t@example.com\r\n" +
				"message-id: <1@example.com>\r\n" +
				"SUBJECT: Hello: world\r\n" +
				"on-behalf-of: boss@example.com\r\n" +
				"sender: sender@example.com\r\n",
			want: foundEnvelope{envelope: &Envelope{
				Sender:     text("sender@example.com"),
				OnBehalfOf: text("boss@example.com"),
				Recipients: []EnvelopeRecipient{
					{Type: "recipient", Address: "r@example.com"},
					{Type: "bcc", Address: "b@example.com", Redirection: &Redirection{Kind: "expanded", Address: "list@example.com"}},
					{Type: "cc", Address: "c@example.com", Redirection: &Redirection{Kind: "forwarded", Address: "old@example.com"}},
					{Type: "to", Address: "t@example.com"},
				},
			}},
		},
		{
			name: "LF line endings, blank lines, and no final line ending",
			text: "\nSender: sender@example.com\n\n  \nTo: member@example.com",
			want: foundEnvelope{envelope: good},
		},
		{
			name: "angle brackets around whole addresses",
			text: "Sender: <sender@example.com>\r\n" +
				"On-Behalf-Of: <boss@example.com>\r\n" +
				"Cc: <new@example.com>, Forwarded: <old@example.com>\r\n" +
				"To: Anna <anna@example.com>\r\n",
			want: foundEnvelope{envelope: &Envelope{
				Sender:     text("sender@example.com"),
				OnBehalfOf: text("boss@example.com"),
				Recipients: []EnvelopeRecipient{
					{Type: "cc", Address: "new@example.com", Redirection: &Redirection{Kind: "forwarded", Address: "old@example.com"}},
					to("Anna <anna@example.com>"),
				},
			}},
		},
		{
			name: "<> as the sender and the on-behalf-of address",
			text: "Sender: <>\r\nOn-Behalf-Of: <>\r\n" + recipient,
			want: foundEnvelope{envelope: &Envelope{Recipients: []EnvelopeRecipient{to("member@example.com")}}},
		},
		{
			name: "nothing after Sender",
			text: "Sender:\r\n" + recipient,
			want: foundEnvelope{envelope: &Envelope{Recipients: []EnvelopeRecipient{to("member@example.com")}}},
		},
		{
			name: "X.500 names with commas",
			text: sender +
				"Bcc: [EX:/o=Example, Inc/ou=First/cn=Recipients/cn=member]\r\n" +
				"To: [EX:/o=Example, Inc/cn=member], Expanded: [EX:/o=Example, Inc/cn=list]\r\n",
			want: foundEnvelope{envelope: &Envelope{
				Sender: text("sender@example.com"),
				Recipients: []EnvelopeRecipient{
					{Type: "bcc", Address: "[EX:/o=Example, Inc/ou=First/cn=Recipients/cn=member]"},
					{Type: "to", Address: "[EX:/o=Example, Inc/cn=member]", Redirection: &Redirection{Kind: "expanded", Address: "[EX:/o=Example, Inc/cn=list]"}},
				},
			}},
		},
		{
			name: "folded lines",
			text: sender +
				"Subject: A long subject\r\n Bcc: that goes on\r\n" +
				"To: member@example.com,\r\n\tExpanded: list@example.com\r\n",
			want: foundEnvelope{envelope: &Envelope{
				Sender: text("sender@example.com"),
				Recipients: []EnvelopeRecipient{
					{Type: "to", Address: "member@example.com", Redirection: &Redirection{Kind: "expanded", Address: "list@example.com"}},
				},
			}},
		},
		{
			name: "an unknown name",
			text: sender + "Importance: High\r\n" + recipient,
			want: foundEnvelope{envelope: good, unknownLine: true},
		},
		{
			name: "a second Sender",
			text: sender + "Sender: other@example.com\r\n" + recipient,
			want: foundEnvelope{envelope: good, unknownLine: true},
		},
		{
			name: "a second Sender after an empty one",
			text: "Sender: <>\r\n" + sender + recipient,
			want: foundEnvelope{envelope: &Envelope{Recipients: []EnvelopeRecipient{to("member@example.com")}}, unknownLine: true},
		},
		{
			name: "a second On-Behalf-Of",
			text: sender + "On-Behalf-Of: boss@example.com\r\nOn-Behalf-Of: other@example.com\r\n" + recipient,
			want: foundEnvelope{envelope: &Envelope{
				Sender: text("sender@example.com"), OnBehalfOf: text("boss@example.com"),
				Recipients: []EnvelopeRecipient{to("member@example.com")},
			}, unknownLine: true},
		},
		{
			name: "a line without a colon",
			text: sender + "Subject\r\n" + recipient,
			want: foundEnvelope{envelope: good, unknownLine: true},
		},
		{
			name: "recipient lines without an address",
			text: sender + recipient + "Cc:\r\nBcc: <>\r\n",
			want: foundEnvelope{envelope: good, unknownLine: true},
		},
		{
			name: "a redirection without a recipient",
			text: sender + recipient + "Cc: , Expanded: list@example.com\r\n",
			want: foundEnvelope{envelope: good, unknownLine: true},
		},
		{
			name: "nothing after Expanded",
			text: sender + "To: member@example.com, Expanded:\r\n",
			want: foundEnvelope{envelope: good, unknownLine: true},
		},
		{
			name: "nothing after Forwarded",
			text: sender + "To: member@example.com, Forwarded: <>\r\n",
			want: foundEnvelope{envelope: good, unknownLine: true},
		},
		{name: "no Sender", text: recipient, want: foundEnvelope{}},
		{name: "no recipient", text: sender + "Subject: x\r\n", want: foundEnvelope{}},
		{name: "a recipient without an address only", text: sender + "To:\r\n", want: foundEnvelope{unknownLine: true}},
		{name: "nothing", text: "", want: foundEnvelope{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertEnvelope(t, parseEnvelope(tt.text), tt.want)
		})
	}

	// The limit falls inside the last address, and the half before it is an
	// address nobody wrote.
	t.Run("over 2,000,000 bytes", func(t *testing.T) {
		start := sender + recipient + "Subject: "
		last := "\r\nTo: cut-off@example.com\r\nTo: later@example.com\r\n"
		filler := strings.Repeat("a", 2_000_000-len(start)-len("\r\nTo: cut-off@ex"))
		assertEnvelope(t, parseEnvelope(start+filler+last), foundEnvelope{envelope: good, cut: true})
	})
}

func assertEnvelope(t *testing.T, got, want foundEnvelope) {
	t.Helper()
	if !reflect.DeepEqual(got.envelope, want.envelope) {
		t.Errorf("envelope %s, want %s", describe(got.envelope), describe(want.envelope))
	}
	if got.unknownLine != want.unknownLine || got.cut != want.cut {
		t.Errorf("unknown line %t and cut %t, want %t and %t", got.unknownLine, got.cut, want.unknownLine, want.cut)
	}
}

func journalFixture(t *testing.T, name string) []byte {
	t.Helper()
	original, err := os.ReadFile(filepath.Join("testdata", "journal", name))
	if err != nil {
		t.Fatal(err)
	}
	return original
}

const goodEnvelope = "Content-Type: text/plain; charset=utf-8\r\n\r\nSender: sender@example.com\r\nTo: member@example.com"

// attachedMessage is a report's part that holds message.
func attachedMessage(message []byte) string {
	return "Content-Type: message/rfc822\r\n\r\n" + string(message)
}

// journalReport is a multipart message of parts with one more header line.
func journalReport(headerLine string, parts ...string) []byte {
	lines := []string{
		"From: journal@example.test", "Subject: Report", headerLine,
		"MIME-Version: 1.0", `Content-Type: multipart/mixed; boundary="report"`, "",
	}
	for _, part := range parts {
		lines = append(lines, "--report", part)
	}
	return crlf(append(lines, "--report--", "")...)
}

func TestReportOutcomes(t *testing.T) {
	inner := crlf("From: anna@example.com", "Subject: Inside", "", "Hello")
	for _, marker := range []string{"X-MS-Journal-Report:", "X-WM-Journal-Report:"} {
		t.Run(marker, func(t *testing.T) {
			testReportOutcomes(t, marker, inner)
		})
	}
}

func testReportOutcomes(t *testing.T, marker string, inner []byte) {
	malformed := Problem{Kind: MalformedJournalReport}
	manyParts := []string{goodEnvelope, attachedMessage(inner)}
	for range 999 {
		manyParts = append(manyParts, "Content-Type: application/octet-stream\r\n\r\nx")
	}
	// Each level opens a multipart whose first part is the next level.
	deep := "Content-Type: text/plain\r\n\r\nDeep"
	for range 20 {
		boundary := strings.Repeat("d", strings.Count(deep, "Content-Type"))
		deep = `Content-Type: multipart/mixed; boundary="` + boundary + `-"` + "\r\n\r\n--" + boundary + "-\r\n" + deep + "\r\n--" + boundary + "---"
	}

	// Each of these shows as received, with these problems.
	received := []struct {
		name     string
		original []byte
		want     []Problem
	}{
		{"1,001 parts", journalReport(marker, manyParts...), []Problem{
			{Position: "1001", DeclaredType: "application/octet-stream", Kind: TooManyParts}, malformed,
		}},
		{"21 levels", journalReport(marker, goodEnvelope, attachedMessage(inner), deep), []Problem{
			{Position: "3" + strings.Repeat(".1", 20), DeclaredType: "text/plain", Kind: NestedTooDeeply}, malformed,
		}},
		{"no attached message", journalReport(marker, goodEnvelope), []Problem{malformed}},
		{"not a multipart", crlf("From: journal@example.test", marker, "", "Sender: a@example.com", "To: b@example.com", ""), []Problem{malformed}},
		{"two attached messages", journalReport(marker, goodEnvelope, attachedMessage(inner), attachedMessage(inner)), []Problem{malformed}},
		{"no text", journalReport(marker, attachedMessage(inner)), []Problem{malformed}},
		{"only HTML text", journalReport(marker, strings.Replace(goodEnvelope, "text/plain", "text/html", 1), attachedMessage(inner)), []Problem{malformed}},
		{"an envelope without a Sender", journalReport(marker, "Content-Type: text/plain\r\n\r\nTo: b@example.com", attachedMessage(inner)), []Problem{malformed}},
		{"an envelope without a recipient", journalReport(marker, "Content-Type: text/plain\r\n\r\nSender: a@example.com", attachedMessage(inner)), []Problem{malformed}},
		{"the first text isn't the envelope", journalReport(marker, "Content-Type: text/plain\r\n\r\nHello", goodEnvelope, attachedMessage(inner)), []Problem{malformed}},
		{"an attached message whose header can't be read", journalReport(marker, goodEnvelope,
			attachedMessage(crlf("This line is not a header", "From: anna@example.com", "", "Hello"))), []Problem{malformed}},
		{"an empty attached message", journalReport(marker, goodEnvelope, attachedMessage(nil)), []Problem{malformed}},
		{"an attached message with a boundary of its own", journalReport(marker, goodEnvelope,
			"Content-Type: message/rfc822; boundary=x\r\n\r\nSubject: Inside\r\n\r\n--x\r\nContent-Type: text/plain\r\n\r\nHello\r\n--x--"), []Problem{malformed}},
	}
	for _, tt := range received {
		t.Run(tt.name, func(t *testing.T) {
			want := Read(tt.original, false)
			for _, problem := range want.Problems {
				if problem.Kind == MalformedJournalReport || problem.Kind == UnknownEnvelopeLine {
					t.Errorf("without unwrap, it has the problem %s", problem.Kind)
				}
			}
			got := Read(tt.original, true)
			if !reflect.DeepEqual(got.Problems, tt.want) {
				t.Errorf("problems %s, want %s", describe(got.Problems), describe(tt.want))
			}
			want.Problems = tt.want
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Read gave %s, want it as received: %s", describe(got), describe(want))
			}
		})
	}

	unmarked := []struct {
		name     string
		original []byte
	}{
		{"no marker", journalReport("X-Other: 1", goodEnvelope, attachedMessage(inner))},
		{"a marker in a part's header", journalReport("X-Other: 1", marker+"\r\n"+goodEnvelope, marker+"\r\n"+attachedMessage(inner))},
	}
	for _, tt := range unmarked {
		t.Run(tt.name, func(t *testing.T) {
			got, want := Read(tt.original, true), Read(tt.original, false)
			if !reflect.DeepEqual(got, want) || got.Problems != nil || *got.Subject != "Report" {
				t.Errorf("Read gave %s, want it as received without problems", describe(got))
			}
		})
	}

	// Each of these shows the journaled message, with these problems.
	goodText := strings.TrimPrefix(goodEnvelope, "Content-Type: text/plain; charset=utf-8\r\n\r\n")
	shown := []struct {
		name     string
		original []byte
		want     []Problem
	}{
		{"a good report", journalReport(marker, goodEnvelope, attachedMessage(inner)), nil},
		{"a lowercase marker with a value", journalReport(strings.ToLower(marker)+" yes", goodEnvelope, attachedMessage(inner)), nil},
		{"the parts in another order", journalReport(marker, attachedMessage(inner), goodEnvelope), nil},
		{"another part", journalReport(marker, goodEnvelope, attachedMessage(inner), "Content-Type: application/pdf\r\n\r\nx"), nil},
		{"an envelope marked as an attachment", journalReport(marker,
			"Content-Type: text/plain; charset=utf-8; name=\"envelope.txt\"\r\nContent-Disposition: attachment\r\n\r\n"+goodText, attachedMessage(inner)), nil},
		{"a message in base64", journalReport(marker, goodEnvelope,
			"Content-Type: message/rfc822\r\nContent-Transfer-Encoding: base64\r\n\r\n"+base64.StdEncoding.EncodeToString(inner)), nil},
		{"an unknown line", journalReport(marker, goodEnvelope+"\r\nImportance: High", attachedMessage(inner)),
			[]Problem{{Kind: UnknownEnvelopeLine}}},
		{"a problem in the report's own part", journalReport(marker, strings.Replace(goodEnvelope, "utf-8", "x-unknown", 1), attachedMessage(inner)),
			[]Problem{{Kind: UnknownCharset}}},
		{"a report that was cut short", []byte(strings.TrimSuffix(string(journalReport(marker, goodEnvelope, attachedMessage(inner))), "\r\n--report--\r\n")),
			[]Problem{{Kind: CutShort}}},
	}
	want := Read(inner, false)
	want.Envelope = &Envelope{Sender: text("sender@example.com"), Recipients: []EnvelopeRecipient{to("member@example.com")}}
	for _, tt := range shown {
		t.Run(tt.name, func(t *testing.T) {
			got := Read(tt.original, true)
			want.Problems = tt.want
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Read gave %s, want %s", describe(got), describe(want))
			}
			asReceived := Read(tt.original, false)
			if asReceived.Envelope != nil || *asReceived.Subject != "Report" {
				t.Errorf("without unwrap, Read gave %s, want it as received", describe(asReceived))
			}
		})
	}

	// Both messages have a From that isn't an address list, and the envelope
	// passes the limit in a part the report doesn't show as its body.
	t.Run("problems of both messages", func(t *testing.T) {
		report := string(journalReport(marker,
			"Content-Type: text/plain; name=\"envelope.txt\"\r\n\r\n"+goodText+"\r\nSubject: "+strings.Repeat("a", MaxBody),
			attachedMessage(crlf("From: a <", "Subject: Inside", "Content-Type: text/plain; charset=x-unknown", "", "K\xf6ln"))))
		got := Read([]byte(strings.Replace(report, "From: journal@example.test", "From: j <", 1)), true)
		want := []Problem{
			{Kind: MalformedHeader},
			{Position: "1", DeclaredType: "text/plain", Kind: UnknownCharset},
			{Kind: BodyCut},
		}
		if got.Envelope == nil || !reflect.DeepEqual(got.Problems, want) {
			t.Errorf("envelope %s with problems %s, want one with %s", describe(got.Envelope), describe(got.Problems), describe(want))
		}
	})
}

// A journaled message gets the limits a message has on its own, whatever the
// report around it holds.
func TestJournaledMessageLimits(t *testing.T) {
	const marker = "X-MS-Journal-Report:"
	unwrapped := func(t *testing.T, message []byte) Message {
		t.Helper()
		got := Read(journalReport(marker, goodEnvelope, attachedMessage(message)), true)
		if got.Envelope == nil {
			t.Fatalf("Read gave %s, want the journaled message", describe(got.Problems))
		}
		return got
	}

	t.Run("1,000 parts", func(t *testing.T) {
		got := unwrapped(t, flatMessage(1_000, flatOptions{eol: "\r\n"}))
		if got.Problems != nil || len(got.Attachments) != 999 {
			t.Errorf("%d attachments with problems %s, want 999 and none", len(got.Attachments), describe(got.Problems))
		}
	})
	t.Run("1,001 parts", func(t *testing.T) {
		got := unwrapped(t, flatMessage(1_001, flatOptions{eol: "\r\n"}))
		want := []Problem{{Position: "1001", DeclaredType: "text/plain", Kind: TooManyParts}}
		if !reflect.DeepEqual(got.Problems, want) || len(got.Attachments) != 999 {
			t.Errorf("%d attachments with problems %s, want 999 and %s", len(got.Attachments), describe(got.Problems), describe(want))
		}
	})
	t.Run("20 levels", func(t *testing.T) {
		got := unwrapped(t, nestedMessage(20, "\r\n"))
		if got.Problems != nil || got.Plain == nil || got.Plain.Content != "Ganz unten" {
			t.Errorf("body %s with problems %s, want the text and none", describe(got.Plain), describe(got.Problems))
		}
	})
	t.Run("21 levels", func(t *testing.T) {
		got := unwrapped(t, nestedMessage(21, "\r\n"))
		want := []Problem{{Position: depthPosition(21), DeclaredType: "text/plain", Kind: NestedTooDeeply}}
		if !reflect.DeepEqual(got.Problems, want) || got.Plain != nil {
			t.Errorf("body %s with problems %s, want none and %s", describe(got.Plain), describe(got.Problems), describe(want))
		}
	})
	t.Run("a body over 2,000,000 bytes", func(t *testing.T) {
		got := unwrapped(t, crlf("From: anna@example.com", "Content-Type: text/plain; charset=utf-8", "", strings.Repeat("a", 2_000_001)))
		want := []Problem{{Position: "1", DeclaredType: "text/plain", Kind: BodyCut}}
		if !reflect.DeepEqual(got.Problems, want) || got.Plain == nil || len(got.Plain.Content) != 2_000_000 || !got.Plain.Truncated {
			t.Errorf("problems %s, want %s and a body of 2,000,000 bytes", describe(got.Problems), describe(want))
		}
	})
	t.Run("a report inside a report", func(t *testing.T) {
		inner := journalFixture(t, "exchange.eml")
		got := unwrapped(t, inner)
		if len(got.Attachments) != 1 || got.Attachments[0].Kind != KindMessage || got.Attachments[0].Position != "2" {
			t.Errorf("attachments %s, want the inner report's message at 2", describe(got.Attachments))
		}
		if want := (&Envelope{Sender: text("sender@example.com"), Recipients: []EnvelopeRecipient{to("member@example.com")}}); !reflect.DeepEqual(got.Envelope, want) {
			t.Errorf("envelope %s, want the outer report's %s", describe(got.Envelope), describe(want))
		}
		got.Envelope = nil
		if want := Read(inner, false); !reflect.DeepEqual(got, want) {
			t.Errorf("Read gave %s, want the inner report as received: %s", describe(got), describe(want))
		}
	})
}

// A journaled message reads as it does on its own, and unwrapping changes
// nothing for mail that isn't a report.
func TestJournaledMessageMatches(t *testing.T) {
	journaled := journalFixture(t, "journaled.eml")
	want := Read(journaled, false)
	if want.Problems != nil || want.Plain == nil || len(want.Attachments) != 1 {
		t.Fatalf("journaled.eml reads as %s", describe(want))
	}
	wantAttachment, wantBytes, _ := AttachmentContent(journaled, "2", false)
	wantEnvelope := &Envelope{
		Sender:     text("buero@example.test"),
		OnBehalfOf: text("leitung@example.test"),
		Recipients: []EnvelopeRecipient{
			{Type: "to", Address: "nora@example.test"},
			{Type: "to", Address: "tom@example.test", Redirection: &Redirection{Kind: "expanded", Address: "vertrieb@example.test"}},
			{Type: "cc", Address: "paul@example.test", Redirection: &Redirection{Kind: "forwarded", Address: "empfang@example.test"}},
			{Type: "bcc", Address: "revision@example.test"},
			{Type: "recipient", Address: "lager@example.test"},
		},
	}
	for _, name := range []string{"exchange.eml", "workmail.eml"} {
		t.Run(name, func(t *testing.T) {
			original := journalFixture(t, name)
			got := Read(original, true)
			if !reflect.DeepEqual(got.Envelope, wantEnvelope) {
				t.Errorf("envelope %s, want %s", describe(got.Envelope), describe(wantEnvelope))
			}
			got.Envelope = nil
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Read gave %s, want %s", describe(got), describe(want))
			}
			attachment, content, ok := AttachmentContent(original, "2", true)
			if !ok || !reflect.DeepEqual(attachment, wantAttachment) || string(content) != string(wantBytes) {
				t.Errorf("attachment 2 is %s with %q, want %s with %q", describe(attachment), content, describe(wantAttachment), wantBytes)
			}
		})
	}

	for _, folder := range []string{"plain", "malformed"} {
		paths, err := filepath.Glob(filepath.Join("testdata", folder, "*.eml"))
		if err != nil || len(paths) == 0 {
			t.Fatalf("found no messages in %s: %v", folder, err)
		}
		for _, path := range paths {
			t.Run(path, func(t *testing.T) {
				original, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				message, preview := ReadView(original, false)
				unwrappedMessage, unwrappedPreview := ReadView(original, true)
				if !reflect.DeepEqual(message, unwrappedMessage) || !reflect.DeepEqual(preview, unwrappedPreview) {
					t.Errorf("with unwrap %s, without %s", describe(unwrappedMessage), describe(message))
				}
			})
		}
	}
}
