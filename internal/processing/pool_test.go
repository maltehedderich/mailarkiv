package processing

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// fakeWait stands in for the clock the interactive wait reads. It notes the
// wait asked for, and the wait ends when the test fires it. fire has no buffer,
// so a send on it completes only while the pool still waits.
type fakeWait struct {
	asked chan time.Duration
	fire  chan time.Time
}

func newFakeWait() *fakeWait {
	return &fakeWait{asked: make(chan time.Duration, 1), fire: make(chan time.Time)}
}

func (f *fakeWait) after(d time.Duration) <-chan time.Time {
	f.asked <- d
	return f.fire
}

// busyWorkers counts the workers a request holds.
func (p *Pool) busyWorkers() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	busy := 0
	for w := range p.workers {
		if w.busy {
			busy++
		}
	}
	return busy
}

func waitUntilBusy(t *testing.T, pool *Pool, want int) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for pool.busyWorkers() != want {
		if time.Now().After(deadline) {
			t.Fatalf("%d workers busy after 30 s, want %d", pool.busyWorkers(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestInteractivePoolBusy(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	// The full limit, so the hung workers stay busy until the test ends them.
	pool, err := NewInteractivePool(InteractiveWorkers, MessageLimit, InteractiveWait, modeWorkerCommand(marker, "hang"), slogDiscard())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	wait := newFakeWait()
	pool.after = wait.after

	original := plainFixture(t, "plain-text.eml")
	request := workerRequest{Op: "read", Size: int64(len(original))}
	hung, stop := context.WithCancel(context.Background())
	defer stop()
	results := make(chan error, InteractiveWorkers)
	for range InteractiveWorkers {
		go func() {
			_, err := pool.readFor(hung, request, bytes.NewReader(original))
			results <- err
		}()
	}
	waitUntilBusy(t, pool, InteractiveWorkers)

	third := make(chan error, 1)
	go func() {
		_, err := pool.readFor(context.Background(), request, bytes.NewReader(original))
		third <- err
	}()
	// Only a request that finds no idle worker starts the wait.
	if got := <-wait.asked; got != 30*time.Second {
		t.Fatalf("the third request waits up to %s, want 30 s", got)
	}
	select {
	case err := <-third:
		t.Fatalf("the third request returned %v before its wait ended", err)
	case wait.fire <- time.Now():
	}
	select {
	case err := <-third:
		if !errors.Is(err, ErrBusy) {
			t.Errorf("the third request returned %v, want ErrBusy", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the third request didn't return after its wait")
	}

	stop()
	for range InteractiveWorkers {
		if err := <-results; !errors.Is(err, context.Canceled) {
			t.Errorf("a hung request returned %v, want context.Canceled", err)
		}
	}
}

// The background pool has no wait: a request that finds its worker busy waits
// as long as its context allows.
func TestBackgroundPoolWaits(t *testing.T) {
	pool := newTestPoolWith(t, 1, modeWorkerCommand("", "hang"), slogDiscard())
	asked := make(chan struct{}, 1)
	pool.after = func(time.Duration) <-chan time.Time {
		asked <- struct{}{}
		return nil
	}
	original := plainFixture(t, "plain-text.eml")
	request := workerRequest{Op: "read", Size: int64(len(original))}
	hung, stop := context.WithCancel(t.Context())
	defer stop()
	first := make(chan error, 1)
	go func() {
		_, err := pool.readFor(hung, request, bytes.NewReader(original))
		first <- err
	}()
	waitUntilBusy(t, pool, 1)

	ended, end := context.WithCancel(t.Context())
	end()
	if _, err := pool.readFor(ended, request, bytes.NewReader(original)); !errors.Is(err, context.Canceled) {
		t.Errorf("a waiting request returned %v when its context ended, want context.Canceled", err)
	}
	select {
	case <-asked:
		t.Error("a background request started a wait")
	default:
	}
	stop()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Errorf("the hung request returned %v, want context.Canceled", err)
	}
}
