// Package testutil holds shared Go test helpers. Only *_test.go files may
// import it; archtest enforces that rule.
package testutil

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

// LockedBuffer is a concurrency-safe bytes.Buffer for capturing JSON log
// output written from multiple goroutines.
type LockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *LockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *LockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

// Entries decodes every JSON log line written so far.
func (b *LockedBuffer) Entries(t testing.TB) []map[string]any {
	t.Helper()
	var entries []map[string]any
	for line := range strings.Lines(b.String()) {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		entries = append(entries, entry)
	}
	return entries
}

// Lines decodes every JSON log line whose "msg" field equals msg.
func (b *LockedBuffer) Lines(t testing.TB, msg string) []map[string]any {
	t.Helper()
	var found []map[string]any
	for _, entry := range b.Entries(t) {
		if entry["msg"] == msg {
			found = append(found, entry)
		}
	}
	return found
}

// NewLogger returns a JSON slog.Logger backed by a new LockedBuffer.
func NewLogger() (*slog.Logger, *LockedBuffer) {
	log := &LockedBuffer{}
	return slog.New(slog.NewJSONHandler(log, nil)), log
}
