package smtpserver

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const (
	turnedAway  = "421 4.7.1 Not accepted from this network. Try again later."
	notAccepted = "451 4.7.1 Address not accepted. Try again later."
)

// A stranger gets one reply before it has sent anything, and no greeting.
func TestTurnsAwayAStranger(t *testing.T) {
	t.Parallel()
	backend := &fakeBackend{stranger: true}
	_, addr := startServer(t, backend)
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}

	said, err := io.ReadAll(conn)

	if err != nil || string(said) != turnedAway+"\r\n" {
		t.Errorf("the server sent %q, %v; want %q and an orderly end", said, err, turnedAway)
	}
	if len(backend.asked) != 0 || len(backend.refused) != 0 {
		t.Errorf("the backend was asked about %q and told of %v, want neither", backend.asked, backend.refused)
	}
	backend.assertStored(t)
}

// A stranger that doesn't read its reply can't keep the connection open, and
// leaves no line in the log.
func TestAStrangerCantStay(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var log strings.Builder
		server := New(Config{Backend: &fakeBackend{stranger: true}, Logger: slog.New(slog.NewTextHandler(&log, nil))})
		stranger, conn := net.Pipe()
		defer stranger.Close()
		began := time.Now()

		server.start(conn)
		server.sessions.Wait()

		if stayed := time.Since(began); stayed > 10*time.Second {
			t.Errorf("the stranger stayed for %v, want at most 10 s", stayed)
		}
		if _, err := stranger.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Errorf("reading from the connection gives %v, want it closed", err)
		}
		if log.Len() != 0 {
			t.Errorf("the log holds %q, want nothing", log.String())
		}
	})
}

// A delivery in the open is refused and reported once, whatever the sender
// sends ahead, and the same connection can still encrypt and deliver.
func TestRefusesADeliveryInTheOpen(t *testing.T) {
	t.Parallel()
	backend := &fakeBackend{}
	_, addr := startServer(t, backend)
	p := dial(t, addr)
	p.write("HELO x\r\nMAIL FROM:<a@example.test>\r\nRCPT TO:<known@x>\r\nDATA\r\n")
	p.expect("250 mailarkiv", "451 4.7.0 Encryption is required. Use STARTTLS.",
		"451 4.5.1 Out of order. Try again later.", "451 4.5.1 Out of order. Try again later.")
	backend.assertStored(t)
	if len(backend.asked) != 0 {
		t.Errorf("the backend was asked about %q in the open", backend.asked)
	}

	p.startTLS()
	p.write("EHLO x\r\nMAIL FROM:<a@example.test>\r\nRCPT TO:<known@x>\r\nDATA\r\n")
	p.expect("250-mailarkiv", "250-PIPELINING", "250-8BITMIME", "250-SMTPUTF8", "250-ENHANCEDSTATUSCODES",
		"250 SIZE 150000000", "250 2.1.0 OK", "250 2.1.5 OK", "354 End data with <CR><LF>.<CR><LF>")
	p.write("x\r\n.\r\n")
	p.expect("250 2.0.0 Archived")

	backend.assertStored(t, message{"a@example.test", []string{"known"}, "x\r\n"})
	if !slices.Equal(backend.refused, []Refusal{NoEncryption}) {
		t.Errorf("the backend was told of %v, want one delivery without encryption", backend.refused)
	}
}

// A recipient refused at the end of a message gets the reply of one refused at
// the start, and the connection goes on.
func TestNotAcceptedAfterTheMessage(t *testing.T) {
	t.Parallel()
	backend := &fakeBackend{}
	backend.store = func(Delivery) Outcome { return NotAccepted }
	_, addr := startServer(t, backend)
	p := dialEncrypted(t, addr)

	p.write("MAIL FROM:<>\r\nRCPT TO:<other@x>\r\nRCPT TO:<known@x>\r\nDATA\r\n")
	p.expect("250 2.1.0 OK", notAccepted, "250 2.1.5 OK", "354 End data with <CR><LF>.<CR><LF>")
	p.write("x\r\n.\r\n")
	p.expect(notAccepted)
	p.write("MAIL FROM:<>\r\n")
	p.expect("250 2.1.0 OK")
}
