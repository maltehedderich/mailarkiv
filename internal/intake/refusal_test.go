package intake

import (
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/smtpserver"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

const notAccepted = "451 4.7.1 Address not accepted. Try again later."

// fromAnywhere gives every connection the address a test picks, because tests
// can connect only from this host.
type fromAnywhere struct {
	net.Listener
	mu   sync.Mutex
	from netip.Addr
}

func (l *fromAnywhere) pick(from netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.from = from
}

func (l *fromAnywhere) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return connFrom{conn, net.TCPAddrFromAddrPort(netip.AddrPortFrom(l.from, 25))}, nil
}

type connFrom struct {
	net.Conn
	from net.Addr
}

func (c connFrom) RemoteAddr() net.Addr { return c.from }

// serve opens an SMTP port for the intake until the test ends.
func (f *fixture) serve(t *testing.T) *fromAnywhere {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	from := &fromAnywhere{Listener: listener}
	server := smtpserver.New(smtpserver.Config{Backend: f.intake, Certificate: f.intake.Certificate, Logger: f.logger})
	served := make(chan struct{})
	go func() { defer close(served); server.Serve(from) }()
	t.Cleanup(func() {
		server.Stop(0)
		<-served
	})
	return from
}

// Of every network, address, and encryption, only a source's current address
// from one of that source's networks, encrypted, stores anything.
func TestOnlyTheRightDeliveryIsStored(t *testing.T) {
	const (
		turnedAway   = "421 4.7.1 Not accepted from this network. Try again later."
		noEncryption = "451 4.7.0 Encryption is required. Use STARTTLS."
		archived     = "250 2.0.0 Archived"
		sender       = "private@example.test"
	)
	f := newFixture(t)
	office := f.add(t, "Office", "192.0.2.0/24", "2001:db8:1::/64")
	branch := f.add(t, "Branch", "198.51.100.0/24", "2001:db8:2::/64")
	replaced := office.Address
	office = f.replaceAddress(t, office.ID)
	listener := f.serve(t)

	networks := []struct {
		name string
		// allowedBy is nil for a network that no source allows.
		allowedBy *SourceDetails
		addresses []string
	}{
		{"the office", &office, []string{"192.0.2.7", "2001:db8:1::7", "::ffff:192.0.2.7"}},
		{"the branch", &branch, []string{"198.51.100.7", "2001:db8:2::7", "::ffff:198.51.100.7"}},
		{"elsewhere", nil, []string{"203.0.113.7", "2001:db8:3::7", "::ffff:203.0.113.7"}},
	}
	recipients := []struct {
		name, address string
		// source is nil for an address that no source has.
		source *SourceDetails
	}{
		{"the office's address", office.Address, &office},
		{"the branch's address", branch.Address, &branch},
		{"the office's replaced address", replaced, nil},
		{"a made-up address", strings.Repeat("a", 26), nil},
	}
	stored := 0
	for _, network := range networks {
		for _, address := range network.addresses {
			for _, recipient := range recipients {
				for _, encrypted := range []bool{true, false} {
					name := fmt.Sprintf("%s from %s, encrypted %t", recipient.name, address, encrypted)
					listener.pick(netip.MustParseAddr(address))
					deliver := testutil.DeliverSMTP
					if !encrypted {
						deliver = testutil.DeliverSMTPInTheOpen
					}
					logged := len(f.log.Lines(t, "delivery refused"))
					content := []byte("Subject: " + name + "\r\n\r\nBody\r\n")

					replies := deliver(t, listener.Addr().String(), sender, []string{testutil.SMTPAddress(recipient.address)}, content)

					// refused is the reason the log must give, with the source
					// when it's known.
					var refused string
					var sourceID any
					got, want := replies.Message, archived
					switch {
					case network.allowedBy == nil:
						got, want = replies.Greeting, turnedAway
					case !encrypted:
						got, want, refused = replies.Mail, noEncryption, "no_encryption"
					case recipient.source == nil:
						got, want, refused = replies.Recipients[0], notAccepted, "unknown_address"
					case recipient.source != network.allowedBy:
						got, want, refused = replies.Recipients[0], notAccepted, "network_not_allowed"
						sourceID = float64(recipient.source.ID)
					default:
						stored++
					}
					if got != want {
						t.Errorf("%s: the reply is %q, want %q", name, got, want)
					}
					if n := f.count(t, "SELECT COUNT(*) FROM message"); n != stored {
						t.Fatalf("%s: %d messages, want %d", name, n, stored)
					}
					lines := f.log.Lines(t, "delivery refused")[logged:]
					if refused == "" {
						if len(lines) != 0 {
							t.Errorf("%s: the log has %v, want no refusal", name, lines)
						}
					} else if len(lines) != 1 || lines[0]["level"] != "WARN" || lines[0]["reason"] != refused || lines[0]["source_id"] != sourceID {
						t.Errorf("%s: the log has %v, want one WARN for %s with source %v", name, lines, refused, sourceID)
					}
				}
			}
		}
	}
	if stored != 6 {
		t.Errorf("%d deliveries were right, want one for each address of the two sources' networks", stored)
	}
	for _, private := range []string{office.Address, branch.Address, replaced, strings.Repeat("a", 26), sender, "Subject",
		"192.0.2.", "198.51.100.", "203.0.113.", "2001:db8"} {
		if strings.Contains(f.log.String(), private) {
			t.Errorf("the log holds %q", private)
		}
	}
}

