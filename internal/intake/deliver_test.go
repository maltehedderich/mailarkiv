package intake

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/smtp"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/smtpserver"
)

var allowedAddress = netip.MustParseAddr("192.0.2.1")

func message(subject string) io.Reader {
	return strings.NewReader("Subject: " + subject + "\r\n\r\nBody\r\n")
}

// store delivers a message to sources that allow 192.0.2.1.
func (f *fixture) store(subject string, sources ...SourceDetails) smtpserver.Outcome {
	recipients := make([]string, len(sources))
	for i, source := range sources {
		recipients[i] = source.Address
	}
	return f.intake.Store(smtpserver.Delivery{
		From: allowedAddress, Sender: "sender@example.test", Recipients: recipients, Body: message(subject),
	})
}

func (f *fixture) deliveries(t *testing.T, source SourceDetails) int {
	t.Helper()
	read, err := f.intake.Source(context.Background(), source.ID)
	if err != nil {
		t.Fatal(err)
	}
	return read.Archived
}

func TestAccepts(t *testing.T) {
	f := newFixture(t)
	postfix := f.add(t, "Postfix", "192.0.2.0/24", "2001:db8::/64")
	exchange := f.add(t, "Exchange", "198.51.100.7")
	removed := f.add(t, "Old", "192.0.2.0/24")
	f.remove(t, removed.ID)

	for _, intake := range []struct {
		name string
		*Intake
	}{{"since they were added", f.intake}, {"after a restart", f.reopen(t, true)}} {
		for _, tt := range []struct {
			name      string
			recipient string
			from      string
			want      bool
		}{
			{"an allowed network", postfix.Address, "192.0.2.200", true},
			{"an allowed IPv6 network", postfix.Address, "2001:db8::9", true},
			{"capital letters", strings.ToUpper(postfix.Address), "192.0.2.200", true},
			{"another network", postfix.Address, "192.0.3.1", false},
			{"another IPv6 network", postfix.Address, "2001:db8:0:1::1", false},
			{"another source's network", postfix.Address, "198.51.100.7", false},
			{"the other source", exchange.Address, "198.51.100.7", true},
			{"the other source from this network", exchange.Address, "192.0.2.200", false},
			{"no address", "", "192.0.2.200", false},
			{"an unknown address", strings.Repeat("a", 26), "192.0.2.200", false},
			{"part of an address", postfix.Address[:25], "192.0.2.200", false},
			{"more than an address", postfix.Address + "a", "192.0.2.200", false},
			{"an address with a tag", postfix.Address + "+journal", "192.0.2.200", false},
		} {
			if got := intake.Accepts(tt.recipient, netip.MustParseAddr(tt.from)); got != tt.want {
				t.Errorf("%s, %s: Accepts = %t, want %t", intake.name, tt.name, got, tt.want)
			}
		}
		if intake.Accepts(removed.Address, allowedAddress) {
			t.Errorf("%s: a removed source accepts a delivery", intake.name)
		}
	}
}

// Only an address that some source allows may talk to the server at all.
func TestAllows(t *testing.T) {
	f := newFixture(t)
	if f.intake.Allows(allowedAddress) {
		t.Error("without a source, an address is allowed")
	}
	f.add(t, "Postfix", "192.0.2.0/24")
	exchange := f.add(t, "Exchange", "198.51.100.7", "2001:db8::/64")
	assert := func(name string, intake *Intake, want map[string]bool) {
		t.Helper()
		for address, allowed := range want {
			if got := intake.Allows(netip.MustParseAddr(address)); got != allowed {
				t.Errorf("%s: Allows(%s) = %t, want %t", name, address, got, allowed)
			}
		}
	}
	both := map[string]bool{
		"192.0.2.200": true, "198.51.100.7": true, "2001:db8::9": true,
		"192.0.3.1": false, "198.51.100.8": false, "2001:db8:0:1::1": false,
	}
	assert("two sources", f.intake, both)
	assert("after a restart", f.reopen(t, true), both)

	f.edit(t, exchange.ID, EditInput{Networks: &[]string{"203.0.113.0/24"}})
	assert("after a change of networks", f.intake,
		map[string]bool{"192.0.2.200": true, "203.0.113.9": true, "198.51.100.7": false, "2001:db8::9": false})
	f.remove(t, exchange.ID)
	assert("after a removal", f.intake, map[string]bool{"192.0.2.200": true, "203.0.113.9": false})
}

