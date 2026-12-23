package mailparse

import (
	"net/textproto"
	"regexp"
	"slices"
	"strings"
)

// journalMarkers are the header fields that make a message a journal report:
// Exchange's and AWS WorkMail's. Their value can be empty.
var journalMarkers = []string{"X-MS-Journal-Report", "X-WM-Journal-Report"}

// Envelope is what a journal report's text says about who sent and received
// the message attached to it. The format is MS-XJRNL. Values are as written,
// without angle brackets, and needn't be email addresses.
type Envelope struct {
	// Sender is nil when the report gives none, as for a system message.
	Sender     *string `json:"sender,omitempty"`
	OnBehalfOf *string `json:"on_behalf_of,omitempty"`
	// Recipients holds at least one, in the report's order.
	Recipients []EnvelopeRecipient `json:"recipients"`
}

// RecipientType is an envelope recipient type's wire word.
type RecipientType string

const (
	RecipientTo  RecipientType = "to"
	RecipientCc  RecipientType = "cc"
	RecipientBcc RecipientType = "bcc"
	// RecipientUnknown is one whose type the mail server couldn't tell.
	RecipientUnknown RecipientType = "recipient"
)

// EnvelopeRecipient is one address the message was delivered to.
type EnvelopeRecipient struct {
	Type    RecipientType `json:"type"`
	Address string        `json:"address"`
	// Redirection is nil when the sender wrote Address itself.
	Redirection *Redirection `json:"redirection,omitempty"`
}

// RedirectionKind is a redirection kind's wire word.
type RedirectionKind string

const (
	// Expanded means the address is a member of a distribution list.
	Expanded RedirectionKind = "expanded"
	// Forwarded means another mailbox forwarded to the address.
	Forwarded RedirectionKind = "forwarded"
)

// Redirection is the address the sender wrote when the message went to
// another one.
type Redirection struct {
	Kind    RedirectionKind `json:"kind"`
	Address string          `json:"address"`
}

func hasJournalMarker(header textproto.MIMEHeader) bool {
	return slices.ContainsFunc(journalMarkers, func(name string) bool {
		_, present := firstValue(header, name)
		return present
	})
}

// openReport returns the message inside a journal report, with its envelope
// and its own leaves. A report it can't open comes back as received, with a
// problem that says so. It doesn't open a report inside the report.
func openReport(report Message, leaves []leaf) (Message, []leaf) {
	message, inner, ok := journaledMessage(report, leaves)
	if !ok {
		report.Problems = append(report.Problems, Problem{Kind: MalformedJournalReport})
		return report, leaves
	}
	return message, inner
}

// journaledMessage reads the one message attached to a report. ok is false
// when the report must show as received.
func journaledMessage(report Message, leaves []leaf) (message Message, inner []leaf, ok bool) {
	// Past either bound, parts are missing, so the attached messages can't be
	// counted.
	if slices.ContainsFunc(report.Problems, func(p Problem) bool {
		return p.Kind == TooManyParts || p.Kind == NestedTooDeeply
	}) {
		return Message{}, nil, false
	}
	var text, attached *leaf
	for i := range leaves {
		switch declaredType(leaves[i].part) {
		case "message/rfc822":
			if attached != nil {
				return Message{}, nil, false
			}
			attached = &leaves[i]
		case "text/plain":
			if text == nil {
				text = &leaves[i]
			}
		}
	}
	// An empty message would read as one without any fields or problems. That
	// also covers a part that declares a boundary, which enmime splits up.
	if text == nil || attached == nil || len(attached.part.Content) == 0 {
		return Message{}, nil, false
	}
	found := parseEnvelope(string(text.part.Content))
	if found.envelope == nil {
		return Message{}, nil, false
	}
	message, inner, _ = parseMessage(attached.part.Content)
	if message.Unreadable {
		return Message{}, nil, false
	}
	message.Envelope = found.envelope

	var problems problemList
	for _, problem := range message.Problems {
		problems.add(problem.Position, problem.DeclaredType, problem.Kind)
	}
	// A position must name a part of the message shown, so the report's own
	// problems belong to the whole message.
	for _, problem := range report.Problems {
		problems.add("", "", problem.Kind)
	}
	if found.cut {
		problems.add("", "", BodyCut)
	}
	if found.unknownLine {
		problems.add("", "", UnknownEnvelopeLine)
	}
	message.Problems = problems.items
	return message, inner, true
}

