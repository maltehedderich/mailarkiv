package testutil

import (
	"slices"
	"sync"
	"testing"
	"time"
)

// FakeClock stands in for time in tests. Timers created through After fire
// only when Advance or Set moves past their deadline.
type FakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	at    time.Time
	fired chan time.Time
}

// NewFakeClock returns a FakeClock starting at start.
func NewFakeClock(start time.Time) *FakeClock {
	return &FakeClock{now: start}
}

func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	c.fireDue()
}

func (c *FakeClock) Set(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
	c.fireDue()
}

func (c *FakeClock) fireDue() {
	c.timers = slices.DeleteFunc(c.timers, func(timer *fakeTimer) bool {
		if timer.at.After(c.now) {
			return false
		}
		timer.fired <- c.now
		return true
	})
}

// After returns a channel that fires when the clock reaches Now()+d, and a
// stop function matching time.Timer.Stop.
func (c *FakeClock) After(d time.Duration) (<-chan time.Time, func() bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &fakeTimer{at: c.now.Add(d), fired: make(chan time.Time, 1)}
	if d <= 0 {
		timer.fired <- c.now
		return timer.fired, func() bool { return false }
	}
	c.timers = append(c.timers, timer)
	return timer.fired, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		before := len(c.timers)
		c.timers = slices.DeleteFunc(c.timers, func(other *fakeTimer) bool { return other == timer })
		return len(c.timers) < before
	}
}

// WaitForTimers waits until n timers are registered, so a subsequent Advance
// fires them.
func (c *FakeClock) WaitForTimers(t testing.TB, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		c.mu.Lock()
		got := len(c.timers)
		c.mu.Unlock()
		if got == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d timers didn't appear within 10s (got %d)", n, got)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
