package intake

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
)

// assertSource checks a source as its page reads it.
func (f *fixture) assertSource(t *testing.T, want SourceDetails) {
	t.Helper()
	if read, err := f.intake.Source(context.Background(), want.ID); err != nil || !reflect.DeepEqual(read, want) {
		t.Errorf("Source = %+v, %v; want %+v", read, err, want)
	}
}

// assertAccepts checks whether an address accepts mail from a network, now and
// after a restart.
func (f *fixture) assertAccepts(t *testing.T, address, from string, want bool) {
	t.Helper()
	for name, intake := range map[string]*Intake{"now": f.intake, "after a restart": f.reopen(t, true)} {
		if got := intake.Accepts(address, netip.MustParseAddr(from)); got != want {
			t.Errorf("%s, Accepts from %s = %t, want %t", name, from, got, want)
		}
	}
}

// Each field changes alone, and the fields left out stay.
func TestEdit(t *testing.T) {
	f := newFixture(t)
	source, other := f.add(t, "Postfix", "192.0.2.1", "2001:db8::1"), f.add(t, "Other", "192.0.2.1")

	for _, tt := range []struct {
		name  string
		input EditInput
		want  func(source *SourceDetails)
	}{
		{"nothing", EditInput{}, func(*SourceDetails) {}},
		{"the name", EditInput{Name: new(" Office\u200b ")}, func(source *SourceDetails) { source.Name = "Office" }},
		{"the networks", EditInput{Networks: &[]string{"203.0.113.9", "192.0.2.7/24"}}, func(source *SourceDetails) {
			source.Networks = prefixes("203.0.113.9/32", "192.0.2.0/24")
		}},
		{"journal reports on", EditInput{JournalReports: new(true)}, func(source *SourceDetails) { source.JournalReports = true }},
		{"journal reports off", EditInput{JournalReports: new(false)}, func(source *SourceDetails) { source.JournalReports = false }},
		{"everything", EditInput{Name: new("Exchange"), Networks: &[]string{"198.51.100.7"}, JournalReports: new(true)},
			func(source *SourceDetails) {
				source.Name, source.Networks, source.JournalReports = "Exchange", prefixes("198.51.100.7/32"), true
			}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.want(&source)
			if edited := f.edit(t, source.ID, tt.input); !reflect.DeepEqual(edited, source) {
				t.Errorf("Edit = %+v, want %+v", edited, source)
			}
			f.assertSource(t, source)
			f.assertSource(t, other)
		})
	}
	f.assertAccepts(t, source.Address, "198.51.100.7", true)
	f.assertAccepts(t, source.Address, "192.0.2.1", false)
	f.assertAccepts(t, other.Address, "192.0.2.1", true)
}

func TestEditRefusesInput(t *testing.T) {
	f := newFixture(t)
	source := f.add(t, "Postfix", "192.0.2.1")
	for _, tt := range []struct {
		name  string
		input EditInput
		want  []string
	}{
		{"an empty name", EditInput{Name: new(" "), JournalReports: new(true)}, []string{"name"}},
		{"no networks", EditInput{Name: new("Office"), Networks: &[]string{}}, []string{"networks"}},
		{"a missing list of networks", EditInput{Networks: new([]string)}, []string{"networks"}},
		{"every address", EditInput{Networks: &[]string{"0.0.0.0/0"}}, []string{"networks"}},
		{"both", EditInput{Name: new(strings.Repeat("ä", 101)), Networks: &[]string{"mail"}}, []string{"name", "networks"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.intake.Edit(context.Background(), source.ID, tt.input)
			invalid, ok := errors.AsType[*InvalidFieldsError](err)
			if !ok || !slices.Equal(invalid.Fields, tt.want) {
				t.Errorf("Edit = %v, want the invalid fields %v", err, tt.want)
			}
			f.assertSource(t, source)
		})
	}
}

// The source keeps everything but its address, and nothing holds the old one.
func TestReplaceAddress(t *testing.T) {
	f := newFixture(t)
	source := f.add(t, "Postfix", "192.0.2.0/24")
	f.edit(t, source.ID, EditInput{JournalReports: new(true)})
	f.store("before", source)
	before, err := f.intake.Source(context.Background(), source.ID)
	if err != nil {
		t.Fatal(err)
	}

	replaced := f.replaceAddress(t, source.ID)

	if replaced.Address == before.Address || !regexp.MustCompile(`^[a-z2-7]{26}$`).MatchString(replaced.Address) {
		t.Errorf("the address changed from %q to %q, want another of 26 lowercase letters and digits", before.Address, replaced.Address)
	}
	want := before
	want.Address = replaced.Address
	if !reflect.DeepEqual(replaced, want) {
		t.Errorf("ReplaceAddress = %+v, want %+v", replaced, want)
	}
	f.assertSource(t, want)
	f.assertAccepts(t, before.Address, "192.0.2.1", false)
	f.assertAccepts(t, replaced.Address, "192.0.2.1", true)
	if n := f.count(t, "SELECT COUNT(*) FROM smtp_source WHERE address_key = '"+before.Address+"'"); n != 0 {
		t.Error("the catalog still holds the old address")
	}
	for _, address := range []string{before.Address, replaced.Address} {
		if strings.Contains(f.log.String(), address) {
			t.Errorf("the log holds an address:\n%s", f.log.String())
		}
	}
}

