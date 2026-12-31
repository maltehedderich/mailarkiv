package collect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
)

func TestAllowance(t *testing.T) {
	now := time.Date(2026, 12, 30, 17, 20, 0, 0, time.UTC)
	hour := hourOf(now)
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC) }
	for _, tt := range []struct {
		name  string
		hours map[int64]int64
		size  int64
		// resume is zero when the message may be downloaded.
		resume time.Time
	}{
		{"nothing downloaded", nil, 40, time.Time{}},
		{"up to the limit", map[int64]int64{hour: 60}, 40, time.Time{}},
		{"over the limit", map[int64]int64{hour: 60}, 41, at(31, 18)},
		// The hour from 17:00 ended less than a day ago until 18:00.
		{"yesterday's hour still counts", map[int64]int64{hour - 24: 60}, 41, at(30, 18)},
		{"an older hour doesn't", map[int64]int64{hour - 25: 100}, 41, time.Time{}},
		{"until enough hours are over", map[int64]int64{hour - 10: 10, hour - 9: 50, hour - 1: 40}, 41, at(31, 9)},
		{"a message over the whole limit, first", nil, 1000, time.Time{}},
		{"a message over the whole limit, later", map[int64]int64{hour - 3: 1, hour: 1}, 1000, at(31, 18)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.hours == nil {
				tt.hours = map[int64]int64{}
			}
			err := (&allowance{limit: 100, hours: tt.hours}).check(now, tt.size)
			limit, reached := errors.AsType[*limitReachedError](err)
			if reached != !tt.resume.IsZero() {
				t.Fatalf("error = %v, want one: %v", err, !tt.resume.IsZero())
			}
			if reached && !limit.resumeAt.Equal(tt.resume) {
				t.Errorf("goes on at %v, want %v", limit.resumeAt.UTC(), tt.resume)
			}
		})
	}
	if err := (*allowance)(nil).check(now, 1<<40); err != nil {
		t.Errorf("without a limit: %v", err)
	}
}

// limited is an OAuth fixture whose mailbox may download three messages of
// 1,000 bytes in a day and holds five.
func limited(t *testing.T) (o *oauthFixture, bodies [][]byte) {
	t.Helper()
	o = newOAuthFixture(t)
	o.dailyBytes = 3000
	o.reopen(t)
	return o, thousands(t, o.mail, allMail, 5)
}

// thousands adds n messages of 1,000 bytes to a folder.
func thousands(t *testing.T, double *imaptest.Server, folder string, n int) (bodies [][]byte) {
	t.Helper()
	for i := range n {
		body := fmt.Appendf(nil, "Subject: Message %d\r\n\r\n", i+1)
		body = append(body, bytes.Repeat([]byte("x"), 1000-len(body))...)
		if _, err := double.AddMessage(folder, body, testNow); err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, body)
	}
	return bodies
}

func (o *oauthFixture) assertListed(t *testing.T, bodies ...[]byte) {
	t.Helper()
	if got := o.listed(t); fmt.Sprint(got) != fmt.Sprint(hashesOf(bodies...)) {
		t.Errorf("listed %d messages, want %d once each", len(got), len(bodies))
	}
}

// signIns counts the sign-ins at the mail server from now on.
func (o *oauthFixture) signIns() func() int {
	var count atomic.Int64
	o.mail.SetHook(func(command imaptest.Command) error {
		if command.Name == "AUTHENTICATE" {
			count.Add(1)
		}
		return nil
	})
	return func() int { return int(count.Load()) }
}

