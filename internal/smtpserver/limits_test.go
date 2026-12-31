package smtpserver

import (
	"bufio"
	"crypto/tls"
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
	greeting = "220 mailarkiv ESMTP"
	timedOut = "421 4.4.2 Timed out. Try again later."
)

// inBubble runs a test on a clock that jumps ahead whenever everyone waits, so
// the limits need no shorter values for tests.
func inBubble(t *testing.T, test func(t *testing.T)) {
	t.Helper()
	// The certificate is shared, so it can't belong to one bubble.
	testCertificate()
	synctest.Test(t, test)
}

func newTestServer(t *testing.T, backend Backend) *Server {
	return New(Config{
		Backend:     backend,
		Certificate: func() (*tls.Certificate, error) { return testCertificate(), nil },
		Logger:      slog.New(slog.NewTextHandler(t.Output(), nil)),
	})
}

// connect connects a sender without a network, which a bubble can't wait for,
// and leaves the greeting unread.
func connect(t *testing.T, server *Server) *peer {
	sender, conn := net.Pipe()
	t.Cleanup(func() { sender.Close() })
	server.start(conn)
	return &peer{t: t, conn: sender, reader: bufio.NewReader(sender)}
}

// steps take a new connection up to the point where a message ends.
var steps = []struct {
	name string
	do   func(p *peer)
	// reply is what the sender gets when it goes silent after the step, or
	// empty when the connection closes without one, after limit.
	reply string
	limit time.Duration
}{
	{"the greeting", func(p *peer) { p.expect(greeting) }, timedOut, 5 * time.Minute},
	{"HELO", func(p *peer) { p.write("HELO x\r\n"); p.expect("250 mailarkiv") }, timedOut, 5 * time.Minute},
	{"STARTTLS", func(p *peer) { p.write("STARTTLS\r\n"); p.expect("220 2.0.0 Ready to start TLS") }, "", time.Minute},
	{"the handshake", func(p *peer) { p.handshake() }, timedOut, 5 * time.Minute},
	{"HELO again", func(p *peer) { p.write("HELO x\r\n"); p.expect("250 mailarkiv") }, timedOut, 5 * time.Minute},
	{"MAIL", func(p *peer) { p.write("MAIL FROM:<>\r\n"); p.expect(senderOK) }, timedOut, 5 * time.Minute},
	{"RCPT", func(p *peer) { p.write("RCPT TO:<known@x>\r\n"); p.expect(recipientOK) }, timedOut, 5 * time.Minute},
	{"part of a command", func(p *peer) { p.write("DA") }, timedOut, 5 * time.Minute},
	{"DATA", func(p *peer) { p.write("TA\r\n"); p.expect(sendData) }, "", 5 * time.Minute},
	{"part of a message", func(p *peer) { p.write("Subject: cut\r\n\r\nbody") }, "", 5 * time.Minute},
	{"part of the end mark", func(p *peer) { p.write("\r\n.\r") }, "", 5 * time.Minute},
}

// handshakeFailure is what the server must report about a connection that
// ended after the step with this index.
func handshakeFailure(step int) []Refusal {
	if steps[step].name == "STARTTLS" {
		return []Refusal{TLSFailed}
	}
	return nil
}

func TestSilentSender(t *testing.T) {
	t.Parallel()
	for i, last := range steps {
		t.Run("after "+last.name, func(t *testing.T) {
			t.Parallel()
			inBubble(t, func(t *testing.T) {
				backend := &fakeBackend{}
				server := newTestServer(t, backend)
				p := connect(t, server)
				for _, step := range steps[:i+1] {
					step.do(p)
				}
				silent := time.Now()

				if last.reply != "" {
					p.expect(last.reply)
				}
				p.expectClosed()

				if waited := time.Since(silent); waited != last.limit {
					t.Errorf("the server waited %v, want %v", waited, last.limit)
				}
				server.sessions.Wait()
				backend.assertStored(t)
				backend.assertRefused(t, handshakeFailure(i)...)
			})
		})
	}
}

// A sender that sends a byte now and then is never silent for long, so only
// the limit on the whole connection, or on the handshake, ends it.
func TestSlowSender(t *testing.T) {
	t.Parallel()
	for i, last := range steps {
		every, limit := 4*time.Minute, time.Hour
		if last.name == "STARTTLS" {
			every, limit = 25*time.Second, time.Minute
		}
		t.Run("after "+last.name, func(t *testing.T) {
			t.Parallel()
			inBubble(t, func(t *testing.T) {
				backend := &fakeBackend{}
				server := newTestServer(t, backend)
				connected := time.Now()
				p := connect(t, server)
				for _, step := range steps[:i+1] {
					step.do(p)
				}
				sending := make(chan struct{})
				go func() {
					defer close(sending)
					for {
						// The start of a TLS record, or part of a command or
						// of a message.
						if _, err := p.conn.Write([]byte("\x16")); err != nil {
							return
						}
						time.Sleep(every)
					}
				}()

				if last.reply != "" {
					p.expect(last.reply)
				}
				p.expectClosed()

				if lasted := time.Since(connected); lasted != limit {
					t.Errorf("the connection lasted %v, want %v", lasted, limit)
				}
				<-sending
				server.sessions.Wait()
				backend.assertStored(t)
				backend.assertRefused(t, handshakeFailure(i)...)
			})
		})
	}
}

