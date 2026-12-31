package archive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

func (f *fixture) storeDelivered(t *testing.T, body io.Reader, sender *string, sourceIDs ...int64) Result {
	t.Helper()
	result, err := f.archive.StoreDelivered(context.Background(), body, DeliveredMeta{EnvelopeSender: sender, SourceIDs: sourceIDs})
	if err != nil {
		t.Fatalf("StoreDelivered: %v", err)
	}
	return result
}

// deliver stores a delivery that must succeed.
func (f *fixture) deliver(t *testing.T, body []byte, sender *string, sourceIDs ...int64) Stored {
	t.Helper()
	result := f.storeDelivered(t, bytes.NewReader(body), sender, sourceIDs...)
	stored, ok := result.(Stored)
	if !ok {
		t.Fatalf("the delivery gave %#v, want Stored", result)
	}
	return stored
}

func (f *fixture) assertDeliveries(t *testing.T, sourceID int64, messages int, lastAt time.Time) {
	t.Helper()
	counts, err := f.archive.DeliveryCounts(context.Background(), []int64{sourceID})
	if err != nil {
		t.Fatal(err)
	}
	got := counts[sourceID]
	if got.Messages != messages || got.LastAt == nil || !got.LastAt.Equal(lastAt) || got.LastAt.Location() != time.UTC {
		t.Errorf("SMTP source %d has %d messages, last at %v; want %d, last at %s", sourceID, got.Messages, got.LastAt, messages, lastAt)
	}
}

func (f *fixture) assertNoDeliveries(t *testing.T, sourceID int64) {
	t.Helper()
	counts, err := f.archive.DeliveryCounts(context.Background(), []int64{sourceID})
	if err != nil {
		t.Fatal(err)
	}
	if got, listed := counts[sourceID]; !listed || got.Messages != 0 || got.LastAt != nil {
		t.Errorf("SMTP source %d has %+v, want no delivery", sourceID, got)
	}
}

func (f *fixture) assertHistory(t *testing.T, messageID int64, want ...Entry) {
	t.Helper()
	history, err := f.archive.History(context.Background(), messageID)
	if err != nil {
		t.Fatal(err)
	}
	got, wanted := describeEntries(history.Entries), describeEntries(want)
	if !slices.Equal(got, wanted) {
		t.Errorf("message %d's history =\n%s\nwant\n%s", messageID, strings.Join(got, "\n"), strings.Join(wanted, "\n"))
	}
}

func TestStoreDeliveredNewBytes(t *testing.T) {
	f := newFixture(t)
	f.addSources(t)
	f.assertNoDeliveries(t, sourcePostfix)
	body := []byte("From: sender@example.test\r\nSubject: Delivered\r\n\r\nBody\r\n")
	hash := testutil.SHA256Hex(body)

	stored := f.deliver(t, body, name("bounce@example.test"), sourcePostfix)

	message := stored.Message
	want := DeliveryEntry{ObservedAt: testNow, SourceID: sourcePostfix, EnvelopeSender: name("bounce@example.test")}
	if stored.Outcome != Archived || message.ContentHash != hash || message.Size != int64(len(body)) ||
		message.ObservationCount != 1 || !sameEntry(message.Latest, want) {
		t.Errorf("stored %+v, want it archived with %s, %d bytes, one entry, latest %+v", stored, hash, len(body), want)
	}
	f.assertBytes(t, filepath.Join(f.dataDir, blobPath(hash)), body)
	f.assertTempEmpty(t)
	entries := observationsOf(t, f.db.Reader, message.ID)
	if len(entries) != 1 {
		t.Fatalf("the message has %d entries, want 1", len(entries))
	}
	entry := observation{
		id: entries[0].id, messageID: message.ID, observedAt: testNow.UnixMilli(), sourceType: "smtp_delivery",
	}
	entry.smtpSourceID.Int64, entry.smtpSourceID.Valid = sourcePostfix, true
	entry.envelopeSender.String, entry.envelopeSender.Valid = "bounce@example.test", true
	if entries[0] != entry {
		t.Errorf("the entry is %+v, want %+v", entries[0], entry)
	}
	if latest := f.latestObservationID(t, message.ID); latest != entry.id {
		t.Errorf("latest_observation_id = %d, want %d", latest, entry.id)
	}
	f.assertArchiveTimes(t, message.ID, testNow)
	f.assertDeliveries(t, sourcePostfix, 1, testNow)
	f.assertNoDeliveries(t, sourceExchange)
	if n := f.collectedCount(t, sourceAnna); n != 0 {
		t.Errorf("the mailbox with the same ID counts %d messages, want 0", n)
	}
	f.assertNoFailures(t)
}