func TestSyncStopsAtDailyLimit(t *testing.T) {
	o, bodies := limited(t)
	id := o.add(t, allMail)
	source := o.waitForState(t, id, LimitReached)

	o.assertListed(t, bodies[:3]...)
	resume := time.Unix((hourOf(o.clock.Now())+limitHours+1)*3600, 0)
	if source.NextSyncAt == nil || !source.NextSyncAt.Equal(resume) {
		t.Errorf("next sync at %v, want %v", source.NextSyncAt, resume)
	}
	if source.Failure != nil || source.LastSuccess != nil {
		t.Errorf("failure = %+v, success = %+v, want neither", source.Failure, source.LastSuccess)
	}
	if entries := o.logEntries(t, "daily limit reached"); len(entries) != 1 || fmt.Sprint(entries[0]["archived"]) != "3" {
		t.Errorf("log entries = %v, want one with 3 archived", entries)
	}
	if n := len(o.logEntries(t, "sync failed")); n != 0 {
		t.Errorf("%d failed syncs", n)
	}

	// The rest follows by itself once the day is over.
	o.clock.Advance(resume.Sub(o.clock.Now()))
	waitForSuccess(t, o.collector, id, o.clock)
	o.assertListed(t, bodies...)
	for uid := range bodies {
		if n := o.mail.BodyFetches(allMail, imap.UID(uid+1)); n != 1 {
			t.Errorf("UID %d was fetched %d times, want once", uid+1, n)
		}
	}
}

// Nothing an administrator does, and no restart, starts a new day.
func TestDailyLimitHolds(t *testing.T) {
	ctx := context.Background()
	o, bodies := limited(t)
	id := o.add(t, allMail)
	resume := *o.waitForState(t, id, LimitReached).NextSyncAt
	o.clock.Advance(time.Hour)
	signIns := o.signIns()

	for _, tt := range []struct {
		name string
		act  func() error
	}{
		{"a restart", func() error { o.reopen(t); return nil }},
		{"Sync now", func() error { _, err := o.collector.SyncNow(ctx, id); return err }},
		{"Pause and Resume", func() error {
			if _, err := o.collector.Pause(ctx, id); err != nil {
				return err
			}
			_, err := o.collector.Resume(ctx, id)
			return err
		}},
	} {
		if err := tt.act(); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		source := o.waitForState(t, id, LimitReached)
		waitFor(t, "the next sync to be tomorrow after "+tt.name, func() bool {
			source = o.get(t, o.collector, id)
			return source.NextSyncAt != nil && source.NextSyncAt.Equal(resume)
		})
	}
	if n := signIns(); n != 0 {
		t.Errorf("%d sign-ins while the limit holds, want none", n)
	}

	// The same mailbox as a new source has to look, but downloads nothing.
	if err := o.collector.Remove(ctx, id); err != nil {
		t.Fatal(err)
	}
	again := o.add(t, allMail)
	if source := o.waitForState(t, again, LimitReached); !source.NextSyncAt.Equal(resume) {
		t.Errorf("added again, it goes on at %v, want %v", source.NextSyncAt, resume)
	}
	o.assertListed(t, bodies[:3]...)
	for uid := range bodies {
		if n := o.mail.BodyFetches(allMail, imap.UID(uid+1)); n > 1 {
			t.Errorf("UID %d was fetched %d times", uid+1, n)
		}
	}
}

// An earlier release could save a mailbox under both names of Google's server.
// It's still one account with one limit, also while both sources sync at once.
func TestDailyLimitCountsBothNamesOfTheServer(t *testing.T) {
	double := newDouble(t, imaptest.ImplicitTLS)
	thousands(t, double, "INBOX", 8)
	f := newFixture(t, double)
	ids := []int64{insertNamed(t, f, double, "localhost"), insertNamed(t, f, double, "127.0.0.1")}
	cfg := productionConfig()
	cfg.googleDailyBytes = 3000
	collector := f.startWithTwoNames(t, cfg)

	resume := time.Unix((hourOf(f.clock.Now())+limitHours+1)*3600, 0)
	for _, id := range ids {
		var source Source
		waitFor(t, "the source to be at the daily limit", func() bool {
			source = f.get(t, collector, id)
			return source.State == LimitReached
		})
		if source.NextSyncAt == nil || !source.NextSyncAt.Equal(resume) {
			t.Errorf("%s goes on at %v, want %v", source.Host, source.NextSyncAt, resume)
		}
	}
	var bytes int64
	if err := f.db.Reader.QueryRow("SELECT SUM(bytes) FROM imap_download").Scan(&bytes); err != nil {
		t.Fatal(err)
	}
	// Each source learns of the other's download with its own next one.
	if bytes < 3000 || bytes > 4000 {
		t.Errorf("both downloaded %d bytes, want the limit of 3000 and at most one message more", bytes)
	}
}
