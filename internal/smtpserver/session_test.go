package smtpserver

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/netip"
	"net/smtp"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// message is a delivery as the fake backend stored it.
type message struct {
	sender     string
	recipients []string
	body       string
}

// fakeBackend accepts recipients that begin with "known", and records what it
// stores.
type fakeBackend struct {
	// stranger is set when no recipient takes mail from the sender's address.
	stranger bool

	mu sync.Mutex
	// asked are the recipients Accepts was called with.
	asked  []string
	from   netip.Addr
	stored []message
	// refused are the refusals the server decided itself.
	refused []Refusal
	// cut counts messages whose body ended with an error.
	cut int
	// store, if set, runs instead of recording.
	store func(Delivery) Outcome
}

func (b *fakeBackend) Allows(netip.Addr) bool { return !b.stranger }

func (b *fakeBackend) Refused(refusal Refusal) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refused = append(b.refused, refusal)
}

func (b *fakeBackend) Accepts(recipient string, from netip.Addr) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked = append(b.asked, recipient)
	b.from = from
	return strings.HasPrefix(strings.ToLower(recipient), "known")
}

func (b *fakeBackend) Store(d Delivery) Outcome {
	if b.store != nil {
		return b.store(d)
	}
	body, err := io.ReadAll(d.Body)
	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil {
		b.cut++
		return NotStored
	}
	b.stored = append(b.stored, message{d.Sender, d.Recipients, string(body)})
	return Stored
}

func (b *fakeBackend) assertStored(t *testing.T, want ...message) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.stored) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(b.stored, want) {
		t.Errorf("stored %q, want %q", b.stored, want)
	}
}

var testCertificate = sync.OnceValue(func() *tls.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		panic(err)
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
})

// startServer serves backend until the test ends, and returns the server and
// its address.
func startServer(t *testing.T, backend Backend) (*Server, string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := New(Config{
		Backend:     backend,
		Certificate: func() (*tls.Certificate, error) { return testCertificate(), nil },
		Logger:      slog.New(slog.NewTextHandler(t.Output(), nil)),
	})
	served := make(chan struct{})
	go func() { defer close(served); server.Serve(listener) }()
	t.Cleanup(func() {
		server.Stop()
		<-served
	})
	return server, listener.Addr().String()
}

// peer is a sender that writes exactly the bytes a test gives it.
type peer struct {
	t      *testing.T
	conn   net.Conn
	reader *bufio.Reader
}

// dial connects and reads the greeting.
func dial(t *testing.T, addr string) *peer {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	p := &peer{t: t, conn: conn, reader: bufio.NewReader(conn)}
	p.expect("220 mailarkiv ESMTP")
	return p
}

// dialEncrypted is dial, then STARTTLS and EHLO.
func dialEncrypted(t *testing.T, addr string) *peer {
	t.Helper()
	p := dial(t, addr)
	p.startTLS()
	p.write("EHLO sender.example.test\r\n")
	p.expect("250-mailarkiv", "250-PIPELINING", "250-8BITMIME", "250-SMTPUTF8", "250-ENHANCEDSTATUSCODES",
		"250 SIZE 150000000")
	return p
}

func (p *peer) startTLS() {
	p.t.Helper()
	p.write("STARTTLS\r\n")
	p.expect("220 2.0.0 Ready to start TLS")
	conn := tls.Client(p.conn, &tls.Config{InsecureSkipVerify: true})
	if err := conn.Handshake(); err != nil {
		p.t.Fatalf("handshake: %v", err)
	}
	p.conn, p.reader = conn, bufio.NewReader(conn)
}

func (p *peer) write(s string) {
	p.t.Helper()
	if _, err := io.WriteString(p.conn, s); err != nil {
		p.t.Fatalf("send %q: %v", s, err)
	}
}

// expect reads one reply line for each of want.
func (p *peer) expect(want ...string) {
	p.t.Helper()
	for _, line := range want {
		got, err := p.reader.ReadString('\n')
		if err != nil || got != line+"\r\n" {
			p.t.Fatalf("reply %q, %v; want %q", got, err, line)
		}
	}
}

// expectClosed checks that the server says nothing more and closes. The close
// may show as a reset, when the server left something unread.
func (p *peer) expectClosed() {
	p.t.Helper()
	rest, err := io.ReadAll(p.reader)
	if len(rest) != 0 {
		p.t.Errorf("the server sent %q before it closed, want nothing", rest)
	}
	if failure, ok := errors.AsType[net.Error](err); ok && failure.Timeout() {
		p.t.Error("the server kept the connection open")
	}
}