// A mail server repeats a delivery when it missed the confirmation.
func TestStoreDeliveredAgain(t *testing.T) {
	f := newFixture(t)
	f.addSources(t)
	body := []byte("Subject: twice\r\n\r\nbody\r\n")
	first := f.deliver(t, body, name("first@example.test"), sourcePostfix)
	before := observationsOf(t, f.db.Reader, first.Message.ID)

	later := testNow.Add(time.Hour)
	f.archive.now = func() time.Time { return later }
	again := f.deliver(t, body, name("second@example.test"), sourcePostfix)

	if again.Outcome != AlreadyArchived || again.Message.ID != first.Message.ID || again.Message.ObservationCount != 1 ||
		!sameEntry(again.Message.Latest, first.Message.Latest) {
		t.Errorf("the repeat gave %+v, want the first entry only", again)
	}
	if after := observationsOf(t, f.db.Reader, first.Message.ID); !slices.Equal(after, before) {
		t.Errorf("the entries are %+v, want %+v", after, before)
	}
	if latest := f.latestObservationID(t, first.Message.ID); latest != before[0].id {
		t.Errorf("latest_observation_id = %d, want %d", latest, before[0].id)
	}
	f.assertArchiveTimes(t, first.Message.ID, testNow)
	f.assertDeliveries(t, sourcePostfix, 1, later)

	// The clock was ahead until now, so the time it gave is wrong.
	corrected := testNow.Add(-time.Hour)
	f.archive.now = func() time.Time { return corrected }
	f.deliver(t, body, nil, sourcePostfix)
	f.assertDeliveries(t, sourcePostfix, 1, corrected)
	corrected = corrected.Add(time.Minute)
	f.deliver(t, []byte("Subject: another\r\n\r\nbody\r\n"), nil, sourcePostfix)
	f.assertDeliveries(t, sourcePostfix, 2, corrected)
}

// One delivery can name the addresses of several sources.
func TestStoreDeliveredToTwoSources(t *testing.T) {
	f := newFixture(t)
	f.addSources(t)
	sender := name("sender@example.test")
	shared := []byte("Subject: both\r\n\r\nbody\r\n")

	both := f.deliver(t, shared, sender, sourceExchange, sourcePostfix)
	if both.Outcome != Archived || both.Message.ObservationCount != 2 {
		t.Errorf("the delivery gave %+v, want a new message with two entries", both)
	}
	f.assertHistory(t, both.Message.ID,
		DeliveryEntry{ObservedAt: testNow, SourceID: sourcePostfix, EnvelopeSender: sender},
		DeliveryEntry{ObservedAt: testNow, SourceID: sourceExchange, EnvelopeSender: sender})
	f.assertDeliveries(t, sourcePostfix, 1, testNow)
	f.assertDeliveries(t, sourceExchange, 1, testNow)

	// One source has the message already, and the other doesn't.
	known := []byte("Subject: known to one\r\n\r\nbody\r\n")
	f.deliver(t, known, sender, sourcePostfix)
	later := testNow.Add(time.Minute)
	f.archive.now = func() time.Time { return later }
	joined := f.deliver(t, known, sender, sourcePostfix, sourceExchange)
	if joined.Outcome != AlreadyArchived || joined.Message.ObservationCount != 2 {
		t.Errorf("the delivery gave %+v, want the archived message with two entries", joined)
	}
	f.assertHistory(t, joined.Message.ID,
		DeliveryEntry{ObservedAt: later, SourceID: sourceExchange, EnvelopeSender: sender},
		DeliveryEntry{ObservedAt: testNow, SourceID: sourcePostfix, EnvelopeSender: sender})
	f.assertDeliveries(t, sourcePostfix, 2, later)
	f.assertDeliveries(t, sourceExchange, 2, later)
}

func TestStoreDeliveredAfterOtherCaptures(t *testing.T) {
	f := newFixture(t)
	f.addSources(t)
	body := []byte("Subject: everywhere\r\n\r\nbody\r\n")
	imported := f.importBytes(t, body, name("first.eml")).(Stored)
	f.collectBytes(t, body, CollectedMeta{SourceID: sourceAnna, FolderID: annaInbox})

	stored := f.deliver(t, body, nil, sourcePostfix)

	if stored.Outcome != AlreadyArchived || stored.Message.ID != imported.Message.ID || stored.Message.ObservationCount != 3 {
		t.Errorf("the delivery gave %+v, want message %d with three entries", stored, imported.Message.ID)
	}
	f.assertHistory(t, stored.Message.ID,
		DeliveryEntry{ObservedAt: testNow, SourceID: sourcePostfix},
		CollectionEntry{ObservedAt: testNow, SourceID: sourceAnna, FolderID: annaInbox},
		ImportEntry{ObservedAt: testNow, AccountEmail: account, FileName: name("first.eml")})
	if blobs := files(t, filepath.Join(f.dataDir, "blobs")); len(blobs) != 1 {
		t.Errorf("blobs/ holds %v, want one file", blobs)
	}
	if n := f.collectedCount(t, sourceAnna); n != 1 {
		t.Errorf("the mailbox counts %d messages, want 1", n)
	}
	f.assertDeliveries(t, sourcePostfix, 1, testNow)
}

