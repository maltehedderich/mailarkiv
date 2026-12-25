package smtpserver

import (
	"errors"
	"net"
	"sync"
	"time"
)

// Limits on a connection. They are constants because nobody has needed others.
const (
	// maxConnections is how many connections from allowed addresses are served
	// at once. Postfix opens up to 20 to one server, so two busy ones fit.
	maxConnections = 50
	// silenceTime is how long a sender may take for its next command, or for
	// more of a message. RFC 5321 asks for at least 5 minutes.
	silenceTime = 5 * time.Minute
	// connectionTime is how long a connection may last. A message of the
	// largest size takes 20 minutes at 1 Mbit/s.
	connectionTime = time.Hour
	// handshakeTime is how long a TLS handshake may take.
	handshakeTime = time.Minute
	// replyTime is how long a reply may wait to be sent. It's short, because a
	// reply waits only once a sender has left many others unread.
	replyTime = 5 * time.Second
)

// ErrStopping ends a message, or the wait for a command, because of Stop.
var ErrStopping = errors.New("the server is stopping")

// timedConn is a connection whose reads and writes keep to the limits on time.
// Stop interrupts it, at once while it waits for a command, and only after the
// grace period while a message arrives.
type timedConn struct {
	net.Conn
	// end is when the connection has lasted for connectionTime.
	end time.Time

	mu       sync.Mutex
	stopping bool
	// inMessage is set from DATA to its reply, and keeps stop from
	// interrupting. cut clears it.
	inMessage bool
}

func newTimedConn(conn net.Conn) *timedConn {
	return &timedConn{Conn: conn, end: time.Now().Add(connectionTime)}
}

func (c *timedConn) Read(p []byte) (int, error) {
	if err := c.startRead(); err != nil {
		return 0, err
	}
	n, err := c.Conn.Read(p)
	if err != nil && c.interrupted() {
		err = ErrStopping
	}
	return n, err
}

// startRead sets the deadline of one read. Under the lock, so it can't replace
// the one with which stop interrupts.
func (c *timedConn) startRead() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopping && !c.inMessage {
		return ErrStopping
	}
	deadline := time.Now().Add(silenceTime)
	if deadline.After(c.end) {
		deadline = c.end
	}
	return c.Conn.SetReadDeadline(deadline)
}

// Write ignores end, so a sender whose time is up still learns it.
func (c *timedConn) Write(p []byte) (int, error) {
	if err := c.Conn.SetWriteDeadline(time.Now().Add(replyTime)); err != nil {
		return 0, err
	}
	return c.Conn.Write(p)
}

// startMessage reports whether a message may still begin.
func (c *timedConn) startMessage() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.inMessage = !c.stopping
	return c.inMessage
}

func (c *timedConn) endMessage() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.inMessage = false
}

// interrupted reports whether nothing more is read because of Stop.
func (c *timedConn) interrupted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopping && !c.inMessage
}

// stop ends the wait for a command. A message in progress goes on.
func (c *timedConn) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopping = true
	if !c.inMessage {
		// This fails only on a closed connection, which waits for nothing.
		_ = c.Conn.SetReadDeadline(time.Unix(0, 0))
	}
}

// cut closes the connection, whatever it is doing.
func (c *timedConn) cut() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopping, c.inMessage = true, false
	c.Conn.Close()
}
