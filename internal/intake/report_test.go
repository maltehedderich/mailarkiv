package intake

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/smtpserver"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

func reportOf(t *testing.T, intake *Intake) Report {
	t.Helper()
	report, err := intake.Report(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return report
}

// assertQuiet checks which sources are quiet, and since when, in the report
// and in the list.
func assertQuiet(t *testing.T, when string, intake *Intake, want map[string]time.Time) {
	t.Helper()
	sources, err := intake.Sources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	marked := slices.DeleteFunc(sources, func(source Source) bool { return source.QuietSince == nil })
	report := reportOf(t, intake)
	for place, quiet := range map[string][]Source{"the report": report.Quiet, "the list": marked} {
		if len(quiet) != len(want) {
			t.Errorf("%s, %s has %d quiet sources, want %d", when, place, len(quiet), len(want))
		}
		for _, source := range quiet {
			if since, ok := want[source.Name]; !ok || !source.QuietSince.Equal(since) {
				t.Errorf("%s, %s has %s quiet since %s, want %v", when, place, source.Name, source.QuietSince, want)
			}
		}
	}
	if report.Problems() != len(want) {
		t.Errorf("%s, the report counts %d problems, want %d", when, report.Problems(), len(want))
	}
}

// reopenCatalog closes the catalog and opens it again, as a restart does.
func (f *fixture) reopenCatalog(t *testing.T, listening bool) {
	t.Helper()
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	if f.db, err = sqlitedb.Open(filepath.Join(f.dataDir, "catalog.db")); err != nil {
		t.Fatal(err)
	}
	f.status = opstatus.New(f.logger, f.clock.Now)
	if f.archive, err = archive.Open(f.dataDir, f.db, f.status, f.logger, f.clock.Now); err != nil {
		t.Fatal(err)
	}
	f.intake = f.reopen(t, listening)
}

// A source is quiet once 24 hours have passed since its last delivery, or
// since it was added, and until its next delivery or its removal.
func TestQuietSources(t *testing.T) {
	const day = 24 * time.Hour
	f := newFixture(t)
	silent := f.add(t, "Silent", "192.0.2.1")
	postfix := f.add(t, "Postfix", "192.0.2.1")
	deliver := func(subject string) {
		t.Helper()
		if outcome := f.store(subject, postfix); outcome != smtpserver.Stored {
			t.Fatalf("the delivery ended as %v, want stored", outcome)
		}
	}
	at := func(since time.Duration) {
		f.clock.Set(testNow.Add(since))
	}

	at(time.Hour)
	deliver("first")
	at(day - time.Millisecond)
	assertQuiet(t, "just before a day without a delivery", f.intake, nil)
	at(day)
	assertQuiet(t, "a day after both were added", f.intake, map[string]time.Time{"Silent": testNow})
	at(day + time.Hour - time.Millisecond)
	assertQuiet(t, "just before a day after the delivery", f.intake, map[string]time.Time{"Silent": testNow})
	at(day + time.Hour)
	both := map[string]time.Time{"Silent": testNow, "Postfix": testNow.Add(time.Hour)}
	assertQuiet(t, "a day after the delivery", f.intake, both)

	f.reopenCatalog(t, true)
	assertQuiet(t, "after a restart", f.intake, both)
	// Mail stops while intake is off, too.
	f.reopenCatalog(t, false)
	assertQuiet(t, "while intake is off", f.intake, both)
	f.reopenCatalog(t, true)

	deliver("first")
	assertQuiet(t, "after a repeated delivery", f.intake, map[string]time.Time{"Silent": testNow})

	// Deleting what a source delivered says nothing about its mail server.
	if _, err := f.db.Writer.Exec("INSERT INTO account (id, email, password_hash, created_at) VALUES (1, 'admin@example.test', '', 0)"); err != nil {
		t.Fatal(err)
	}
	if err := f.archive.DeleteMessage(context.Background(), "quiet-deletion-key-0001", 1, 1); err != nil {
		t.Fatal(err)
	}
	if n := f.deliveries(t, postfix); n != 0 {
		t.Fatalf("Postfix has %d messages after the deletion, want none", n)
	}
	repeated := testNow.Add(day + time.Hour)
	at(2*day + time.Hour - time.Millisecond)
	assertQuiet(t, "just before a day after the repeat, with its message deleted", f.intake, map[string]time.Time{"Silent": testNow})
	at(2*day + time.Hour)
	assertQuiet(t, "a day after the repeat", f.intake, map[string]time.Time{"Silent": testNow, "Postfix": repeated})

	f.remove(t, silent.ID)
	assertQuiet(t, "after a removal", f.intake, map[string]time.Time{"Postfix": repeated})
	deliver("second")
	assertQuiet(t, "after the next delivery", f.intake, nil)
}

// A clock that was ahead leaves times in the future. They must not hide a
// silence until the real time reaches them.
func TestQuietSourcesAfterAClockThatWasAhead(t *testing.T) {
	const day = 24 * time.Hour
	f := newFixture(t)
	deliver := func(subject string, source SourceDetails) {
		t.Helper()
		if outcome := f.store(subject, source); outcome != smtpserver.Stored {
			t.Fatalf("the delivery ended as %v, want stored", outcome)
		}
	}
	postfix := f.add(t, "Postfix", "192.0.2.1")
	ahead := testNow.Add(365 * day)
	f.clock.Set(ahead)
	exchange := f.add(t, "Exchange", "192.0.2.1")
	deliver("ahead", postfix)
	assertQuiet(t, "while the clock is ahead", f.intake, nil)

	// When mail last arrived isn't known now, so silence can't be ruled out.
	corrected := testNow.Add(time.Hour)
	f.clock.Set(corrected)
	assertQuiet(t, "once the clock is right", f.intake, map[string]time.Time{"Postfix": ahead, "Exchange": ahead})

	deliver("corrected", postfix)
	deliver("corrected", exchange)
	assertQuiet(t, "after the next deliveries", f.intake, nil)
	f.clock.Set(corrected.Add(day - time.Millisecond))
	assertQuiet(t, "just before a day after them", f.intake, nil)
	f.clock.Set(corrected.Add(day))
	assertQuiet(t, "a day after them", f.intake, map[string]time.Time{"Postfix": corrected, "Exchange": corrected})
}

// describe writes each refusal as its reason, source, count, and latest time
// since the start of the test.
func describe(refused []RefusedDeliveries) []string {
	var lines []string
	for _, entry := range refused {
		source := "unknown"
		if entry.Source != nil {
			source = fmt.Sprintf("%d %s", entry.Source.ID, entry.Source.Name)
		}
		lines = append(lines, fmt.Sprintf("%s, %s, %d, %s", entry.Reason, source, entry.Count, entry.LastAt.Sub(testNow)))
	}
	return lines
}

// Each reason and source has one entry with its count and latest time. What
// no retry can deliver, and what refuses no message, is only logged.
func TestReportRefusals(t *testing.T) {
	f := newFixture(t)
	postfix := f.add(t, "Postfix", "192.0.2.1")
	exchange := f.add(t, "Exchange", "192.0.2.1")
	elsewhere := f.add(t, "Elsewhere", "198.51.100.7")
	if report := reportOf(t, f.intake); report.Refused != nil || report.TurnedAway != nil ||
		report.CertificateProblemSince != nil || report.CertificateExpiry != nil || report.Problems() != 0 {
		t.Errorf("before the first delivery the report is %+v, want it empty", report)
	}
	deliver := func(body io.Reader, want smtpserver.Outcome, sources ...SourceDetails) {
		t.Helper()
		delivery := smtpserver.Delivery{From: allowedAddress, Body: body}
		for _, source := range sources {
			delivery.Recipients = append(delivery.Recipients, source.Address)
		}
		if outcome := f.intake.Store(delivery); outcome != want {
			t.Fatalf("the delivery ended as %v, want %v", outcome, want)
		}
	}

	// Each step is one minute after the one before it.
	for _, step := range []func(){
		func() { f.intake.Accepts(strings.Repeat("a", 26), allowedAddress) },
		func() { f.intake.Accepts(elsewhere.Address, allowedAddress) },
		func() { f.intake.Refused(smtpserver.NoEncryption, nil) },
		func() { f.intake.Refused(smtpserver.TLSFailed, errors.New("remote error: tls: bad certificate")) },
		func() { deliver(failingReader{io.ErrUnexpectedEOF}, smtpserver.NotStored, postfix, exchange) },
		func() {
			hold := "CREATE TRIGGER hold BEFORE INSERT ON message BEGIN SELECT RAISE(ABORT, 'held'); END"
			if _, err := f.db.Writer.Exec(hold); err != nil {
				t.Fatal(err)
			}
			deliver(message("held"), smtpserver.NotStored, postfix, exchange)
			if _, err := f.db.Writer.Exec("DROP TRIGGER hold"); err != nil {
				t.Fatal(err)
			}
		},
		// A test can't fill the disk or fail a write here. The tests of the
		// server process deliver with both.
		func() { f.intake.countFailure([]int64{postfix.ID}, opstatus.StorageFull) },
		func() { f.intake.countFailure([]int64{postfix.ID}, opstatus.StorageWriteFailed) },
		func() {
			for range 40 {
				f.intake.Accepts(strings.Repeat("b", 26), allowedAddress)
			}
		},
		func() { deliver(failingReader{io.ErrUnexpectedEOF}, smtpserver.NotStored, exchange) },
		// These are only logged.
		func() { deliver(io.LimitReader(endless{}, archive.MaxSize+1), smtpserver.TooLarge, postfix) },
		func() { deliver(strings.NewReader(""), smtpserver.Empty, postfix) },
		func() { deliver(failingReader{smtpserver.ErrStopping}, smtpserver.NotStored, postfix) },
		func() { f.intake.Refused(smtpserver.DeclaredTooLarge, nil) },
		func() { f.intake.Refused(smtpserver.UnreadableCommand, nil) },
		func() { f.intake.Refused(smtpserver.TooManyConnections, nil) },
	} {
		f.clock.Advance(time.Minute)
		step()
	}
	// Its refusals keep its name.
	f.remove(t, elsewhere.ID)

	want := []string{
		"unknown_address, unknown, 41, 9m0s",
		"network_not_allowed, 3 Elsewhere, 1, 2m0s",
		"no_encryption, unknown, 1, 3m0s",
		"tls_failed, unknown, 1, 4m0s",
		"interrupted, 1 Postfix, 1, 5m0s",
		"interrupted, 2 Exchange, 2, 10m0s",
		"catalog_write_failed, 1 Postfix, 1, 6m0s",
		"catalog_write_failed, 2 Exchange, 1, 6m0s",
		"storage_full, 1 Postfix, 1, 7m0s",
		"storage_write_failed, 1 Postfix, 1, 8m0s",
	}
	report := reportOf(t, f.intake)
	if got := describe(report.Refused); !slices.Equal(got, want) {
		t.Errorf("the report has\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if report.Problems() != len(want) {
		t.Errorf("the report counts %d problems, want each of the %d entries once", report.Problems(), len(want))
	}
	logged := map[any]int{}
	for _, line := range f.log.Lines(t, "delivery refused") {
		logged[line["reason"]]++
	}
	for reason, n := range map[string]int{"too_large": 2, "empty": 1, "unreadable_command": 1, "too_many_connections": 1} {
		if logged[reason] != n {
			t.Errorf("the log has %d refusals for %s, want %d", logged[reason], reason, n)
		}
	}

	if after := reportOf(t, f.reopen(t, true)); after.Problems() != 0 {
		t.Errorf("after a restart the report is %+v, want it empty", after)
	}
}

// A catalog that can't be read fails the delivery with an error instead of a
// result, which counts for each source too.
func TestReportDeliveryWithAnUnreadableCatalog(t *testing.T) {
	f := newFixture(t)
	source := f.add(t, "Postfix", "192.0.2.1")
	if err := f.db.Reader.Close(); err != nil {
		t.Fatal(err)
	}
	if outcome := f.store("lost", source); outcome != smtpserver.NotStored {
		t.Fatalf("the delivery ended as %v, want not stored", outcome)
	}
	refused, _ := f.intake.refusals.snapshot()
	if len(refused) != 1 || refused[0].reason.String() != "catalog_write_failed" || *refused[0].sourceID != source.ID || refused[0].count != 1 {
		t.Errorf("the refusals are %+v, want one catalog_write_failed for source %d", refused, source.ID)
	}
}

// The latest network address tells an administrator which network to allow.
// Scanners turn up at every open port, so nothing here is a problem.
func TestReportTurnedAway(t *testing.T) {
	f := newFixture(t)
	f.add(t, "Postfix", "192.0.2.1")
	f.intake.Allows(allowedAddress)
	if report := reportOf(t, f.intake); report.TurnedAway != nil {
		t.Errorf("after an allowed connection the report has %+v, want none turned away", report.TurnedAway)
	}

	for _, from := range []string{"203.0.113.9", "2001:db8::9", "198.51.100.7"} {
		f.clock.Advance(time.Minute)
		f.intake.Allows(netip.MustParseAddr(from))
	}

	report := reportOf(t, f.intake)
	want := TurnedAway{Count: 3, LastAt: testNow.Add(3 * time.Minute), LastAddress: netip.MustParseAddr("198.51.100.7")}
	if report.TurnedAway == nil || *report.TurnedAway != want {
		t.Errorf("the report has %+v, want %+v", report.TurnedAway, want)
	}
	if report.Problems() != 0 || report.Refused != nil {
		t.Errorf("the report counts %d problems with %v, want none", report.Problems(), report.Refused)
	}
}

// Reading the report looks at the certificate files, so no delivery is needed
// to notice a bad renewal or its repair.
func TestReportCertificateProblem(t *testing.T) {
	f := newFixture(t)
	files := newCertificateOnDisk(t)
	first, second := newPair(t), newPair(t)
	replace(t, files.certPath, first.cert, testNow)
	replace(t, files.keyPath, first.key, testNow)
	intake, err := f.openWithFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	assert := func(when string, want *time.Time) {
		t.Helper()
		report := reportOf(t, intake)
		since, problems := report.CertificateProblemSince, 0
		if want != nil {
			problems = 1
		}
		if (since == nil) != (want == nil) || since != nil && !since.Equal(*want) || report.Problems() != problems {
			t.Errorf("%s, the report has a problem since %v and counts %d, want %v and %d", when, since, report.Problems(), want, problems)
		}
	}

	assert("with a good pair", nil)
	f.clock.Advance(time.Hour)
	replace(t, files.certPath, second.cert, testNow.Add(time.Hour))
	broken := f.clock.Now()
	assert("with half a renewal", &broken)
	f.clock.Advance(time.Hour)
	assert("an hour later", &broken)
	if lines := f.log.Lines(t, "certificate not loaded"); len(lines) != 1 {
		t.Errorf("the log has %v, want the problem once", lines)
	}
	replace(t, files.keyPath, second.key, testNow.Add(2*time.Hour))
	assert("after its repair", nil)
}

// A certificate is reported once a renewal is overdue, however long it is
// valid, and until a renewed one is in place.
func TestReportCertificateExpiry(t *testing.T) {
	const day = 24 * time.Hour
	for _, tt := range []struct {
		name             string
		lifetime, notice time.Duration
	}{
		{"90 days", 90 * day, 22*day + 12*time.Hour},
		{"45 days", 45 * day, 11*day + 6*time.Hour},
		{"6 days", 6 * day, 36 * time.Hour},
		{"a year", 365 * day, 30 * day},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			files := newCertificateOnDisk(t)
			expiresAt := testNow.Add(tt.lifetime)
			testutil.WriteCertificate(t, files.certPath, files.keyPath, testNow, expiresAt)
			intake, err := f.openWithFiles(files)
			if err != nil {
				t.Fatal(err)
			}
			assert := func(when string, now time.Time, want *CertificateExpiry) {
				t.Helper()
				f.clock.Set(now)
				report := reportOf(t, intake)
				got, problems := report.CertificateExpiry, 0
				if want != nil {
					problems = 1
				}
				if (got == nil) != (want == nil) || got != nil && (!got.At.Equal(want.At) || got.Expired != want.Expired) || report.Problems() != problems {
					t.Errorf("%s, the report has the expiry %+v and counts %d, want %+v and %d", when, got, report.Problems(), want, problems)
				}
			}

			assert("while new", testNow, nil)
			assert("just before a renewal is overdue", expiresAt.Add(-tt.notice-time.Second), nil)
			assert("once it is", expiresAt.Add(-tt.notice), &CertificateExpiry{At: expiresAt})
			assert("in its last second", expiresAt, &CertificateExpiry{At: expiresAt})
			expired := expiresAt.Add(time.Second)
			assert("afterwards", expired, &CertificateExpiry{At: expiresAt, Expired: true})

			// The renewed certificate has another size or time than the first.
			testutil.WriteCertificate(t, files.certPath, files.keyPath, expired, expired.Add(tt.lifetime))
			for _, path := range []string{files.certPath, files.keyPath} {
				if err := os.Chtimes(path, expired, expired); err != nil {
					t.Fatal(err)
				}
			}
			assert("after the renewal", expired, nil)
		})
	}
}