// A mail server can open several connections, and repeat a message on one
// while it is being stored on another.
func TestConcurrentDeliveries(t *testing.T) {
	f := newFixture(t)
	f.addSources(t)
	const rounds = 50
	for round := range rounds {
		body := fmt.Appendf(nil, "Subject: Delivered round %d\r\n\r\nBody.\r\n", round)
		release := make(chan struct{})
		results := make([]Result, 4)
		errs := make([]error, len(results))
		var finished sync.WaitGroup
		for i := range results {
			// Two connections deliver to the first source, and two to both.
			sources := []int64{sourcePostfix, sourceExchange}[:1+i%2]
			finished.Go(func() {
				<-release
				results[i], errs[i] = f.archive.StoreDelivered(context.Background(), bytes.NewReader(body), DeliveredMeta{SourceIDs: sources})
			})
		}
		close(release)
		finished.Wait()

		archived := 0
		for i, result := range results {
			stored, ok := result.(Stored)
			if errs[i] != nil || !ok || stored.Message.ID != results[0].(Stored).Message.ID {
				t.Fatalf("round %d: delivery %d = %#v, %v; want the same message stored", round, i, result, errs[i])
			}
			if stored.Outcome == Archived {
				archived++
			}
		}
		if archived != 1 {
			t.Fatalf("round %d: %d deliveries archived the message, want 1", round, archived)
		}
	}

	if n := f.count(t, "SELECT COUNT(*) FROM message"); n != rounds {
		t.Errorf("%d messages, want %d", n, rounds)
	}
	if n := f.count(t, "SELECT COUNT(*) FROM source_observation"); n != 2*rounds {
		t.Errorf("%d entries, want %d", n, 2*rounds)
	}
	if blobs := files(t, filepath.Join(f.dataDir, "blobs")); len(blobs) != rounds {
		t.Errorf("blobs/ holds %d files, want %d", len(blobs), rounds)
	}
	f.assertTempEmpty(t)
	f.assertDeliveries(t, sourcePostfix, rounds, testNow)
	f.assertDeliveries(t, sourceExchange, rounds, testNow)
	f.assertNoFailures(t)
}

// The sender deletes its copy once the delivery is confirmed, so anything but
// an empty message is kept, also one that doesn't look like mail.
func TestStoreDeliveredSkipsTheHeaderCheck(t *testing.T) {
	f := newFixture(t)
	f.addSources(t)

	if stored := f.deliver(t, []byte("%PDF-1.7\n"), nil, sourcePostfix); stored.Outcome != Archived {
		t.Errorf("a message without a mail header gave %+v, want it archived", stored)
	}

	result := f.storeDelivered(t, bytes.NewReader(nil), nil, sourceExchange)
	if refused, ok := result.(Refused); !ok || refused.Reason != EmptyFile {
		t.Errorf("an empty message gave %#v, want Refused with empty", result)
	}
	if n := f.count(t, "SELECT COUNT(*) FROM message"); n != 1 {
		t.Errorf("%d messages, want 1", n)
	}
	f.assertNoDeliveries(t, sourceExchange)
	f.assertTempEmpty(t)
}

func TestStoreDeliveredSizeLimit(t *testing.T) {
	t.Run("exactly the limit", func(t *testing.T) {
		f := newFixture(t)
		f.addSources(t)
		result := f.storeDelivered(t, testutil.NewGenerated(150_000_000), nil, sourcePostfix)
		stored, ok := result.(Stored)
		if !ok || stored.Outcome != Archived || stored.Message.Size != 150_000_000 {
			t.Fatalf("the delivery gave %#v, want 150,000,000 bytes archived", result)
		}
		info, err := os.Stat(filepath.Join(f.dataDir, blobPath(stored.Message.ContentHash)))
		if err != nil || info.Size() != 150_000_000 {
			t.Errorf("the original is %v, %v; want 150,000,000 bytes", info, err)
		}
		f.assertTempEmpty(t)
	})

	t.Run("one byte over", func(t *testing.T) {
		f := newFixture(t)
		f.addSources(t)
		result := f.storeDelivered(t, testutil.NewGenerated(150_000_001), nil, sourcePostfix)
		if refused, ok := result.(Refused); !ok || refused.Reason != TooLarge {
			t.Fatalf("the delivery gave %#v, want Refused with TooLarge", result)
		}
		f.assertNothingStored(t)
		f.assertNoDeliveries(t, sourcePostfix)
		f.assertNoFailures(t)
	})
}

