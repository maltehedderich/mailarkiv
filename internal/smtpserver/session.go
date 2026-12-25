package smtpserver

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
)

// maxLine is the longest command line in bytes, with its CR LF.
const maxLine = 4096

// session is one connection's dialogue.
type session struct {
	server *Server
	// conn is the connection as accepted, or the encrypted one over it.
	conn net.Conn
	// reader's buffer is as long as the longest command line, so a line that
	// doesn't fit is too long.
	reader    *bufio.Reader
	from      netip.Addr
	encrypted bool
	// greeted is set by EHLO or HELO.
	greeted bool
	// mail is the message being announced, or nil outside MAIL and DATA.
	mail *envelope
}

type envelope struct {
	sender     string
	recipients []string
}

func newSession(server *Server, conn net.Conn, from netip.Addr) *session {
	return &session{server: server, conn: conn, reader: bufio.NewReaderSize(conn, maxLine), from: from}
}

// serve talks to the sender until one side ends the connection. The caller
// closes it.
func (s *session) serve() {
	if !s.reply(replyGreeting) {
		return
	}
	for s.next() {
	}
	if s.encrypted {
		// Tells the sender that the end is intended.
		s.conn.Close()
	}
}

// next reads and answers one command, and reports whether to go on.
func (s *session) next() bool {
	line, err := s.reader.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		s.reply(replyLineTooLong)
		return false
	}
	if err != nil {
		return false
	}
	command, ok := bytes.CutSuffix(line, []byte("\r\n"))
	if !ok {
		return s.reply(replyUnreadable)
	}
	verb, argument, _ := strings.Cut(string(command), " ")
	argument = strings.TrimRight(argument, " \t")

	verb = strings.ToUpper(verb)
	switch verb {
	case "":
		return s.reply(replyUnreadable)
	case "STARTTLS", "DATA", "RSET", "QUIT":
		// These take no argument.
		if argument != "" {
			return s.reply(replyUnreadable)
		}
	}

	switch verb {
	case "EHLO":
		return s.hello(true)
	case "HELO":
		return s.hello(false)
	case "STARTTLS":
		return s.encrypt()
	case "MAIL":
		return s.reply(s.startMail(argument))
	case "RCPT":
		return s.reply(s.addRecipient(argument))
	case "DATA":
		return s.receive()
	case "RSET":
		s.mail = nil
		return s.reply(replyOK)
	case "NOOP":
		return s.reply(replyOK)
	case "VRFY":
		return s.reply(replyCantVerify)
	case "QUIT":
		s.reply(replyBye)
		return false
	default:
		return s.reply(replyNotSupported)
	}
}

// reply reports whether the sender could be answered.
func (s *session) reply(r reply) bool {
	_, err := io.WriteString(s.conn, string(r)+"\r\n")
	return err == nil
}

func (s *session) hello(extended bool) bool {
	s.greeted = true
	s.mail = nil
	switch {
	case !extended:
		return s.reply(replyHello)
	case s.encrypted:
		return s.reply(replyExtended)
	default:
		return s.reply(replyExtendedPlain)
	}
}

// encrypt answers STARTTLS. Anything the sender sent ahead was sent in the
// open, where someone between the two could have added it, so it ends the
// connection. For the same reason nothing said before the handshake counts
// after it.
func (s *session) encrypt() bool {
	if s.encrypted {
		return s.reply(replyOutOfOrder)
	}
	if s.reader.Buffered() > 0 || !s.reply(replyStartTLS) {
		return false
	}
	conn := tls.Server(s.conn, s.server.tls)
	if err := conn.Handshake(); err != nil {
		return false
	}
	encrypted := newSession(s.server, conn, s.from)
	encrypted.encrypted = true
	*s = *encrypted
	return true
}

func (s *session) startMail(argument string) reply {
	if !s.encrypted {
		s.server.backend.Refused(NoEncryption)
		return replyNoEncryption
	}
	if !s.greeted || s.mail != nil {
		return replyOutOfOrder
	}
	// Parameters are ignored, because none changes what is stored.
	sender, ok := path(argument, "FROM:")
	if !ok {
		return replyUnreadable
	}
	s.mail = &envelope{sender: sender}
	return replySenderOK
}

func (s *session) addRecipient(argument string) reply {
	if s.mail == nil {
		return replyOutOfOrder
	}
	address, ok := path(argument, "TO:")
	if !ok {
		return replyUnreadable
	}
	recipient := localPart(address)
	if !s.server.backend.Accepts(recipient, s.from) {
		return replyNotAccepted
	}
	s.mail.recipients = append(s.mail.recipients, recipient)
	return replyRecipient
}

// receive answers DATA. A message whose connection ends early gets no reply.
func (s *session) receive() bool {
	if s.mail == nil || len(s.mail.recipients) == 0 {
		return s.reply(replyOutOfOrder)
	}
	if !s.reply(replySendData) {
		return false
	}
	body := newDataReader(s.reader)
	outcome := s.server.backend.Store(Delivery{
		From: s.from, Sender: s.mail.sender, Recipients: s.mail.recipients, Body: body,
	})
	s.mail = nil
	// The sender reads the reply only after its last byte, and storing may
	// have stopped before that.
	if _, err := io.Copy(io.Discard, body); err != nil {
		return false
	}
	switch outcome {
	case Stored:
		return s.reply(replyArchived)
	case NotAccepted:
		return s.reply(replyNotAccepted)
	default:
		return s.reply(replyNotStored)
	}
}

// path returns what stands between < and > after prefix, such as FROM:. It
// takes anything there, because refusing an unusual sender would lose the
// message.
func path(argument, prefix string) (string, bool) {
	if len(argument) < len(prefix) || !strings.EqualFold(argument[:len(prefix)], prefix) {
		return "", false
	}
	// Some senders put a space after the colon.
	address, ok := strings.CutPrefix(strings.TrimLeft(argument[len(prefix):], " "), "<")
	if !ok {
		return "", false
	}
	end := closingBracket(address)
	if end < 0 {
		return "", false
	}
	return address[:end], true
}

// closingBracket finds the > that ends an address. A quoted part can hold
// another one. Without such an end, as when a quote never closes, it is the
// first >.
func closingBracket(address string) int {
	quoted := false
	for i := 0; i < len(address); i++ {
		switch c := address[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case c == '>' && !quoted:
			return i
		}
	}
	return strings.IndexByte(address, '>')
}

// localPart is the part of an address before its last @, or all of it without
// one. Quotes only delimit the part and aren't in it.
func localPart(address string) string {
	local := address
	if at := strings.LastIndexByte(address, '@'); at >= 0 {
		local = address[:at]
	}
	if len(local) < 2 || local[0] != '"' || local[len(local)-1] != '"' {
		return local
	}
	var plain strings.Builder
	quoted := local[1 : len(local)-1]
	for i := 0; i < len(quoted); i++ {
		if quoted[i] == '\\' && i+1 < len(quoted) {
			i++
		}
		plain.WriteByte(quoted[i])
	}
	return plain.String()
}
