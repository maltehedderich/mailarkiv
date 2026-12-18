package export

import (
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/testkit/exporttest"
)

// heapRise bounds how far the heap in use may rise while one export is sent.
const heapRise = 8 << 20

// Sending holds one entry's buffers at a time, so the heap in use doesn't
// grow with the number or the size of the messages. The test bounds memory
// in use, not the bytes allocated: checking each original's hash allocates a
// copy buffer, which is garbage once its entry is written.
func TestExportStreams(t *testing.T) {
	f := newFixture(t)
	stored, err := f.archive.Import(context.Background(), &generated{size: archive.MaxSize}, archive.ImportMeta{AccountEmail: "admin@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{stored.(archive.Stored).Message.ID}
	for i := range 2_000 {
		ids = append(ids, f.importMail(t, mail(fmt.Sprintf("small %d", i))))
	}
	session := f.session(t, "admin@example.test")
	e := f.claim(t, f.start(t, session, ids), session)
	// The file goes to disk, so the test's copy of it isn't on the heap.
	conn := newPausingConn(t, -1)

	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	before, peak := stats.HeapInuse, stats.HeapInuse

	sent := make(chan error, 1)
	go func() { sent <- f.module.Send(context.Background(), e, conn) }()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for sending := true; sending; {
		select {
		case err := <-sent:
			if err != nil {
				t.Fatalf("Send: %v", err)
			}
			sending = false
		case <-tick.C:
		}
		runtime.ReadMemStats(&stats)
		peak = max(peak, stats.HeapInuse)
	}

	rise := peak - before
	if rise >= heapRise {
		t.Errorf("the heap in use rose by %d bytes while the export was sent, want under %d", rise, heapRise)
	}
	t.Logf("the heap in use rose by %d bytes from %d", rise, before)
	if view := e.View(); view.State != Sent || view.Exported != len(ids) {
		t.Errorf("view = %+v, want sent with %d messages", view, len(ids))
	}

	result := exporttest.Check(t, conn.bytes(t))
	if len(result.Messages) != len(ids) {
		t.Fatalf("the file holds %d messages, want %d", len(result.Messages), len(ids))
	}
}
