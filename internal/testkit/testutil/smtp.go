package testutil

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// SMTPReplies are the server's replies to each step of DeliverSMTP. A step
// that wasn't reached is empty.
type SMTPReplies struct {
	Greeting, StartTLS, Mail string
	// Recipients holds one reply for each recipient.
	Recipients []string
	Data       string
	// Message is the reply that says whether the message was stored.
	Message string
}

// DeliverSMTP sends message over STARTTLS as a mail server does, and accepts
// any certificate. An empty sender is a bounce. The bytes arrive as given,
// which the client in net/smtp doesn't do: it turns a bare LF into CR LF. The
// message must end with CR LF, because SMTP has no other end of a message.
// Without an accepted recipient, the message isn't sent.
func DeliverSMTP(t testing.TB, addr, sender string, recipients []string, message []byte) SMTPReplies {
	t.Helper()
	if !bytes.HasSuffix(message, []byte("\r\n")) {
		t.Fatal("the message to deliver doesn't end with CR LF")
	}
	conn, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	step := func(w io.Writer, command string) string {
		t.Helper()
		if command != "" {
			if _, err := io.WriteString(w, command+"\r\n"); err != nil {
				t.Fatalf("send %q: %v", command, err)
			}
		}
		return readSMTPReply(t, reader, command)
	}

	var replies SMTPReplies
	replies.Greeting = step(conn, "")
	step(conn, "EHLO sender.example.test")
	if replies.StartTLS = step(conn, "STARTTLS"); !strings.HasPrefix(replies.StartTLS, "220 ") {
		return replies
	}
	encrypted := tls.Client(conn, &tls.Config{InsecureSkipVerify: true})
	if err := encrypted.Handshake(); err != nil {
		t.Fatalf("encrypt the connection: %v", err)
	}
	reader = bufio.NewReader(encrypted)
	step(encrypted, "EHLO sender.example.test")
	replies.Mail = step(encrypted, "MAIL FROM:<"+sender+">")
	accepted := false
	for _, recipient := range recipients {
		reply := step(encrypted, "RCPT TO:<"+recipient+">")
		replies.Recipients = append(replies.Recipients, reply)
		accepted = accepted || strings.HasPrefix(reply, "250 ")
	}
	if !accepted {
		return replies
	}
	if replies.Data = step(encrypted, "DATA"); !strings.HasPrefix(replies.Data, "354 ") {
		return replies
	}
	// A line that starts with a dot gets a second one, so none ends the
	// message early.
	stuffed := bytes.ReplaceAll(message, []byte("\r\n."), []byte("\r\n.."))
	if message[0] == '.' {
		stuffed = append([]byte("."), stuffed...)
	}
	if _, err := encrypted.Write(stuffed); err != nil {
		t.Fatalf("send the message: %v", err)
	}
	replies.Message = step(encrypted, ".")
	step(encrypted, "QUIT")
	return replies
}

// readSMTPReply returns a reply without its line endings. The lines of a
// longer one are joined with a line feed.
func readSMTPReply(t testing.TB, reader *bufio.Reader, command string) string {
	t.Helper()
	var lines []string
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read the reply to %q: %v", command, err)
		}
		line = strings.TrimSuffix(line, "\r\n")
		if len(line) < 4 {
			t.Fatalf("the reply to %q is %q", command, line)
		}
		lines = append(lines, line)
		if line[3] == ' ' {
			return strings.Join(lines, "\n")
		}
	}
}

// CRLF returns content with every bare LF turned into CR LF, as a mail server
// has to deliver it.
func CRLF(content []byte) []byte {
	return bytes.ReplaceAll(bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
}

// SMTPAddress returns the address a source's key stands for, with a domain
// that leads nowhere.
func SMTPAddress(key string) string { return fmt.Sprintf("%s@archive.example.test", key) }
