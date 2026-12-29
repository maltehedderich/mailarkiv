// Package smtpserver receives mail over SMTP. It holds only the protocol, and
// asks its Backend who may receive and where a message goes. It reads
// untrusted input, so it imports no other module of MailArkiv.
//
// It is a receiver of our own because the library we chose first passes on
// some cut messages as complete and never accepts others (ADR 0022).
package smtpserver

import (
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"
)

// Backend decides about deliveries. Several connections call it at once.
type Backend interface {
	// Allows reports whether mail from an address may reach any recipient.
	// The server closes a connection from any other address before it reads
	// a command. It asks once for each connection, so the backend can count
	// the ones turned away.
	Allows(from netip.Addr) bool
	// Accepts reports whether a recipient may receive mail from an address.
	// recipient is the part of its address before the last @, without quotes
	// and in the sender's letter case. The sender isn't told why one isn't
	// accepted, so the backend records it.
	Accepts(recipient string, from netip.Addr) bool
	// Store stores one message for every recipient of the delivery. Stored
	// promises that the message survives a power loss, because the sender
	// deletes its copy.
	Store(Delivery) Outcome
	// Refused is told of everything from an allowed address that the server
	// refused without asking. cause is set only for TLSFailed.
	Refused(refusal Refusal, cause error)
}

// Refusal is why the server itself refused a sender.
type Refusal struct{ name string }

var (
	// NoEncryption is a delivery without STARTTLS.
	NoEncryption = Refusal{"no_encryption"}
	// TLSFailed is a TLS handshake that failed or took too long.
	TLSFailed = Refusal{"tls_failed"}
	// DeclaredTooLarge is a message whose sender announced a size over the
	// limit, so nothing of it arrived.
	DeclaredTooLarge = Refusal{"too_large"}
	// UnreadableCommand is a command that doesn't follow the protocol, or is
	// too long.
	UnreadableCommand = Refusal{"unreadable_command"}
	// TooManyConnections is a connection beyond the limit.
	TooManyConnections = Refusal{"too_many_connections"}
)

func (r Refusal) String() string { return r.name }

// Delivery is one message on its way in.
type Delivery struct {
	// From is the connecting address, never an IPv4 address in IPv6 form, and
	// without a zone.
	From netip.Addr
	// Sender is the envelope sender as sent, which may hold any bytes but LF.
	// It is empty when the sender gave none.
	Sender string
	// Recipients are the accepted recipients in the form Accepts got them, at
	// least one. A sender can name the same one twice.
	Recipients []string
	// Body is the message. It ends with io.EOF only when the whole message
	// has arrived, and with ErrStopping when Stop cut it.
	Body io.Reader
}

// Outcome is how storing a message ended.
type Outcome struct{ name string }

var (
	Stored = Outcome{"stored"}
	// NotAccepted means a recipient stopped accepting mail from the sender's
	// address after the server had asked.
	NotAccepted = Outcome{"not_accepted"}
	// TooLarge and Empty are messages that no retry can deliver. The sender
	// gives up on them, so nothing else may end this way.
	TooLarge = Outcome{"too_large"}
	Empty    = Outcome{"empty"}
	// StorageFull and NotStored are failures that a retry can get past.
	StorageFull = Outcome{"storage_full"}
	NotStored   = Outcome{"not_stored"}
)

type Config struct {
	Backend Backend
	// Certificate returns the certificate for a new encrypted connection.
	Certificate func() (*tls.Certificate, error)
	Logger      *slog.Logger
}

// Server serves connections until Stop. New returns one.
type Server struct {
	backend Backend
	tls     *tls.Config
	logger  *slog.Logger

	// sessions counts the open connections.
	sessions sync.WaitGroup
	// slots holds one value for each connection from an allowed address.
	slots chan struct{}

	mu       sync.Mutex
	stopping bool
	listener net.Listener
	conns    map[*timedConn]struct{}
}

