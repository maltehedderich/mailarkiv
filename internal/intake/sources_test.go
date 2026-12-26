package intake

import (
	"context"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/smtpserver"
)

func TestAdd(t *testing.T) {
	f := newFixture(t)

	added, err := f.intake.Add(context.Background(), SourceInput{
		Name: " Office Postfix\u200b", Networks: []string{"192.0.2.7/24", "2001:db8::1"}, JournalReports: true,
	})

	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[a-z2-7]{26}$`).MatchString(added.Address) {
		t.Errorf("the address is %q, want 26 lowercase letters and digits", added.Address)
	}
	want := SourceDetails{
		Source: Source{
			ID: added.ID, Name: "Office Postfix", Networks: prefixes("192.0.2.0/24", "2001:db8::1/128"),
			JournalReports: true, CreatedAt: testNow,
		},
		Address: added.Address,
	}
	if added.ID < 1 || !reflect.DeepEqual(added, want) {
		t.Errorf("Add = %+v, want %+v", added, want)
	}
	if read, err := f.intake.Source(context.Background(), added.ID); err != nil || !reflect.DeepEqual(read, want) {
		t.Errorf("Source = %+v, %v; want %+v", read, err, want)
	}
	if listed, err := f.intake.Sources(context.Background()); err != nil || !reflect.DeepEqual(listed, []Source{want.Source}) {
		t.Errorf("Sources = %+v, %v; want %+v", listed, err, want.Source)
	}

	other := f.add(t, "Office Postfix", "192.0.2.0/24")
	if other.ID == added.ID || other.Address == added.Address {
		t.Errorf("a second source got ID %d and the same address: %t", other.ID, other.Address == added.Address)
	}
	if other.JournalReports {
		t.Error("the second source sends journal reports, want it off")
	}
	if logged := f.log.String(); strings.Contains(logged, added.Address) || strings.Contains(logged, other.Address) {
		t.Errorf("the log holds an address:\n%s", logged)
	}
}

func TestAddRefusesInput(t *testing.T) {
	network := []string{"192.0.2.1"}
	for _, tt := range []struct {
		name  string
		input SourceInput
		want  []string
	}{
		{"no name", SourceInput{Networks: network}, []string{"name"}},
		{"only spaces", SourceInput{Name: " \t\u00a0", Networks: network}, []string{"name"}},
		{"a name of 101 characters", SourceInput{Name: strings.Repeat("ä", 101), Networks: network}, []string{"name"}},
		{"a name that isn't UTF-8", SourceInput{Name: "Post\xfffix", Networks: network}, []string{"name"}},
		{"no network", SourceInput{Name: "Postfix"}, []string{"networks"}},
		{"a network that can't be read", SourceInput{Name: "Postfix", Networks: []string{"192.0.2.1", "mail"}}, []string{"networks"}},
		{"both", SourceInput{}, []string{"name", "networks"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			_, err := f.intake.Add(context.Background(), tt.input)
			invalid, ok := errors.AsType[*InvalidFieldsError](err)
			if !ok || !slices.Equal(invalid.Fields, tt.want) {
				t.Errorf("Add = %v, want the invalid fields %v", err, tt.want)
			}
			if n := f.count(t, "SELECT COUNT(*) FROM smtp_source"); n != 0 {
				t.Errorf("%d sources were saved, want none", n)
			}
		})
	}

	f := newFixture(t)
	if source := f.add(t, strings.Repeat("ä", 100), "192.0.2.1"); source.Name != strings.Repeat("ä", 100) {
		t.Errorf("a name of 100 characters was saved as %q", source.Name)
	}
}

func TestAddWhileOff(t *testing.T) {
	f := newFixture(t)
	known := f.add(t, "Postfix", "192.0.2.1")

	off := f.reopen(t, false)

	if off.Listening() || !f.intake.Listening() {
		t.Errorf("Listening = %t without a listen address and %t with one", off.Listening(), f.intake.Listening())
	}
	if _, err := off.Add(context.Background(), SourceInput{Name: "Exchange", Networks: []string{"192.0.2.2"}}); !errors.Is(err, ErrOff) {
		t.Errorf("Add = %v, want ErrOff", err)
	}
	if read, err := off.Source(context.Background(), known.ID); err != nil || !reflect.DeepEqual(read, known) {
		t.Errorf("Source = %+v, %v; want %+v", read, err, known)
	}
	if listed, err := off.Sources(context.Background()); err != nil || len(listed) != 1 {
		t.Errorf("Sources = %+v, %v; want the one source", listed, err)
	}
}

// A source is saved whole or not at all, and only a saved source may receive.
func TestAddFailure(t *testing.T) {
	f := newFixture(t)
	if _, err := f.db.Writer.Exec("CREATE TRIGGER hold BEFORE INSERT ON smtp_journal_source BEGIN SELECT RAISE(ABORT, 'held'); END"); err != nil {
		t.Fatal(err)
	}

	_, err := f.intake.Add(context.Background(), SourceInput{Name: "Exchange", Networks: []string{"192.0.2.1"}, JournalReports: true})

	if err == nil {
		t.Fatal("Add succeeded without its journal report setting")
	}
	if n := f.count(t, "SELECT (SELECT COUNT(*) FROM smtp_source) + (SELECT COUNT(*) FROM smtp_source_network)"); n != 0 {
		t.Errorf("the failed source left %d rows, want none", n)
	}
	if len(f.intake.active) != 0 {
		t.Errorf("the failed source is active: %+v", f.intake.active)
	}
}

func TestSources(t *testing.T) {
	f := newFixture(t)
	if listed, err := f.intake.Sources(context.Background()); err != nil || len(listed) != 0 {
		t.Fatalf("Sources = %+v, %v; want none", listed, err)
	}
	second := f.add(t, "Postfix", "203.0.113.9", "192.0.2.1", "198.51.100.0/24")
	third := f.add(t, "Postfix", "192.0.2.1")
	first := f.add(t, "Exchange", "192.0.2.1")
	removed := f.add(t, "Alt", "192.0.2.1")
	f.remove(t, removed.ID)

	f.clock.Advance(time.Hour)
	for _, message := range []string{"one", "two", "two"} {
		if outcome := f.store(message, second); outcome != smtpserver.Stored {
			t.Fatalf("the delivery of %s ended as %v, want stored", message, outcome)
		}
	}
	deliveredAt := testNow.Add(time.Hour)
	second.Archived, second.LastDeliveryAt = 2, &deliveredAt

	listed, err := f.intake.Sources(context.Background())
	if want := []Source{first.Source, second.Source, third.Source}; err != nil || !reflect.DeepEqual(listed, want) {
		t.Errorf("Sources = %+v, %v; want %+v", listed, err, want)
	}
	if read, err := f.intake.Source(context.Background(), second.ID); err != nil || !reflect.DeepEqual(read, second) {
		t.Errorf("Source = %+v, %v; want %+v", read, err, second)
	}
	for _, id := range []int64{removed.ID, 99, 0, -1} {
		if read, err := f.intake.Source(context.Background(), id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Source(%d) = %+v, %v; want ErrNotFound", id, read, err)
		}
	}
}

func TestLabels(t *testing.T) {
	f := newFixture(t)
	active := f.add(t, "Postfix", "192.0.2.1")
	removed := f.add(t, "Exchange", "192.0.2.1")
	f.remove(t, removed.ID)

	got, err := f.intake.Labels(context.Background(), []int64{active.ID, removed.ID, 99})
	want := map[int64]SourceLabel{active.ID: {Name: "Postfix"}, removed.ID: {Name: "Exchange", Removed: true}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Labels = %v, %v; want %v", got, err, want)
	}
	if got, err := f.intake.Labels(context.Background(), nil); err != nil || len(got) != 0 {
		t.Errorf("Labels of nothing = %v, %v; want none", got, err)
	}
}