// The standard library's client is a sender we didn't write.
func TestDeliverWithTheStandardClient(t *testing.T) {
	t.Parallel()
	backend := &fakeBackend{}
	_, addr := startServer(t, backend)
	const first = "Subject: one\r\n\r\n.dot\r\n..two\r\n\r\nGr\xfc\xdfe\r\n"
	const second = "Subject: two\r\n\r\n.\r\n"

	client, err := smtp.Dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if ok, _ := client.Extension("STARTTLS"); !ok {
		t.Fatal("STARTTLS isn't announced on a plain connection")
	}
	if err := client.StartTLS(&tls.Config{InsecureSkipVerify: true}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := client.Extension("STARTTLS"); ok {
		t.Error("STARTTLS is announced on an encrypted connection")
	}
	if _, size := client.Extension("SIZE"); size != "150000000" {
		t.Errorf("SIZE = %q, want 150000000", size)
	}
	for _, unsupported := range []string{"CHUNKING", "BINARYMIME", "AUTH", "DSN"} {
		if ok, _ := client.Extension(unsupported); ok {
			t.Errorf("%s is announced", unsupported)
		}
	}
	for _, body := range []string{first, second} {
		if err := client.Mail("anna@example.test"); err != nil {
			t.Fatal(err)
		}
		if err := client.Rcpt("known@archive.example.test"); err != nil {
			t.Fatal(err)
		}
		w, err := client.Data()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := client.Quit(); err != nil {
		t.Errorf("QUIT: %v", err)
	}

	backend.assertStored(t,
		message{"anna@example.test", []string{"known"}, first},
		message{"anna@example.test", []string{"known"}, second})
	if want := netip.MustParseAddr("127.0.0.1"); backend.from != want {
		t.Errorf("the connecting address = %v, want %v", backend.from, want)
	}
}

// A sender may send its commands without waiting for the replies.
func TestCommandsSentAhead(t *testing.T) {
	t.Parallel()
	backend := &fakeBackend{}
	_, addr := startServer(t, backend)
	p := dialEncrypted(t, addr)

	p.write("MAIL FROM:<a@example.test>\r\nRCPT TO:<known@x>\r\nRCPT TO:<other@x>\r\nRCPT TO:<known2@x>\r\nDATA\r\n")
	p.expect("250 2.1.0 OK", "250 2.1.5 OK", "451 4.7.1 Address not accepted. Try again later.", "250 2.1.5 OK",
		"354 End data with <CR><LF>.<CR><LF>")
	p.write("first\r\n.\r\nMAIL FROM:<b@example.test>\r\nRCPT TO:<known@x>\r\nDATA\r\n")
	p.expect("250 2.0.0 Archived", "250 2.1.0 OK", "250 2.1.5 OK", "354 End data with <CR><LF>.<CR><LF>")
	p.write("second\r\n.\r\nNOOP\r\nQUIT\r\n")
	p.expect("250 2.0.0 Archived", "250 2.0.0 OK", "221 2.0.0 Bye")
	p.expectClosed()

	backend.assertStored(t,
		message{"a@example.test", []string{"known", "known2"}, "first\r\n"},
		message{"b@example.test", []string{"known"}, "second\r\n"})
}

// A refused MAIL must not turn into a permanent refusal of what the sender
// already sent after it, or the sender gives up on the message.
func TestCommandsSentAheadOfARefusal(t *testing.T) {
	t.Parallel()
	backend := &fakeBackend{}
	_, addr := startServer(t, backend)

	plain := dial(t, addr)
	plain.write("EHLO x\r\nMAIL FROM:<a@example.test>\r\nRCPT TO:<known@x>\r\nDATA\r\n")
	plain.expect("250-mailarkiv", "250-PIPELINING", "250-8BITMIME", "250-SMTPUTF8", "250-ENHANCEDSTATUSCODES",
		"250-STARTTLS", "250 SIZE 150000000",
		"451 4.7.0 Encryption is required. Use STARTTLS.",
		"451 4.5.1 Out of order. Try again later.", "451 4.5.1 Out of order. Try again later.")

	encrypted := dialEncrypted(t, addr)
	encrypted.write("MAIL FROM:<a@example.test>\r\nRCPT TO:<other@x>\r\nDATA\r\n")
	encrypted.expect("250 2.1.0 OK", "451 4.7.1 Address not accepted. Try again later.",
		"451 4.5.1 Out of order. Try again later.")

	backend.assertStored(t)
}

func TestSenderAndRecipientForms(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		mail, rcpt    string
		wantSender    string
		wantRecipient string
	}{
		{"plain", "MAIL FROM:<a@example.test>", "RCPT TO:<known@x>", "a@example.test", "known"},
		{"commands in lowercase", "mail from:<a@example.test>", "rcpt to:<known@x>", "a@example.test", "known"},
		{"commands in mixed case", "Mail From:<a@example.test>", "Rcpt To:<known@x>", "a@example.test", "known"},
		{"a space after the colon", "MAIL FROM: <a@example.test>", "RCPT TO: <known@x>", "a@example.test", "known"},
		{"no sender", "MAIL FROM:<>", "RCPT TO:<known@x>", "", "known"},
		{"a non-ASCII sender", "MAIL FROM:<jörg@bücher.example> SMTPUTF8", "RCPT TO:<known@x>", "jörg@bücher.example", "known"},
		{"a sender that isn't UTF-8", "MAIL FROM:<j\xf6rg@example.test>", "RCPT TO:<known@x>", "j\xf6rg@example.test", "known"},
		{"an unusual sender", "MAIL FROM:<not an address>", "RCPT TO:<known@x>", "not an address", "known"},
		{"a quoted > in the sender", `MAIL FROM:<"a>\"b"@example.test> SIZE=1`, "RCPT TO:<known@x>", `"a>\"b"@example.test`, "known"},
		{"a quote that never closes", `MAIL FROM:<a"b@example.test>`, "RCPT TO:<known@x>", `a"b@example.test`, "known"},
		{"parameters", "MAIL FROM:<a@example.test> SIZE=2000 BODY=8BITMIME SMTPUTF8 RET=HDRS X=<y>", "RCPT TO:<known@x> NOTIFY=NEVER",
			"a@example.test", "known"},
		{"an unreadable size", "MAIL FROM:<a@example.test> SIZE=big", "RCPT TO:<known@x>", "a@example.test", "known"},
		{"letter case in the recipient", "MAIL FROM:<>", "RCPT TO:<KnOwN@X>", "", "KnOwN"},
		{"quotes around the recipient", "MAIL FROM:<>", `RCPT TO:<"known"@x>`, "", "known"},
		{"a quoted pair in the recipient", "MAIL FROM:<>", `RCPT TO:<"kn\own"@x>`, "", "known"},
		{"two @ in the recipient", "MAIL FROM:<>", `RCPT TO:<"known@y"@x>`, "", "known@y"},
		{"a recipient without a domain", "MAIL FROM:<>", "RCPT TO:<known>", "", "known"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			backend := &fakeBackend{}
			_, addr := startServer(t, backend)
			p := dialEncrypted(t, addr)

			p.write(tt.mail + "\r\n")
			p.expect("250 2.1.0 OK")
			p.write(tt.rcpt + "\r\n")
			p.expect("250 2.1.5 OK")
			p.write("DATA\r\n")
			p.expect("354 End data with <CR><LF>.<CR><LF>")
			p.write("x\r\n.\r\n")
			p.expect("250 2.0.0 Archived")

			backend.assertStored(t, message{tt.wantSender, []string{tt.wantRecipient}, "x\r\n"})
		})
	}
}