// during runs a function once, when a reader reaches it.
type during func()

func (run during) Read([]byte) (int, error) {
	run()
	return 0, io.EOF
}

// sourceChange is a change that ends deliveries to a source's address, or
// from 192.0.2.1.
type sourceChange struct {
	name   string
	change func(t *testing.T, f *fixture, source SourceDetails)
	reason string
}

var endingChanges = []sourceChange{
	{"a replacement", func(t *testing.T, f *fixture, source SourceDetails) { f.replaceAddress(t, source.ID) }, "unknown_address"},
	{"a removal", func(t *testing.T, f *fixture, source SourceDetails) { f.remove(t, source.ID) }, "unknown_address"},
	{"a network taken off the list", func(t *testing.T, f *fixture, source SourceDetails) {
		f.edit(t, source.ID, EditInput{Networks: &[]string{"198.51.100.0/24"}})
	}, "network_not_allowed"},
}

// A transfer that began before a change can't outlive it.
func TestChangeDuringATransfer(t *testing.T) {
	for _, tt := range endingChanges {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			postfix := f.add(t, "Postfix", "192.0.2.1")
			exchange := f.add(t, "Exchange", "192.0.2.1")

			outcome := f.intake.Store(smtpserver.Delivery{
				From: allowedAddress, Sender: "private@example.test", Recipients: []string{exchange.Address, postfix.Address},
				Body: io.MultiReader(message("changed"), during(func() { tt.change(t, f, postfix) }), strings.NewReader("The end\r\n")),
			})

			if outcome != smtpserver.NotAccepted {
				t.Errorf("the delivery ended as %v, want not accepted", outcome)
			}
			if n := f.count(t, "SELECT (SELECT COUNT(*) FROM message) + (SELECT COUNT(*) FROM smtp_source_delivery)"); n != 0 {
				t.Errorf("the delivery left %d rows, want none", n)
			}
			if left, err := os.ReadDir(filepath.Join(f.dataDir, "tmp")); err != nil || len(left) != 0 {
				t.Errorf("the delivery left the temp files %v, %v", left, err)
			}
			if refused := f.log.Lines(t, "delivery refused"); len(refused) != 1 || refused[0]["reason"] != tt.reason {
				t.Errorf("the log has %v, want one refusal for %s", refused, tt.reason)
			}
			for _, private := range []string{"private", postfix.Address, exchange.Address, "192.0.2.1"} {
				if strings.Contains(f.log.String(), private) {
					t.Errorf("the log holds %q:\n%s", private, f.log.String())
				}
			}
			// Neither a delivery nor a change waits for the one that ended.
			if outcome := f.store("the next one", exchange); outcome != smtpserver.Stored {
				t.Errorf("the next delivery ended as %v, want stored", outcome)
			}
			f.replaceAddress(t, exchange.ID)
		})
	}
}