func TestStore(t *testing.T) {
	f := newFixture(t)
	postfix := f.add(t, "Postfix", "192.0.2.1")
	exchange := f.add(t, "Exchange", "192.0.2.1")
	elsewhere := f.add(t, "Elsewhere", "198.51.100.7")

	// The same address twice, once in capital letters, is one source.
	outcome := f.intake.Store(smtpserver.Delivery{
		From: allowedAddress, Sender: "anna@example.test", Body: message("shared"),
		Recipients: []string{postfix.Address, strings.ToUpper(postfix.Address), exchange.Address},
	})
	if outcome != smtpserver.Stored {
		t.Fatalf("the delivery ended as %v, want stored", outcome)
	}
	for _, source := range []SourceDetails{postfix, exchange} {
		if n := f.deliveries(t, source); n != 1 {
			t.Errorf("%s has %d messages, want 1", source.Name, n)
		}
	}
	if n := f.count(t, "SELECT COUNT(*) FROM source_observation"); n != 2 {
		t.Errorf("the message has %d entries, want 2", n)
	}

	// The session asked before, but the sources may have changed since. The
	// one reply covers every recipient, so one that isn't accepted refuses the
	// message for all.
	if outcome := f.store("not for both", postfix, elsewhere); outcome != smtpserver.NotAccepted {
		t.Errorf("a delivery from a network that isn't allowed ended as %v, want not accepted", outcome)
	}
	if n := f.count(t, "SELECT COUNT(*) FROM message"); n != 1 {
		t.Errorf("%d messages, want 1", n)
	}
}

func TestStoreEnvelopeSender(t *testing.T) {
	for _, tt := range []struct {
		name, sender string
		want         *string
	}{
		{"an address", "Anna@Example.test", new("Anna@Example.test")},
		{"none", "", nil},
		{"UTF-8", "jörg@example.test", new("jörg@example.test")},
		{"bytes that aren't UTF-8", "j\xf6rg@example.test", new("j\uFFFDrg@example.test")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			source := f.add(t, "Postfix", "192.0.2.1")
			outcome := f.intake.Store(smtpserver.Delivery{
				From: allowedAddress, Sender: tt.sender, Recipients: []string{source.Address}, Body: message("sender"),
			})
			if outcome != smtpserver.Stored {
				t.Fatalf("the delivery ended as %v, want stored", outcome)
			}
			history, err := f.archive.History(context.Background(), 1)
			if err != nil || len(history.Entries) != 1 {
				t.Fatalf("History = %+v, %v; want one entry", history, err)
			}
			entry, ok := history.Entries[0].(archive.DeliveryEntry)
			if !ok || entry.SourceID != source.ID || (entry.EnvelopeSender == nil) != (tt.want == nil) ||
				tt.want != nil && *entry.EnvelopeSender != *tt.want {
				t.Errorf("the entry is %+v, want source %d and the sender %q", history.Entries[0], source.ID, tt.sender)
			}
		})
	}
}

