package smtpserver

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

const (
	// maxLine is the longest command line in bytes, with its CR LF.
	maxLine = 4096
	// maxRecipients is how many recipients one message may have. RFC 5321 asks
	// for at least 100.
	maxRecipients = 100
	// maxMessage is the size limit that EHLO announces, in bytes. The backend
	// has the same one for the message itself.
	maxMessage = 150_000_000
)

// session is one connection's dialogue.
type session struct {
	server *Server
	timed  *timedConn
	// conn is timed, or the encrypted connection over it.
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

func newSession(server *Server, conn *timedConn, from netip.Addr) *session {
	return &session{server: server, timed: conn, conn: conn, reader: bufio.NewReaderSize(conn, maxLine), from: from}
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
	// Commands sent ahead need no read that Stop could interrupt.
	if s.timed.interrupted() {
		return s.end(replyShuttingDown)
	}
	line, err := s.reader.ReadSlice('\n')
	switch {
	case err == nil:
	case errors.Is(err, bufio.ErrBufferFull):
		s.server.backend.Refused(UnreadableCommand, nil)
		return s.end(replyLineTooLong)
	case errors.Is(err, ErrStopping):
		return s.end(replyShuttingDown)
	case errors.Is(err, os.ErrDeadlineExceeded):
		return s.end(replyTimedOut)
	default:
		return false
	}
	command, ok := bytes.CutSuffix(line, []byte("\r\n"))
	if !ok {
		return s.reply(s.unreadable())
	}
	verb, argument, _ := strings.Cut(string(command), " ")
	argument = strings.TrimRight(argument, " \t")

	verb = strings.ToUpper(verb)
	switch verb {
	case "":
		return s.reply(s.unreadable())
	case "STARTTLS", "DATA", "RSET", "QUIT":
		// These take no argument.
		if argument != "" {
			return s.reply(s.unreadable())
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
		return s.end(replyBye)
	default:
		return s.reply(replyNotSupported)
	}
}

// reply reports whether the sender could be answered.
func (s *session) reply(r reply) bool {
	_, err := io.WriteString(s.conn, string(r)+"\r\n")
	return err == nil
}

// end is reply for the last one of a connection.
func (s *session) end(r reply) bool {
	s.reply(r)
	return false
}

func (s *session) unreadable() reply {
	s.server.backend.Refused(UnreadableCommand, nil)
	return replyUnreadable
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
	ctx, cancel := context.WithTimeout(context.Background(), handshakeTime)
	defer cancel()
	conn := tls.Server(s.timed, s.server.tls)
	if err := conn.HandshakeContext(ctx); err != nil {
		if !s.timed.interrupted() {
			s.server.backend.Refused(TLSFailed, err)
		}
		return false
	}
	s.conn, s.reader = conn, bufio.NewReaderSize(conn, maxLine)
	s.encrypted, s.greeted, s.mail = true, false, nil
	return true
}

func (s *session) startMail(argument string) reply {
	if !s.encrypted {
		s.server.backend.Refused(NoEncryption, nil)
		return replyNoEncryption
	}
	if !s.greeted || s.mail != nil {
		return replyOutOfOrder
	}
	sender, parameters, ok := path(argument, "FROM:")
	if !ok {
		return s.unreadable()
	}
	if declaresTooLarge(parameters) {
		s.server.backend.Refused(DeclaredTooLarge, nil)
		return replyTooLarge
	}
	s.mail = &envelope{sender: sender}
	return replySenderOK
}

func (s *session) addRecipient(argument string) reply {
	if s.mail == nil {
		return replyOutOfOrder
	}
	address, _, ok := path(argument, "TO:")
	if !ok {
		return s.unreadable()
	}
	if len(s.mail.recipients) == maxRecipients {
		return replyTooManyRecipients
	}
	recipient := localPart(address)
	if !s.server.backend.Accepts(recipient, s.from) {
		return replyNotAccepted
	}
	s.mail.recipients = append(s.mail.recipients, recipient)
	return replyRecipient
}

// declaresTooLarge reports whether MAIL's parameters announce a message over
// the limit. The others change nothing that is stored, so they are ignored. So
// is a size that can't be read, because the limit applies to the message too.
func declaresTooLarge(parameters string) bool {
	for parameter := range strings.FieldsSeq(parameters) {
		name, value, _ := strings.Cut(parameter, "=")
		if !strings.EqualFold(name, "SIZE") {
			continue
		}
		size, err := strconv.ParseUint(value, 10, 64)
		if errors.Is(err, strconv.ErrRange) || err == nil && size > maxMessage {
			return true
		}
	}
	return false
}

// receive answers DATA. A message whose connection ends early gets no reply.
func (s *session) receive() bool {
	if s.mail == nil || len(s.mail.recipients) == 0 {
		return s.reply(replyOutOfOrder)
	}
	if !s.timed.startMessage() {
		return s.end(replyShuttingDown)
	}
	defer s.timed.endMessage()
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
	case TooLarge:
		return s.reply(replyTooLarge)
	case Empty:
		return s.reply(replyEmpty)
	case StorageFull:
		return s.reply(replyStorageFull)
	default:
		return s.reply(replyNotStored)
	}
}

// path returns what stands between < and > after prefix, such as FROM:, and
// the parameters behind it. It takes anything as the address, because refusing
// an unusual sender would lose the message.
func path(argument, prefix string) (address, parameters string, ok bool) {
	if len(argument) < len(prefix) || !strings.EqualFold(argument[:len(prefix)], prefix) {
		return "", "", false
	}
	// Some senders put a space after the colon.
	rest, ok := strings.CutPrefix(strings.TrimLeft(argument[len(prefix):], " "), "<")
	if !ok {
		return "", "", false
	}
	end := closingBracket(rest)
	if end < 0 {
		return "", "", false
	}
	return rest[:end], rest[end+1:], true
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
