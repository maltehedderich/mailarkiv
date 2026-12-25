package intake

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

// The sender keeps its copy unless the reply says stored.
func TestStoreFailure(t *testing.T) {
	body := "Subject: private subject\r\n\r\nBody\r\n"
	for _, tt := range []struct {
		name   string
		body   io.Reader
		breaks func(t *testing.T, f *fixture)
		// logged is set when the log must name the failure.
		logged bool
	}{
		{name: "an empty message", body: strings.NewReader("")},
		{name: "a cut message", body: io.MultiReader(strings.NewReader(body), cutReader{})},
		{name: "a message over the limit", body: io.LimitReader(endless{}, archive.MaxSize+1)},
		{name: "no storage", body: strings.NewReader(body), logged: true, breaks: func(t *testing.T, f *fixture) {
			tmp := filepath.Join(f.dataDir, "tmp")
			if err := os.Remove(tmp); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(tmp, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a failed catalog", body: strings.NewReader(body), logged: true, breaks: func(t *testing.T, f *fixture) {
			if _, err := f.db.Writer.Exec("CREATE TRIGGER hold BEFORE INSERT ON message BEGIN SELECT RAISE(ABORT, 'held'); END"); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			source := f.add(t, "Postfix", "192.0.2.1")
			if tt.breaks != nil {
				tt.breaks(t, f)
			}

			outcome := f.intake.Store(smtpserver.Delivery{
				From: allowedAddress, Sender: "private@example.test", Recipients: []string{source.Address}, Body: tt.body,
			})

			if outcome != smtpserver.NotStored {
				t.Errorf("the delivery ended as %v, want not stored", outcome)
			}
			if n := f.count(t, "SELECT COUNT(*) FROM message"); n != 0 {
				t.Errorf("%d messages, want none", n)
			}
			if failed := f.log.Lines(t, "delivery not stored"); (len(failed) == 1) != tt.logged {
				t.Errorf("the log has %v, want the failure logged once: %t", failed, tt.logged)
			}
			for _, private := range []string{"private", source.Address, "192.0.2.1"} {
				if strings.Contains(f.log.String(), private) {
					t.Errorf("the log holds %q:\n%s", private, f.log.String())
				}
			}
		})
	}
}

func TestStoreWithoutAReadableCatalog(t *testing.T) {
	f := newFixture(t)
	source := f.add(t, "Postfix", "192.0.2.1")
	if err := f.db.Reader.Close(); err != nil {
		t.Fatal(err)
	}

	if outcome := f.store("unreadable catalog", source); outcome != smtpserver.NotStored {
		t.Errorf("the delivery ended as %v, want not stored", outcome)
	}

	if failed := f.log.Lines(t, "delivery not stored"); len(failed) != 1 || failed[0]["level"] != "ERROR" || failed[0]["error"] == nil {
		t.Errorf("the log has %v, want the failure once at ERROR with its cause", failed)
	}
}

// cutReader fails as a message does whose connection ended.
type cutReader struct{}

func (cutReader) Read([]byte) (int, error) { return 0, errors.New("connection lost") }

type endless struct{}

func (endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}