// The sender keeps its copy unless the message is stored, or no retry could
// deliver it. The log says once why, and for which source.
func TestStoreFailure(t *testing.T) {
	body := "Subject: private subject\r\n\r\nBody\r\n"
	for _, tt := range []struct {
		name   string
		body   io.Reader
		breaks func(t *testing.T, f *fixture)
		want   smtpserver.Outcome
		// refused is the reason in the log for each source, and err its error.
		refused, err string
		// category is set when the archive logs a storage failure instead.
		category string
	}{
		{name: "an empty message", body: strings.NewReader(""), want: smtpserver.Empty, refused: "empty"},
		{name: "a message over the limit", body: io.LimitReader(endless{}, archive.MaxSize+1),
			want: smtpserver.TooLarge, refused: "too_large"},
		{name: "a cut message", body: io.MultiReader(strings.NewReader(body), failingReader{io.ErrUnexpectedEOF}),
			want: smtpserver.NotStored, refused: "interrupted", err: "unexpected EOF"},
		{name: "a message cut before its first byte", body: failingReader{io.ErrUnexpectedEOF},
			want: smtpserver.NotStored, refused: "interrupted", err: "unexpected EOF"},
		{name: "a message whose sender went silent", want: smtpserver.NotStored, refused: "interrupted", err: "read tcp: i/o timeout",
			body: io.MultiReader(strings.NewReader(body), failingReader{&net.OpError{
				Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded,
				Source: &net.TCPAddr{IP: net.IPv4(198, 51, 100, 9), Port: 25}, Addr: &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 4711},
			}})},
		{name: "a message cut because the server stops", want: smtpserver.NotStored,
			body: io.MultiReader(strings.NewReader(body), failingReader{smtpserver.ErrStopping})},
		{name: "no storage", body: strings.NewReader(body), want: smtpserver.NotStored, category: "storage_write_failed",
			breaks: func(t *testing.T, f *fixture) {
				tmp := filepath.Join(f.dataDir, "tmp")
				if err := os.Remove(tmp); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(tmp, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "a failed catalog", body: strings.NewReader(body), want: smtpserver.NotStored, category: "catalog_write_failed",
			breaks: func(t *testing.T, f *fixture) {
				if _, err := f.db.Writer.Exec("CREATE TRIGGER hold BEFORE INSERT ON message BEGIN SELECT RAISE(ABORT, 'held'); END"); err != nil {
					t.Fatal(err)
				}
			}},
		// The archive can't say whether it has the message, so it stores
		// nothing and returns an error instead of a result.
		{name: "an unreadable catalog", body: strings.NewReader(body), want: smtpserver.NotStored, category: "catalog_write_failed",
			breaks: func(t *testing.T, f *fixture) {
				if err := f.db.Reader.Close(); err != nil {
					t.Fatal(err)
				}
			}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			postfix := f.add(t, "Postfix", "192.0.2.1")
			exchange := f.add(t, "Exchange", "192.0.2.1")
			if tt.breaks != nil {
				tt.breaks(t, f)
			}

			outcome := f.intake.Store(smtpserver.Delivery{
				From: allowedAddress, Sender: "private@example.test", Body: tt.body,
				Recipients: []string{postfix.Address, exchange.Address},
			})

			if outcome != tt.want {
				t.Errorf("the delivery ended as %v, want %v", outcome, tt.want)
			}
			var messages int
			if err := f.db.Writer.QueryRow("SELECT COUNT(*) FROM message").Scan(&messages); err != nil || messages != 0 {
				t.Errorf("%d messages, %v; want none", messages, err)
			}
			refused := f.log.Lines(t, "delivery refused")
			if tt.refused == "" {
				if len(refused) != 0 {
					t.Errorf("the log has %v, want no refusal", refused)
				}
			} else {
				if len(refused) != 2 {
					t.Fatalf("the log has %v, want one refusal for each source", refused)
				}
				for i, source := range []SourceDetails{postfix, exchange} {
					line := refused[i]
					var wantErr any
					if tt.err != "" {
						wantErr = tt.err
					}
					if line["level"] != "WARN" || line["reason"] != tt.refused || line["source_id"] != float64(source.ID) || line["error"] != wantErr {
						t.Errorf("the log has %v, want WARN for %s with source %d and the error %v", line, tt.refused, source.ID, wantErr)
					}
				}
			}
			failed := f.log.Lines(t, "delivery not stored")
			if tt.category == "" {
				if len(failed) != 0 {
					t.Errorf("the log has %v, want no storage failure", failed)
				}
			} else if len(failed) != 1 || failed[0]["level"] != "ERROR" || failed[0]["category"] != tt.category || failed[0]["error"] == nil {
				t.Errorf("the log has %v, want the failure once at ERROR as %s with its cause", failed, tt.category)
			}
			if tt.category != "" {
				counted, _ := f.intake.refusals.snapshot()
				if len(counted) != 2 || counted[0].reason.String() != tt.category || counted[0].count != 1 ||
					counted[1].reason.String() != tt.category || counted[1].count != 1 {
					t.Errorf("the refusals are %+v, want one %s for each source", counted, tt.category)
				}
			}
			for _, private := range []string{"private", postfix.Address, exchange.Address, "192.0.2.1", "198.51.100.9"} {
				if strings.Contains(f.log.String(), private) {
					t.Errorf("the log holds %q:\n%s", private, f.log.String())
				}
			}
			assertUnlocked(t, f)
		})
	}
}