// The files of a failed renewal can be broken while the certificate that
// connections still get runs out.
func TestReportCertificateExpiryWithBrokenFiles(t *testing.T) {
	f := newFixture(t)
	files := newCertificateOnDisk(t)
	expiresAt := testNow.Add(90 * 24 * time.Hour)
	testutil.WriteCertificate(t, files.certPath, files.keyPath, testNow, expiresAt)
	intake, err := f.openWithFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(files.certPath); err != nil {
		t.Fatal(err)
	}
	f.clock.Set(expiresAt.Add(-time.Hour))

	report := reportOf(t, intake)
	if report.CertificateProblemSince == nil || report.CertificateExpiry == nil || !report.CertificateExpiry.At.Equal(expiresAt) || report.Problems() != 2 {
		t.Errorf("the report is %+v and counts %d, want both certificate problems", report, report.Problems())
	}
}

// Nobody has to renew the temporary certificate, whatever its age.
func TestReportNoExpiryOfTheTemporaryCertificate(t *testing.T) {
	f := newFixture(t)
	f.clock.Set(testNow.AddDate(20, 0, 0))
	if report := reportOf(t, f.intake); report.CertificateExpiry != nil {
		t.Errorf("the report has the expiry %+v, want none", report.CertificateExpiry)
	}
}