func TestCommandReplies(t *testing.T) {
	t.Parallel()
	const (
		ok           = "250 2.0.0 OK"
		outOfOrder   = "451 4.5.1 Out of order. Try again later."
		unreadable   = "451 4.5.2 Can't read the command. Try again later."
		notSupported = "502 5.5.1 Not supported."
	)
	tests := []struct {
		name string
		// Each command's reply is at the same place in replies.
		commands []string
		replies  []string
	}{
		{"HELO", []string{"HELO sender.example.test"}, []string{"250 mailarkiv"}},
		{"NOOP, RSET, and VRFY", []string{"NOOP", "noop anything", "RSET", "VRFY anna"},
			[]string{ok, ok, ok, "252 2.5.0 Can't check addresses."}},
		{"spaces after a command", []string{"RSET  "}, []string{ok}},
		{"unsupported", []string{"AUTH PLAIN AGEAYg==", "BDAT 10 LAST", "HELP", "TURN"},
			[]string{notSupported, notSupported, notSupported, notSupported}},
		{"unreadable", []string{
			"MAIL", "MAIL <a@example.test>", "MAIL FROM:a@example.test", "MAIL FROM:<a@example.test", "",
			"DATA now", "RSET now", "QUIT now", "NOOP\nNOOP",
		}, []string{
			unreadable, unreadable, unreadable, unreadable, unreadable,
			unreadable, unreadable, unreadable, unreadable + "\r\n" + ok,
		}},
		{"an unreadable recipient", []string{"MAIL FROM:<>", "RCPT TO:known@x", "RCPT TO:<known@x>"},
			[]string{"250 2.1.0 OK", unreadable, "250 2.1.5 OK"}},
		{"out of order", []string{"RCPT TO:<known@x>", "DATA", "STARTTLS", "MAIL FROM:<>", "MAIL FROM:<>", "DATA"},
			[]string{outOfOrder, outOfOrder, outOfOrder, "250 2.1.0 OK", outOfOrder, outOfOrder}},
		{"RSET forgets the message", []string{"MAIL FROM:<>", "RCPT TO:<known@x>", "RSET", "DATA", "MAIL FROM:<>"},
			[]string{"250 2.1.0 OK", "250 2.1.5 OK", ok, outOfOrder, "250 2.1.0 OK"}},
		{"HELO forgets the message", []string{"MAIL FROM:<>", "RCPT TO:<known@x>", "HELO x", "DATA"},
			[]string{"250 2.1.0 OK", "250 2.1.5 OK", "250 mailarkiv", outOfOrder}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, addr := startServer(t, &fakeBackend{})
			p := dialEncrypted(t, addr)
			for i, command := range tt.commands {
				p.write(command + "\r\n")
				p.expect(strings.Split(tt.replies[i], "\r\n")...)
			}
		})
	}
}