// A change that leaves the address and the network alone doesn't cost the
// sender another try.
func TestHarmlessChangeDuringATransfer(t *testing.T) {
	f := newFixture(t)
	postfix := f.add(t, "Postfix", "192.0.2.1")
	exchange := f.add(t, "Exchange", "192.0.2.1")
	change := func() {
		name := "Office"
		f.edit(t, postfix.ID, EditInput{Name: &name, Networks: &[]string{"198.51.100.7", "192.0.2.0/24"}, JournalReports: new(true)})
		f.remove(t, exchange.ID)
	}

	outcome := f.intake.Store(smtpserver.Delivery{
		From: allowedAddress, Recipients: []string{postfix.Address}, Body: io.MultiReader(message("kept"), during(change)),
	})

	if n := f.deliveries(t, postfix); outcome != smtpserver.Stored || n != 1 {
		t.Errorf("the delivery ended as %v with %d messages, want stored with 1", outcome, n)
	}
}

// Once the last check has passed, a change waits until the message is stored.
// Otherwise the message could arrive after the change was confirmed.
func TestChangeWaitsForADeliveryBeingStored(t *testing.T) {
	for _, tt := range endingChanges {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			source := f.add(t, "Postfix", "192.0.2.1")
			// The archive needs a shared lock on this directory to store a
			// message, so an exclusive one holds the delivery after its check.
			blobs, err := os.Open(filepath.Join(f.dataDir, "blobs"))
			if err != nil {
				t.Fatal(err)
			}
			defer blobs.Close()
			if err := syscall.Flock(int(blobs.Fd()), syscall.LOCK_EX); err != nil {
				t.Fatal(err)
			}
			outcome := make(chan smtpserver.Outcome, 1)
			go func() { outcome <- f.store("being stored", source) }()
			for deadline := time.Now().Add(10 * time.Second); f.intake.changes.TryLock(); time.Sleep(time.Millisecond) {
				f.intake.changes.Unlock()
				if time.Now().After(deadline) {
					t.Fatal("the delivery didn't reach its last check")
				}
			}

			changed := make(chan struct{})
			go func() { defer close(changed); tt.change(t, f, source) }()
			select {
			case <-changed:
				t.Error("the change was confirmed while the message was being stored")
			case <-time.After(50 * time.Millisecond):
			}
			if err := syscall.Flock(int(blobs.Fd()), syscall.LOCK_UN); err != nil {
				t.Fatal(err)
			}

			if got := <-outcome; got != smtpserver.Stored {
				t.Errorf("the delivery ended as %v, want stored", got)
			}
			<-changed
			if n := f.count(t, "SELECT COUNT(*) FROM source_observation"); n != 1 {
				t.Errorf("%d history entries, want the delivery's", n)
			}
			if outcome := f.store("after the change", source); outcome != smtpserver.NotAccepted {
				t.Errorf("a delivery after the change ended as %v, want not accepted", outcome)
			}
		})
	}
}

// Senders deliver without a pause while a source changes. Nothing arrives
// after the change is confirmed, and everything confirmed is there.
func TestChangeAmongDeliveries(t *testing.T) {
	for _, tt := range endingChanges {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			source := f.add(t, "Postfix", "192.0.2.1")
			const senders = 4
			confirmed := make([]int, senders)
			storedOne := make(chan struct{}, senders)
			var sending sync.WaitGroup
			for sender := range senders {
				sending.Go(func() {
					for f.store(fmt.Sprintf("%d from %d", confirmed[sender], sender), source) == smtpserver.Stored {
						if confirmed[sender]++; confirmed[sender] == 1 {
							storedOne <- struct{}{}
						}
					}
				})
			}
			for range senders {
				<-storedOne
			}

			tt.change(t, f, source)

			atChange := f.count(t, "SELECT COUNT(*) FROM message")
			sending.Wait()
			total := 0
			for _, n := range confirmed {
				total += n
			}
			if after := f.count(t, "SELECT COUNT(*) FROM message"); after != atChange || after != total {
				t.Errorf("%d messages when the change was confirmed and %d later, want the %d confirmed ones both times", atChange, after, total)
			}
			reasons := f.log.Lines(t, "delivery refused")
			if len(reasons) != senders || slices.ContainsFunc(reasons, func(line map[string]any) bool { return line["reason"] != tt.reason }) {
				t.Errorf("the log has %v, want one refusal for %s from each sender", reasons, tt.reason)
			}
		})
	}
}
