package testutil

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

// SMTPReplies are the server's replies to each step of a delivery. A step that
// wasn't reached is empty.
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
// The delivery ends at the first refusal that leaves nothing to send, such as
// one of every recipient.
func DeliverSMTP(t testing.TB, addr, sender string, recipients []string, message []byte) SMTPReplies {
	t.Helper()
	return deliverSMTP(t, addr, sender, recipients, message, true)
}

// DeliverSMTPInTheOpen is DeliverSMTP without STARTTLS.
func DeliverSMTPInTheOpen(t testing.TB, addr, sender string, recipients []string, message []byte) SMTPReplies {
	t.Helper()
	return deliverSMTP(t, addr, sender, recipients, message, false)
}

func deliverSMTP(t testing.TB, addr, sender string, recipients []string, message []byte, encrypt bool) SMTPReplies {
	t.Helper()
	if !bytes.HasSuffix(message, []byte("\r\n")) {
		t.Fatal("the message to deliver doesn't end with CR LF")
	}
	c := dialSMTP(t, addr)
	defer c.Close()

	var replies SMTPReplies
	if replies.Greeting = c.reply("connecting"); !strings.HasPrefix(replies.Greeting, "220 ") {
		return replies
	}
	c.Command("EHLO sender.example.test")
	if encrypt {
		if replies.StartTLS = c.Command("STARTTLS"); !strings.HasPrefix(replies.StartTLS, "220 ") {
			return replies
		}
		c.encrypt()
	}
	if replies.Mail = c.Command("MAIL FROM:<" + sender + ">"); !strings.HasPrefix(replies.Mail, "250 ") {
		return replies
	}
	accepted := false
	for _, recipient := range recipients {
		reply := c.Command("RCPT TO:<" + recipient + ">")
		replies.Recipients = append(replies.Recipients, reply)
		accepted = accepted || strings.HasPrefix(reply, "250 ")
	}
	if !accepted {
		return replies
	}
	if replies.Data = c.Command("DATA"); !strings.HasPrefix(replies.Data, "354 ") {
		return replies
	}
	if err := c.SendMessage(message); err != nil {
		t.Fatalf("send the message: %v", err)
	}
	replies.Message = c.reply("the message")
	c.Command("QUIT")
	return replies
}

// SMTPConn is a mail server's connection, for tests that stop a delivery
// partway or go on after one.
type SMTPConn struct {
	t      testing.TB
	conn   net.Conn
	reader *bufio.Reader
}

// OpenSMTP connects and encrypts, up to where a delivery can begin.
func OpenSMTP(t testing.TB, addr string) *SMTPConn {
	t.Helper()
	c := dialSMTP(t, addr)
	c.expect("220 ", c.reply("connecting"))
	c.expect("220 ", c.Command("STARTTLS"))
	c.encrypt()
	return c
}

// OpenSMTPDelivery is OpenSMTP, up to where the message can begin.
func OpenSMTPDelivery(t testing.TB, addr, sender string, recipients ...string) *SMTPConn {
	t.Helper()
	c := OpenSMTP(t, addr)
	c.expect("250 ", c.Command("MAIL FROM:<"+sender+">"))
	for _, recipient := range recipients {
		c.expect("250 ", c.Command("RCPT TO:<"+recipient+">"))
	}
	c.expect("354 ", c.Command("DATA"))
	return c
}

func dialSMTP(t testing.TB, addr string) *SMTPConn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	return &SMTPConn{t: t, conn: conn, reader: bufio.NewReader(conn)}
}

// encrypt does the handshake after STARTTLS, and greets the server again.
func (c *SMTPConn) encrypt() {
	c.t.Helper()
	encrypted := tls.Client(c.conn, &tls.Config{InsecureSkipVerify: true})
	if err := encrypted.Handshake(); err != nil {
		c.t.Fatalf("encrypt the connection: %v", err)
	}
	c.conn, c.reader = encrypted, bufio.NewReader(encrypted)
	c.Command("EHLO sender.example.test")
}

func (c *SMTPConn) expect(prefix, reply string) {
	c.t.Helper()
	if !strings.HasPrefix(reply, prefix) {
		c.t.Fatalf("the server answered %q, want %s", reply, prefix)
	}
}

// Command sends a command and returns its reply.
func (c *SMTPConn) Command(command string) string {
	c.t.Helper()
	if err := c.Send([]byte(command + "\r\n")); err != nil {
		c.t.Fatalf("send %q: %v", command, err)
	}
	return c.reply(command)
}

// Send sends bytes as they are. The server may have closed the connection.
func (c *SMTPConn) Send(raw []byte) error {
	_, err := c.conn.Write(raw)
	return err
}

// SendMessage sends what is left of a message, with the end mark.
func (c *SMTPConn) SendMessage(message []byte) error {
	// A line that starts with a dot gets a second one, so none ends the
	// message early.
	stuffed := bytes.ReplaceAll(message, []byte("\r\n."), []byte("\r\n.."))
	if message[0] == '.' {
		stuffed = append([]byte("."), stuffed...)
	}
	return c.Send(append(stuffed, ".\r\n"...))
}

// Certificate is the one the server showed.
func (c *SMTPConn) Certificate() *x509.Certificate {
	return c.conn.(*tls.Conn).ConnectionState().PeerCertificates[0]
}

func (c *SMTPConn) Close() { c.conn.Close() }

func (c *SMTPConn) reply(to string) string {
	c.t.Helper()
	reply, err := c.Reply()
	if err != nil {
		c.t.Fatalf("read the reply to %q: %v", to, err)
	}
	return reply
}

// Reply reads a reply without its line endings. The lines of a longer one are
// joined with a line feed. The error is io.EOF or another one when the server
// closed the connection instead.
func (c *SMTPConn) Reply() (string, error) {
	var lines []string
	for {
		line, err := c.reader.ReadString('\n')
		if err != nil {
			return "", err
		}
		line = strings.TrimSuffix(line, "\r\n")
		if len(line) < 4 {
			return "", fmt.Errorf("the reply is %q", line)
		}
		lines = append(lines, line)
		if line[3] == ' ' {
			return strings.Join(lines, "\n"), nil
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