// A line may have 4,096 bytes with its CR LF.
func TestCommandLineLimit(t *testing.T) {
	t.Parallel()
	_, addr := startServer(t, &fakeBackend{})
	p := dialEncrypted(t, addr)

	p.write("NOOP " + strings.Repeat("x", 4096-len("NOOP \r\n")) + "\r\n")
	p.expect("250 2.0.0 OK")
	p.write("NOOP " + strings.Repeat("x", 4097-len("NOOP \r\n")) + "\r\n")
	p.expect("421 4.5.2 Line too long. Try again later.")
	p.expectClosed()
}

// A message that wasn't stored gets a temporary refusal, also when storing
// stopped before the end of the message, and the connection goes on.
func TestNotStored(t *testing.T) {
	t.Parallel()
	backend := &fakeBackend{}
	backend.store = func(d Delivery) Outcome {
		if _, err := d.Body.Read(make([]byte, 3)); err != nil {
			t.Error(err)
		}
		return NotStored
	}
	_, addr := startServer(t, backend)
	p := dialEncrypted(t, addr)

	for range 2 {
		p.write("MAIL FROM:<>\r\nRCPT TO:<known@x>\r\nDATA\r\n")
		p.expect("250 2.1.0 OK", "250 2.1.5 OK", "354 End data with <CR><LF>.<CR><LF>")
		p.write(strings.Repeat("a line\r\n", 100_000) + ".\r\n")
		p.expect("451 4.3.0 The message wasn't stored. Try again later.")
	}
}

// Without the end mark there is no message, however the connection ends.
func TestCutMessageIsNotStored(t *testing.T) {
	t.Parallel()
	for _, orderly := range []bool{true, false} {
		ended := make(chan error, 1)
		backend := &fakeBackend{}
		backend.store = func(d Delivery) Outcome {
			_, err := io.ReadAll(d.Body)
			ended <- err
			return NotStored
		}
		_, addr := startServer(t, backend)
		p := dialEncrypted(t, addr)
		raw := p.conn.(*tls.Conn).NetConn()
		p.write("MAIL FROM:<>\r\nRCPT TO:<known@x>\r\nDATA\r\n")
		p.expect("250 2.1.0 OK", "250 2.1.5 OK", "354 End data with <CR><LF>.<CR><LF>")
		p.write("Subject: cut\r\n\r\nbody\r\n.\r")

		if orderly {
			p.conn.Close()
		} else {
			raw.Close()
		}

		if err := <-ended; err == nil {
			t.Errorf("orderly %t: the cut message ended without an error", orderly)
		}
	}
}