// foundEnvelope is what parseEnvelope read.
type foundEnvelope struct {
	// envelope is nil when the text lacks a Sender line or a recipient.
	envelope *Envelope
	// unknownLine is true when a line, or a part of one, gave nothing.
	unknownLine bool
	// cut is true when the text passed MaxBody.
	cut bool
}

// parseEnvelope reads the text of a report's envelope, up to MaxBody bytes.
func parseEnvelope(text string) foundEnvelope {
	text, cut := cutBytes(validUTF8(text), MaxBody)
	if cut {
		// The last line may be incomplete, and half an address is a wrong one.
		text = text[:strings.LastIndexByte(text, '\n')+1]
	}
	found := foundEnvelope{cut: cut}
	var envelope Envelope
	var hasSender, hasOnBehalfOf bool
	for _, line := range envelopeLines(text) {
		name, value, colon := strings.Cut(line, ":")
		if !colon {
			found.unknownLine = true
			continue
		}
		switch strings.ToLower(name) {
		case "sender":
			if hasSender {
				found.unknownLine = true
				continue
			}
			hasSender = true
			envelope.Sender = addressOrNil(value)
		case "on-behalf-of":
			if hasOnBehalfOf {
				found.unknownLine = true
				continue
			}
			hasOnBehalfOf = true
			envelope.OnBehalfOf = addressOrNil(value)
		case "to", "cc", "bcc", "recipient":
			recipient, complete := parseRecipient(RecipientType(strings.ToLower(name)), value)
			if !complete {
				found.unknownLine = true
			}
			if recipient.Address != "" {
				envelope.Recipients = append(envelope.Recipients, recipient)
			}
		case "subject", "message-id", "label", "mailbox", "sentutc", "sent", "receivedutc", "received":
			// The journaled message has its own subject and ID, and the
			// archive doesn't show the rest. Exchange 2007 writes Sent and
			// Received instead of SentUtc and ReceivedUtc.
		default:
			found.unknownLine = true
		}
	}
	if hasSender && len(envelope.Recipients) > 0 {
		found.envelope = &envelope
	}
	return found
}

// envelopeLines splits text into lines without their endings, leaves out
// blank ones, and joins a line that starts with a space or tab to the one
// before it. It joins each line's pieces once, so a text of many short pieces
// stays cheap.
func envelopeLines(text string) []string {
	var lines, pieces []string
	flush := func() {
		if len(pieces) > 0 {
			lines = append(lines, strings.Join(pieces, " "))
			pieces = pieces[:0]
		}
	}
	for line := range strings.Lines(text) {
		piece := strings.TrimSpace(line)
		if piece == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			flush()
		}
		pieces = append(pieces, piece)
	}
	flush()
	return lines
}

// redirectionStart is where a recipient line's second address starts. An
// X.500 name can hold commas, so no other comma ends the first.
var redirectionStart = regexp.MustCompile(`(?i), (expanded|forwarded):`)

// parseRecipient reads the value of a recipient line. complete is false when
// it lacks an address, or names a redirection without one.
func parseRecipient(kind RecipientType, value string) (recipient EnvelopeRecipient, complete bool) {
	recipient = EnvelopeRecipient{Type: kind}
	at := redirectionStart.FindStringSubmatchIndex(value)
	if at == nil {
		recipient.Address = envelopeAddress(value)
		return recipient, recipient.Address != ""
	}
	recipient.Address = envelopeAddress(value[:at[0]])
	origin := envelopeAddress(value[at[1]:])
	if origin == "" {
		return recipient, false
	}
	recipient.Redirection = &Redirection{Kind: RedirectionKind(strings.ToLower(value[at[2]:at[3]])), Address: origin}
	return recipient, recipient.Address != ""
}

// envelopeAddress drops the spaces and the angle brackets around a whole
// address.
func envelopeAddress(value string) string {
	value = strings.TrimSpace(value)
	if len(value) < 2 || value[0] != '<' || value[len(value)-1] != '>' {
		return value
	}
	inner := value[1 : len(value)-1]
	if strings.ContainsAny(inner, "<>") {
		return value
	}
	return strings.TrimSpace(inner)
}

func addressOrNil(value string) *string {
	address := envelopeAddress(value)
	if address == "" {
		return nil
	}
	return &address
}
