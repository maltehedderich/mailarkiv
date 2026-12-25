package smtpserver

import (
	"fmt"
	"strings"
	"testing"
)

const (
	senderOK    = "250 2.1.0 OK"
	recipientOK = "250 2.1.5 OK"
	sendData    = "354 End data with <CR><LF>.<CR><LF>"
	archived    = "250 2.0.0 Archived"
	outOfOrder  = "451 4.5.1 Out of order. Try again later."
	tooLarge    = "552 5.3.4 The message is too large."
)

// A sender gives up on a message after a 5xx, so only the two that no retry
// can deliver get one. The backend stops reading early, as a full disk makes
// it, while the sender goes on to the end mark. The reply comes after that,
// and the next message on the connection arrives whole.
func TestOutcomeReplies(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		outcome Outcome
		reply   string
	}{
		{Stored, archived},
		{NotAccepted, "451 4.7.1 Address not accepted. Try again later."},
		{StorageFull, "452 4.3.1 Not enough storage. Try again later."},
		{NotStored, "451 4.3.0 The message wasn't stored. Try again later."},
		{TooLarge, tooLarge},
		{Empty, "554 5.6.0 The message is empty."},
		{Outcome{}, "451 4.3.0 The message wasn't stored. Try again later."},
	} {
		t.Run(fmt.Sprintf("%q", tt.outcome.name), func(t *testing.T) {
			t.Parallel()
			backend := &fakeBackend{}
			first := true
			backend.store = func(d Delivery) Outcome {
				if !first {
					return backend.record(d)
				}
				first = false
				if _, err := d.Body.Read(make([]byte, 3)); err != nil {
					t.Error(err)
				}
				return tt.outcome
			}
			_, addr := startServer(t, backend)
			p := dialEncrypted(t, addr)

			p.write("MAIL FROM:<>\r\nRCPT TO:<known@x>\r\nDATA\r\n")
			p.expect(senderOK, recipientOK, sendData)
			p.write(strings.Repeat("a line\r\n", 100_000) + ".\r\n")
			p.expect(tt.reply)
			p.write("MAIL FROM:<>\r\nRCPT TO:<known@x>\r\nDATA\r\n")
			p.expect(senderOK, recipientOK, sendData)
			p.write("next\r\n.\r\n")
			p.expect(archived)

			backend.assertStored(t, message{"", []string{"known"}, "next\r\n"})
			// The backend decided, so it isn't told again.
			backend.assertRefused(t)
		})
	}
}

// A sender that declares its message too large is refused before it sends the
// message. What it sent ahead of the refusal stays temporary.
func TestDeclaredSize(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		mail    string
		refused bool
	}{
		{"MAIL FROM:<a@example.test> SIZE=150000000", false},
		{"MAIL FROM:<a@example.test> SIZE=150000001", true},
		{"MAIL FROM:<a@example.test> BODY=8BITMIME size=150000001 SMTPUTF8", true},
		// RFC 1870 allows 20 digits, more than 64 bits hold.
		{"MAIL FROM:<a@example.test> SIZE=99999999999999999999", true},
		// What can't be read declares nothing.
		{"MAIL FROM:<a@example.test> SIZE", false},
		{"MAIL FROM:<a@example.test> SIZE=", false},
		{"MAIL FROM:<a@example.test> SIZE=-150000001", false},
		{"MAIL FROM:<a@example.test> SIZE=150000001x", false},
		{"MAIL FROM:<a@example.test> XSIZE=150000001", false},
		{"MAIL FROM:<\" SIZE=150000001 \"@example.test>", false},
	} {
		t.Run(tt.mail, func(t *testing.T) {
			t.Parallel()
			backend := &fakeBackend{}
			_, addr := startServer(t, backend)
			p := dialEncrypted(t, addr)

			if !tt.refused {
				p.write(tt.mail + "\r\n")
				p.expect(senderOK)
				backend.assertRefused(t)
				return
			}
			p.write(tt.mail + "\r\nRCPT TO:<known@x>\r\nDATA\r\n")
			p.expect(tooLarge, outOfOrder, outOfOrder)
			backend.assertRefused(t, DeclaredTooLarge)
			p.write("MAIL FROM:<b@example.test>\r\nRCPT TO:<known@x>\r\nDATA\r\n")
			p.expect(senderOK, recipientOK, sendData)
			p.write("next\r\n.\r\n")
			p.expect(archived)
			backend.assertStored(t, message{"b@example.test", []string{"known"}, "next\r\n"})
		})
	}
}