func TestStartTLS(t *testing.T) {
	t.Parallel()

	t.Run("forgets what was said before", func(t *testing.T) {
		t.Parallel()
		_, addr := startServer(t, &fakeBackend{})
		p := dial(t, addr)
		p.write("HELO sender.example.test\r\n")
		p.expect("250 mailarkiv")
		p.startTLS()
		p.write("MAIL FROM:<>\r\n")
		p.expect("451 4.5.1 Out of order. Try again later.")
	})

	// Someone between the two could add commands to the open part of the
	// connection, and they must not count as encrypted ones.
	t.Run("closes when commands follow in the open", func(t *testing.T) {
		t.Parallel()
		backend := &fakeBackend{}
		_, addr := startServer(t, backend)
		p := dial(t, addr)
		p.write("STARTTLS\r\nEHLO x\r\nMAIL FROM:<>\r\nRCPT TO:<known@x>\r\n")
		p.expectClosed()
		if len(backend.asked) != 0 {
			t.Errorf("the server acted on recipients %q", backend.asked)
		}
	})

	t.Run("closes when the handshake isn't one", func(t *testing.T) {
		t.Parallel()
		_, addr := startServer(t, &fakeBackend{})
		p := dial(t, addr)
		p.write("STARTTLS\r\n")
		p.expect("220 2.0.0 Ready to start TLS")
		p.write("EHLO x\r\nMAIL FROM:<>\r\n")
		// The answer may hold a TLS alert, and never an SMTP reply.
		rest, _ := io.ReadAll(p.reader)
		if strings.Contains(string(rest), "mailarkiv") {
			t.Errorf("the server answered %q in the open", rest)
		}
	})

	for _, tt := range []struct {
		name   string
		config *tls.Config
		works  bool
	}{
		{"TLS 1.3", &tls.Config{MinVersion: tls.VersionTLS13}, true},
		{"TLS 1.2 with AES-GCM", &tls.Config{
			MaxVersion: tls.VersionTLS12, CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256}}, true},
		{"TLS 1.2 with ChaCha20-Poly1305", &tls.Config{
			MaxVersion: tls.VersionTLS12, CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256}}, true},
		{"TLS 1.2 with AES-CBC", &tls.Config{
			MaxVersion: tls.VersionTLS12, CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA}}, false},
		{"TLS 1.1", &tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, addr := startServer(t, &fakeBackend{})
			p := dial(t, addr)
			p.write("STARTTLS\r\n")
			p.expect("220 2.0.0 Ready to start TLS")
			tt.config.InsecureSkipVerify = true
			err := tls.Client(p.conn, tt.config).Handshake()
			if (err == nil) != tt.works {
				t.Errorf("handshake: %v, want it to work: %t", err, tt.works)
			}
		})
	}
}

// Whoever closes the catalog after Stop must not do it under a delivery.
func TestStopWaitsForDeliveries(t *testing.T) {
	t.Parallel()
	storing, release := make(chan struct{}), make(chan struct{})
	backend := &fakeBackend{}
	backend.store = func(d Delivery) Outcome {
		if _, err := io.ReadAll(d.Body); err != nil {
			t.Error(err)
		}
		close(storing)
		<-release
		return Stored
	}
	server, addr := startServer(t, backend)
	idle := dialEncrypted(t, addr)
	busy := dialEncrypted(t, addr)
	busy.write("MAIL FROM:<>\r\nRCPT TO:<known@x>\r\nDATA\r\n")
	busy.expect("250 2.1.0 OK", "250 2.1.5 OK", "354 End data with <CR><LF>.<CR><LF>")
	busy.write("x\r\n.\r\n")
	<-storing

	stopped := make(chan struct{})
	go func() { defer close(stopped); server.Stop() }()
	idle.expectClosed()
	busy.expectClosed()
	if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		conn.Close()
		t.Error("the port still accepts connections")
	}
	select {
	case <-stopped:
		t.Fatal("Stop returned while a delivery was being stored")
	default:
	}
	close(release)
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("Stop didn't return after the last delivery")
	}
}

type addrConn struct {
	net.Conn
	addr net.Addr
}

func (c addrConn) RemoteAddr() net.Addr { return c.addr }

func TestRemoteAddr(t *testing.T) {
	t.Parallel()
	tests := []struct {
		addr net.Addr
		want netip.Addr
	}{
		{&net.TCPAddr{IP: net.IPv4(192, 0, 2, 7), Port: 25}, netip.MustParseAddr("192.0.2.7")},
		{net.TCPAddrFromAddrPort(netip.MustParseAddrPort("[::ffff:192.0.2.7]:25")), netip.MustParseAddr("192.0.2.7")},
		{&net.TCPAddr{IP: net.ParseIP("2001:db8::7"), Port: 25}, netip.MustParseAddr("2001:db8::7")},
		{&net.TCPAddr{IP: net.ParseIP("fe80::7"), Zone: "eth0", Port: 25}, netip.MustParseAddr("fe80::7")},
		{&net.UnixAddr{Name: "socket"}, netip.Addr{}},
	}
	for _, tt := range tests {
		if got := remoteAddr(addrConn{addr: tt.addr}); got != tt.want {
			t.Errorf("remoteAddr of %v = %v, want %v", tt.addr, got, tt.want)
		}
	}
}