// A source that waits for its first delivery gets its own refusals and those
// that name no source, since it was added. Its first delivery ends that.
func TestRefusalsWhileWaiting(t *testing.T) {
	f := newFixture(t)
	postfix := f.add(t, "Postfix", "192.0.2.1")
	f.intake.Refused(smtpserver.NoEncryption, nil)
	f.intake.Accepts(strings.Repeat("a", 26), allowedAddress)
	f.clock.Advance(time.Minute)
	exchange := f.add(t, "Exchange", "198.51.100.7")
	assertWaiting := func(when string, source SourceDetails, want ...string) {
		t.Helper()
		read, err := f.intake.Source(context.Background(), source.ID)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, refusal := range read.Refused {
			got = append(got, fmt.Sprintf("%s, %s", refusal.Reason, refusal.LastAt.Sub(testNow)))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s, %s has the refusals %q, want %q", when, source.Name, got, want)
		}
	}
	assertWaiting("before the second source was added", postfix, "no_encryption, 0s", "unknown_address, 0s")
	assertWaiting("just added", exchange)

	f.clock.Advance(time.Minute)
	f.intake.Accepts(strings.Repeat("b", 26), allowedAddress)
	f.intake.Accepts(exchange.Address, allowedAddress)
	f.intake.recordForEach([]int64{postfix.ID}, interrupted, nil)
	assertWaiting("after more refusals", postfix, "no_encryption, 0s", "unknown_address, 2m0s", "interrupted, 2m0s")
	assertWaiting("after more refusals", exchange, "unknown_address, 2m0s", "network_not_allowed, 2m0s")

	if outcome := f.store("first", postfix); outcome != smtpserver.Stored {
		t.Fatalf("the delivery ended as %v, want stored", outcome)
	}
	assertWaiting("after its first delivery", postfix)
	assertWaiting("after the other source's first delivery", exchange, "unknown_address, 2m0s", "network_not_allowed, 2m0s")
}