// A sender that never reads can't hold a connection with replies it leaves.
func TestSenderThatDoesNotRead(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T) {
		server := newTestServer(t, &fakeBackend{})
		connected := time.Now()
		connect(t, server)
		server.sessions.Wait()
		if lasted := time.Since(connected); lasted > 10*time.Second {
			t.Errorf("the connection lasted %v, want at most 10 s", lasted)
		}
	})
}

// Whatever a sender has said, nothing is stored without the end mark, and the
// session ends at once, however the connection does.
func TestCutConnection(t *testing.T) {
	t.Parallel()
	for i, last := range steps {
		for _, orderly := range []bool{true, false} {
			name := "without a TLS close after " + last.name
			if orderly {
				name = "with a TLS close after " + last.name
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				inBubble(t, func(t *testing.T) {
					backend := &fakeBackend{}
					server := newTestServer(t, backend)
					p := connect(t, server)
					for _, step := range steps[:i+1] {
						step.do(p)
					}
					encrypted, ok := p.conn.(*tls.Conn)
					if orderly && !ok {
						t.Skip("there is no TLS to close yet")
					}
					cut := time.Now()

					if ok && !orderly {
						encrypted.NetConn().Close()
					} else {
						p.conn.Close()
					}

					server.sessions.Wait()
					if waited := time.Since(cut); waited != 0 {
						t.Errorf("the session went on for %v", waited)
					}
					backend.assertStored(t)
					backend.assertRefused(t, handshakeFailure(i)...)
					wantCut := 0
					if slices.Contains([]string{"DATA", "part of a message", "part of the end mark"}, last.name) {
						wantCut = 1
					}
					if backend.cut != wantCut {
						t.Errorf("%d messages ended with an error, want %d", backend.cut, wantCut)
					}
				})
			})
		}
	}
}

// Strangers take no place from the mail servers that may deliver, and a place
// is free again once its connection has ended.
func TestConnectionLimit(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T) {
		const limit = 50
		backend := &fakeBackend{stranger: true}
		server := newTestServer(t, backend)
		for range limit {
			connect(t, server)
		}
		synctest.Wait()
		backend.stranger = false

		served := make([]*peer, limit)
		for i := range served {
			served[i] = connect(t, server)
			served[i].expect(greeting)
		}
		backend.assertRefused(t)
		for range 2 {
			tooMany := connect(t, server)
			tooMany.expect("421 4.3.2 Too many connections. Try again later.")
			tooMany.expectClosed()
		}
		backend.assertRefused(t, TooManyConnections, TooManyConnections)

		served[7].conn.Close()
		synctest.Wait()
		connect(t, server).expect(greeting)
		// The others weren't disturbed.
		served[8].write("NOOP\r\n")
		served[8].expect("250 2.0.0 OK")
		backend.assertRefused(t, TooManyConnections, TooManyConnections)
		server.Stop(0)
	})
}

// The message goes to the first 100, and the sender delivers to the others
// with another one.
func TestRecipientLimit(t *testing.T) {
	t.Parallel()
	backend := &fakeBackend{}
	_, addr := startServer(t, backend)
	p := dialEncrypted(t, addr)
	p.write("MAIL FROM:<>\r\n")
	p.expect(senderOK)
	for range 100 {
		p.write("RCPT TO:<unknown@x>\r\nRCPT TO:<known@x>\r\n")
		p.expect(notAccepted, recipientOK)
	}

	p.write("RCPT TO:<known101@x>\r\nRCPT TO:<known102@x>\r\nDATA\r\n")
	p.expect("452 4.5.3 Too many recipients.", "452 4.5.3 Too many recipients.", sendData)
	p.write("x\r\n.\r\n")
	p.expect(archived)
	p.write("MAIL FROM:<>\r\nRCPT TO:<known101@x>\r\n")
	p.expect(senderOK, recipientOK)

	backend.assertStored(t, message{"", slices.Repeat([]string{"known"}, 100), "x\r\n"})
	backend.assertRefused(t)
}