// A connection that ends early leaves nothing behind, whether the end comes in
// the first bytes or later.
func TestStoreDeliveredCutShort(t *testing.T) {
	for _, size := range []int{0, 100, 300_000} {
		f := newFixture(t)
		f.addSources(t)
		body := append([]byte("Subject: cut\r\n\r\n"), bytes.Repeat([]byte("y"), size)...)

		result := f.storeDelivered(t, &failingReader{bytes.NewReader(body)}, nil, sourcePostfix)

		if _, ok := result.(Dropped); !ok {
			t.Errorf("a message cut after %d bytes gave %#v, want Dropped", len(body), result)
		}
		f.assertNothingStored(t)
		f.assertNoDeliveries(t, sourcePostfix)
		f.assertNoFailures(t)
	}
}

func TestStoreDeliveredFailure(t *testing.T) {
	body := []byte("Subject: secret subject\r\n\r\nsecret body\r\n")
	for _, tt := range []struct {
		name     string
		breaks   func(t *testing.T, f *fixture)
		category opstatus.Category
		// kept is set when the original stays, for the next start to report.
		kept bool
	}{
		{"storage", func(t *testing.T, f *fixture) {
			tmp := filepath.Join(f.dataDir, "tmp")
			if err := os.Remove(tmp); err != nil {
				t.Fatal(err)
			}
			// A plain file where the directory belongs fails even for root.
			if err := os.WriteFile(tmp, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}, opstatus.StorageWriteFailed, false},
		{"catalog", func(t *testing.T, f *fixture) {
			if err := f.db.Writer.Close(); err != nil {
				t.Fatal(err)
			}
		}, opstatus.CatalogWriteFailed, true},
		{"the second source's count", func(t *testing.T, f *fixture) {
			if _, err := f.db.Writer.Exec(`CREATE TRIGGER hold BEFORE INSERT ON smtp_source_delivery
 WHEN NEW.smtp_source_id = 2 BEGIN SELECT RAISE(ABORT, 'held'); END`); err != nil {
				t.Fatal(err)
			}
		}, opstatus.CatalogWriteFailed, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.addSources(t)
			tt.breaks(t, f)

			result := f.storeDelivered(t, bytes.NewReader(body), name("private@example.test"), sourcePostfix, sourceExchange)

			if failed, ok := result.(Failed); !ok || failed.Category != tt.category {
				t.Fatalf("the delivery gave %#v, want Failed with %v", result, tt.category)
			}
			// intake reports the failure, so the status screen doesn't count it
			// twice.
			f.assertNoFailures(t)
			logged := false
			for line := range strings.Lines(f.log.String()) {
				var entry map[string]any
				if err := json.Unmarshal([]byte(line), &entry); err != nil {
					t.Fatalf("log line isn't JSON: %q", line)
				}
				if entry["level"] == "ERROR" && entry["msg"] == "delivery not stored" &&
					entry["category"] == tt.category.String() && entry["error"] != nil {
					logged = true
				}
			}
			if !logged {
				t.Errorf("no log line names the category and the cause:\n%s", f.log.String())
			}
			for _, private := range []string{"secret", "private@example.test"} {
				if strings.Contains(f.log.String(), private) {
					t.Errorf("the log holds %q:\n%s", private, f.log.String())
				}
			}
			f.assertNothingListed(t)
			f.assertNoDeliveries(t, sourcePostfix)
			f.assertNoDeliveries(t, sourceExchange)
			if blobs := files(t, filepath.Join(f.dataDir, "blobs")); (len(blobs) == 1) != tt.kept {
				t.Errorf("blobs/ holds %v, want the original kept: %t", blobs, tt.kept)
			}
		})
	}
}

func TestStoreDeliveredRestoresAMissingOriginal(t *testing.T) {
	f := newFixture(t)
	f.addSources(t)
	body := []byte("Subject: restored\r\n\r\nbody\r\n")
	path := filepath.Join(f.dataDir, blobPath(testutil.SHA256Hex(body)))
	first := f.deliver(t, body, nil, sourcePostfix)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	again := f.deliver(t, body, nil, sourcePostfix)

	if again.Outcome != Restored || again.Message.ID != first.Message.ID {
		t.Errorf("the repeat gave %+v, want message %d restored", again, first.Message.ID)
	}
	f.assertBytes(t, path, body)
	if event := f.assertOneFailure(t, opstatus.StoredOriginalMissing); !event.Restored {
		t.Errorf("event = %+v, want it marked restored", event)
	}
}