// What a removed source delivered stays as it was: the messages, a history
// that names the source, and whether its journal reports are trusted.
func TestRemove(t *testing.T) {
	f := newFixture(t)
	source, other := f.add(t, "Exchange", "192.0.2.1"), f.add(t, "Postfix", "192.0.2.2")
	f.edit(t, source.ID, EditInput{JournalReports: new(true)})
	f.store("kept", source)
	f.clock.Advance(time.Hour)

	f.remove(t, source.ID)

	f.assertAccepts(t, source.Address, "192.0.2.1", false)
	f.assertAccepts(t, other.Address, "192.0.2.2", true)
	if f.intake.Allows(allowedAddress) {
		t.Error("the network of the removed source is still allowed")
	}
	if listed, err := f.intake.Sources(context.Background()); err != nil || !reflect.DeepEqual(listed, []Source{other.Source}) {
		t.Errorf("Sources = %+v, %v; want only %+v", listed, err, other.Source)
	}
	labels, err := f.intake.Labels(context.Background(), []int64{source.ID})
	if want := (SourceLabel{Name: "Exchange", Removed: true}); err != nil || labels[source.ID] != want {
		t.Errorf("Labels = %v, %v; want %v", labels, err, want)
	}
	history, err := f.archive.History(context.Background(), 1)
	if err != nil || len(history.Entries) != 1 {
		t.Fatalf("History = %+v, %v; want one entry", history, err)
	}
	if entry, ok := history.Entries[0].(archive.DeliveryEntry); !ok || entry.SourceID != source.ID {
		t.Errorf("the entry is %+v, want the delivery from source %d", history.Entries[0], source.ID)
	}
	if trusted, err := f.archive.Trusted(context.Background(), 1); err != nil || !trusted {
		t.Errorf("Trusted = %t, %v; want true, as before the removal", trusted, err)
	}
	var removedAt int64
	if err := f.db.Reader.QueryRow("SELECT removed_at FROM smtp_source WHERE id = ? AND address_key IS NULL", source.ID).Scan(&removedAt); err != nil {
		t.Fatalf("the removed source still has its address: %v", err)
	}
	if want := testNow.Add(time.Hour).UnixMilli(); removedAt != want {
		t.Errorf("the source was removed at %d, want %d", removedAt, want)
	}
	if n := f.count(t, "SELECT COUNT(*) FROM smtp_source_network"); n != 1 {
		t.Errorf("%d networks are left, want the other source's one", n)
	}
}

func TestChangeASourceThatIsntThere(t *testing.T) {
	f := newFixture(t)
	kept, removed := f.add(t, "Postfix", "192.0.2.1"), f.add(t, "Exchange", "192.0.2.1")
	f.remove(t, removed.ID)
	for _, id := range []int64{removed.ID, 99, 0, -1} {
		_, editErr := f.intake.Edit(context.Background(), id, EditInput{Networks: &[]string{"192.0.2.9"}, JournalReports: new(true)})
		_, replaceErr := f.intake.ReplaceAddress(context.Background(), id)
		removeErr := f.intake.Remove(context.Background(), id)
		for action, err := range map[string]error{"Edit": editErr, "ReplaceAddress": replaceErr, "Remove": removeErr} {
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("%s(%d) = %v, want ErrNotFound", action, id, err)
			}
		}
	}
	f.assertSource(t, kept)
	if n := f.count(t, "SELECT (SELECT COUNT(*) FROM smtp_source_network) + (SELECT COUNT(*) FROM smtp_journal_source)"); n != 1 {
		t.Errorf("%d networks and settings, want only the kept source's network", n)
	}
}

// An administrator can still fix or remove a source on a server that started
// without an SMTP listen address.
func TestChangeWhileOff(t *testing.T) {
	f := newFixture(t)
	source := f.add(t, "Postfix", "192.0.2.1")
	f.intake = f.reopen(t, false)

	if edited := f.edit(t, source.ID, EditInput{Name: new("Office")}); edited.Name != "Office" {
		t.Errorf("Edit gave the name %q, want Office", edited.Name)
	}
	if replaced := f.replaceAddress(t, source.ID); replaced.Address == source.Address {
		t.Error("the address is still the old one")
	}
	f.remove(t, source.ID)
	if _, err := f.intake.Source(context.Background(), source.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Source = %v after the removal, want ErrNotFound", err)
	}
}

// A change that can't be saved whole changes nothing, also for deliveries.
func TestChangeFailure(t *testing.T) {
	for _, tt := range []struct {
		name, trigger string
		change        func(f *fixture, id int64) error
	}{
		{"an edit", "BEFORE INSERT ON smtp_journal_source", func(f *fixture, id int64) error {
			_, err := f.intake.Edit(context.Background(), id,
				EditInput{Name: new("Office"), Networks: &[]string{"198.51.100.7"}, JournalReports: new(true)})
			return err
		}},
		{"a replacement", "BEFORE UPDATE ON smtp_source", func(f *fixture, id int64) error {
			_, err := f.intake.ReplaceAddress(context.Background(), id)
			return err
		}},
		{"a removal", "BEFORE DELETE ON smtp_source_network", func(f *fixture, id int64) error {
			return f.intake.Remove(context.Background(), id)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			source := f.add(t, "Postfix", "192.0.2.1")
			if _, err := f.db.Writer.Exec("CREATE TRIGGER hold " + tt.trigger + " BEGIN SELECT RAISE(ABORT, 'held'); END"); err != nil {
				t.Fatal(err)
			}

			if err := tt.change(f, source.ID); err == nil || errors.Is(err, ErrNotFound) {
				t.Errorf("the change gave %v, want the failure", err)
			}

			f.assertSource(t, source)
			f.assertAccepts(t, source.Address, "192.0.2.1", true)
			f.assertAccepts(t, source.Address, "198.51.100.7", false)
		})
	}
}