// Stopping tells a sender that waits between commands, wherever it stands, and
// ends a handshake, which can't carry a reply. Neither is the sender's fault.
func TestStopBetweenCommands(t *testing.T) {
	t.Parallel()
	for i, last := range steps {
		if strings.HasPrefix(last.name, "part of") || last.name == "DATA" {
			continue
		}
		t.Run("after "+last.name, func(t *testing.T) {
			t.Parallel()
			inBubble(t, func(t *testing.T) {
				backend := &fakeBackend{}
				server := newTestServer(t, backend)
				p := connect(t, server)
				for _, step := range steps[:i+1] {
					step.do(p)
				}
				synctest.Wait()
				began := time.Now()
				stopped := make(chan struct{})
				go func() { defer close(stopped); server.Stop(time.Minute) }()

				if last.reply != "" {
					p.expect("421 4.3.2 Shutting down. Try again later.")
				}
				p.expectClosed()

				<-stopped
				if waited := time.Since(began); waited != 0 {
					t.Errorf("Stop took %v, want no wait", waited)
				}
				backend.assertRefused(t)
			})
		})
	}
}

// A message that arrives and is stored within the grace period is confirmed.
// The commands behind it get the notice.
func TestStopLetsAMessageFinish(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T) {
		backend := &fakeBackend{}
		server := newTestServer(t, backend)
		p := connect(t, server)
		for _, step := range steps[:10] {
			step.do(p)
		}
		stopped := make(chan struct{})
		go func() { defer close(stopped); server.Stop(5 * time.Second) }()

		time.Sleep(4 * time.Second)
		p.write(" and end\r\n.\r\nMAIL FROM:<>\r\n")
		p.expect(archived, "421 4.3.2 Shutting down. Try again later.")
		p.expectClosed()

		<-stopped
		backend.assertStored(t, message{"", []string{"known"}, "Subject: cut\r\n\r\nbody and end\r\n"})
	})
}

// A message that doesn't arrive within the grace period is cut without a
// reply, and the backend can tell that its sender isn't at fault.
func TestStopCutsAStalledMessage(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T) {
		backend := &fakeBackend{}
		var ended error
		backend.store = func(d Delivery) Outcome {
			_, ended = io.ReadAll(d.Body)
			return NotStored
		}
		server := newTestServer(t, backend)
		p := connect(t, server)
		for _, step := range steps[:10] {
			step.do(p)
		}
		began := time.Now()

		stopped := make(chan struct{})
		go func() { defer close(stopped); server.Stop(5 * time.Second) }()
		p.expectClosed()

		<-stopped
		if waited := time.Since(began); waited != 5*time.Second {
			t.Errorf("Stop took %v, want the grace period of 5 s", waited)
		}
		if ended != ErrStopping {
			t.Errorf("the message ended with %v, want ErrStopping", ended)
		}
	})
}

// Whoever closes the catalog after Stop must not do it under a delivery, also
// when storing it takes longer than the grace period.
func TestStopWaitsForAMessageBeingStored(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T) {
		const storing = time.Minute
		backend := &fakeBackend{}
		backend.store = func(d Delivery) Outcome {
			outcome := backend.record(d)
			time.Sleep(storing)
			return outcome
		}
		server := newTestServer(t, backend)
		p := connect(t, server)
		for _, step := range steps[:10] {
			step.do(p)
		}
		p.write("\r\n.\r\n")
		synctest.Wait()
		began := time.Now()

		stopped := make(chan struct{})
		go func() { defer close(stopped); server.Stop(5 * time.Second) }()
		p.expectClosed()
		if waited := time.Since(began); waited != 5*time.Second {
			t.Errorf("the connection closed after %v, want the grace period of 5 s", waited)
		}

		<-stopped
		if waited := time.Since(began); waited != storing {
			t.Errorf("Stop returned after %v, want it to wait %v for the message", waited, storing)
		}
		backend.assertStored(t, message{"", []string{"known"}, "Subject: cut\r\n\r\nbody\r\n"})
	})
}

func TestStopClosesThePort(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := newTestServer(t, &fakeBackend{})
	served := make(chan struct{})
	go func() { defer close(served); server.Serve(listener) }()
	p := dialEncrypted(t, listener.Addr().String())
	stopped := make(chan struct{})
	go func() { defer close(stopped); server.Stop(time.Minute); <-served }()

	p.expect("421 4.3.2 Shutting down. Try again later.")
	p.expectClosed()

	select {
	case <-stopped:
	case <-time.After(20 * time.Second):
		t.Fatal("Stop didn't return after the last connection")
	}
	// Another test may listen on the freed port by now, so a dial proves nothing.
	if _, err := listener.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Accept = %v, want the port closed", err)
	}
}