// assertUnlocked checks that no delivery still holds up a change of a source.
func assertUnlocked(t *testing.T, f *fixture) {
	t.Helper()
	if !f.intake.changes.TryLock() {
		t.Fatal("the delivery still holds up changes")
	}
	f.intake.changes.Unlock()
}

// failingReader fails as a message does whose connection ended.
type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

type endless struct{}

func (endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

// The server refuses a message by its declared size before the archive sees
// it, so both must have the same limit.
func TestAnnouncedSizeIsTheArchivesLimit(t *testing.T) {
	f := newFixture(t)
	f.add(t, "Postfix", "192.0.2.1")
	listener := f.serve(t)
	listener.pick(allowedAddress)
	client, err := smtp.Dial(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.StartTLS(&tls.Config{InsecureSkipVerify: true}); err != nil {
		t.Fatal(err)
	}
	if _, size := client.Extension("SIZE"); size != strconv.Itoa(archive.MaxSize) {
		t.Errorf("the server announces SIZE %s, want %d", size, archive.MaxSize)
	}
	declare := func(size int) error {
		if err := client.Text.PrintfLine("MAIL FROM:<> SIZE=%d", size); err != nil {
			t.Fatal(err)
		}
		_, _, err := client.Text.ReadResponse(250)
		return err
	}

	refusal, ok := errors.AsType[*textproto.Error](declare(archive.MaxSize + 1))
	if !ok || refusal.Code != 552 || refusal.Msg != "5.3.4 The message is too large." {
		t.Errorf("a size over the limit got %v, want a permanent refusal", refusal)
	}
	if err := declare(archive.MaxSize); err != nil {
		t.Errorf("the largest size got %v, want it accepted", err)
	}

	refused := f.log.Lines(t, "delivery refused")
	if len(refused) != 1 || refused[0]["level"] != "WARN" || refused[0]["reason"] != "too_large" {
		t.Errorf("the log has %v, want one WARN for too_large", refused)
	}
}

// What the server refuses by itself is logged with its reason, and with the
// error of a failed handshake.
func TestServerRefusalsAreLogged(t *testing.T) {
	f := newFixture(t)
	f.add(t, "Postfix", "192.0.2.1")
	listener := f.serve(t)
	listener.pick(allowedAddress)
	client, err := smtp.Dial(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Text.PrintfLine("MAIL private@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.Text.ReadResponse(451); err != nil {
		t.Fatal(err)
	}
	if err := client.Text.PrintfLine("RSET private"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.Text.ReadResponse(451); err != nil {
		t.Fatal(err)
	}
	// This client doesn't trust the temporary certificate.
	if err := client.StartTLS(&tls.Config{ServerName: "archive.example.test"}); err == nil {
		t.Fatal("the client trusts the certificate")
	}

	var refused []map[string]any
	for deadline := time.Now().Add(10 * time.Second); len(refused) < 3 && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		refused = f.log.Lines(t, "delivery refused")
	}
	if len(refused) != 3 || refused[0]["reason"] != "no_encryption" || refused[1]["reason"] != "unreadable_command" ||
		refused[2]["reason"] != "tls_failed" || refused[2]["error"] != "remote error: tls: bad certificate" {
		t.Errorf("the log has %v, want no_encryption, unreadable_command, and tls_failed with its error", refused)
	}
	if strings.Contains(f.log.String(), "private") || strings.Contains(f.log.String(), "192.0.2.1") {
		t.Errorf("the log holds an address:\n%s", f.log.String())
	}
}