func New(config Config) *Server {
	return &Server{
		backend: config.Backend,
		tls: &tls.Config{
			MinVersion: tls.VersionTLS12,
			// For TLS 1.2 only. Go would also accept AES-CBC with SHA-1.
			CipherSuites: []uint16{
				tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
				tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
				tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
				tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
				tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
				tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
			},
			// With TLS 1.3, Go sends a ticket before the sender has finished
			// the handshake, and Exchange Online then closes the connection:
			// https://go.dev/issue/70232.
			SessionTicketsDisabled: true,
			GetCertificate:         func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return config.Certificate() },
		},
		logger: config.Logger,
		slots:  make(chan struct{}, maxConnections),
		conns:  map[*timedConn]struct{}{},
	}
}

// Waits between tries when the system can't accept a connection, as when the
// process has too many open files.
const (
	firstAcceptWait = 5 * time.Millisecond
	lastAcceptWait  = time.Second
)

// Serve accepts connections on listener, which it closes, until Stop.
func (s *Server) Serve(listener net.Listener) {
	defer listener.Close()
	if !s.listen(listener) {
		return
	}
	wait := firstAcceptWait
	for {
		conn, err := listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			s.logger.Error("smtp connection not accepted", "error", err.Error())
			time.Sleep(wait)
			wait = min(2*wait, lastAcceptWait)
			continue
		}
		wait = firstAcceptWait
		s.start(conn)
	}
}

// Stop closes the port and tells every sender that waits between commands. A
// message in progress has the grace period to arrive and be stored, and then
// its connection is cut. Stop returns after every delivery has returned. One
// that was already being committed can still be stored then. Its sender gets no
// answer and tries again, which adds nothing.
func (s *Server) Stop(grace time.Duration) {
	s.mu.Lock()
	s.stopping = true
	if s.listener != nil {
		s.listener.Close()
	}
	for conn := range s.conns {
		conn.stop()
	}
	s.mu.Unlock()

	finished := make(chan struct{})
	go func() { defer close(finished); s.sessions.Wait() }()
	select {
	case <-finished:
		return
	case <-time.After(grace):
	}
	s.mu.Lock()
	for conn := range s.conns {
		conn.cut()
	}
	s.mu.Unlock()
	<-finished
}

func (s *Server) listen(listener net.Listener) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listener = listener
	return !s.stopping
}

// start serves accepted on its own goroutine. Under the lock, so Stop either
// sees the connection or keeps it from starting.
func (s *Server) start(accepted net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		accepted.Close()
		return
	}
	conn := newTimedConn(accepted)
	s.conns[conn] = struct{}{}
	s.sessions.Go(func() {
		defer s.finish(conn)
		s.serve(conn)
	})
}

// serve talks to a sender that may connect, and answers any other without
// reading anything from it.
func (s *Server) serve(conn *timedConn) {
	from := remoteAddr(conn)
	if !s.backend.Allows(from) {
		// Nothing logs this, because scanners try every open mail port on the
		// internet.
		turnAway(conn, replyTurnedAway)
		return
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		s.backend.Refused(TooManyConnections, nil)
		turnAway(conn, replyTooManyConnections)
		return
	}
	newSession(s, conn, from).serve()
}

func turnAway(conn *timedConn, r reply) {
	// A failed write means the sender left.
	_, _ = io.WriteString(conn, string(r)+"\r\n")
}

func (s *Server) finish(conn *timedConn) {
	conn.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.conns, conn)
}

// remoteAddr is the address a connection comes from. netip.Prefix.Contains is
// false for an IPv4 address in IPv6 form and for one with a zone, so both are
// reduced to the plain address. Anything but TCP gives the zero address, which
// no network contains.
func remoteAddr(conn net.Conn) netip.Addr {
	tcp, ok := conn.RemoteAddr().(*net.TCPAddr)
	if !ok {
		return netip.Addr{}
	}
	return tcp.AddrPort().Addr().Unmap().WithZone("")
}
