// Package opstatus holds what the status screen shows: the start time, the
// recovery result, the integrity check, the unreferenced originals, and the
// failure events since the latest start. Each of these also goes to the log, so
// a restart loses nothing an operator can't still read.
//
// No type here has a field for a subject, a message address, a body, a file
// name, or an account address.
package opstatus

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Category is one of the failure categories below. Its fields are private, so
// no other package can make another.
type Category struct {
	name string
	// search marks the categories of the search process and its index,
	// which log as "search failure" with their detail.
	search bool
}

var (
	StorageFull           = Category{name: "storage_full"}
	StorageWriteFailed    = Category{name: "storage_write_failed"}
	CatalogWriteFailed    = Category{name: "catalog_write_failed"}
	StoredOriginalMissing = Category{name: "stored_original_missing"}
	StoredOriginalDamaged = Category{name: "stored_original_damaged"}
	TempFileNotRemoved    = Category{name: "temp_file_not_removed"}
	// MessageTooLarge and MessageRemoved name a source, never a message.
	MessageTooLarge = Category{name: "message_too_large"}
	MessageRemoved  = Category{name: "message_removed"}
	// Only an integrity check finds these two.
	CatalogDamaged       = Category{name: "catalog_damaged"}
	OriginalUnreferenced = Category{name: "unreferenced_original"}

	SearchProcessStopped      = Category{name: "search_process_stopped", search: true}
	SearchProcessDidNotStart  = Category{name: "search_process_did_not_start", search: true}
	SearchProcessDidNotAnswer = Category{name: "search_process_did_not_answer", search: true}
	IndexWriteFailed          = Category{name: "index_write_failed", search: true}
	IndexMaintenanceFailed    = Category{name: "index_maintenance_failed", search: true}
	IndexNeedsRebuild         = Category{name: "index_needs_rebuild", search: true}
	LowDiskSpace              = Category{name: "low_disk_space", search: true}
	RebuildFailed             = Category{name: "rebuild_failed", search: true}
)

// String returns the category's name, which the log, the API, and the frontend
// share.
func (c Category) String() string { return c.name }

// Cause is a closed reason in a search failure's detail.
type Cause struct{ name string }

var (
	// Why the search process didn't start.
	CauseMissing       = Cause{"missing"}
	CauseNotExecutable = Cause{"not_executable"}
	CauseBadHello      = Cause{"bad_hello"}
	// Why an index write failed.
	CauseNoSpace          = Cause{"no_space"}
	CausePermissionDenied = Cause{"permission_denied"}
	CauseOther            = Cause{"other"}
	// Why the index needs a rebuild.
	CauseSearchProcessStopped   = Cause{"search_process_stopped"}
	CauseIndexMaintenanceFailed = Cause{"index_maintenance_failed"}
	CauseIndexDamaged           = Cause{"index_damaged"}
)

func (c Cause) String() string { return c.name }

// Operation names a call to the search process.
type Operation struct{ name string }

var (
	OperationOpen     = Operation{"open"}
	OperationIndex    = Operation{"index"}
	OperationSearch   = Operation{"search"}
	OperationMaintain = Operation{"maintain"}
	OperationClose    = Operation{"close"}
)

func (o Operation) String() string { return o.name }

// Detail holds the IDs and closed causes of a search failure. A field that
// doesn't apply is nil or zero.
type Detail struct {
	ExitStatus     *int
	Signal         *int
	Cause          Cause
	Operation      Operation
	GenerationID   *int64
	RebuildID      *int64
	FirstMessageID *int64
	LastMessageID  *int64
	FreeBytes      *int64
}

func (d *Detail) attrs() []slog.Attr {
	var attrs []slog.Attr
	optional := func(key string, value any, set bool) {
		if set {
			attrs = append(attrs, slog.Any(key, value))
		}
	}
	optional("exit_status", deref(d.ExitStatus), d.ExitStatus != nil)
	optional("signal", deref(d.Signal), d.Signal != nil)
	optional("cause", d.Cause.name, d.Cause != Cause{})
	optional("operation", d.Operation.name, d.Operation != Operation{})
	optional("generation_id", deref(d.GenerationID), d.GenerationID != nil)
	optional("rebuild_id", deref(d.RebuildID), d.RebuildID != nil)
	optional("first_message_id", deref(d.FirstMessageID), d.FirstMessageID != nil)
	optional("last_message_id", deref(d.LastMessageID), d.LastMessageID != nil)
	optional("free_bytes", deref(d.FreeBytes), d.FreeBytes != nil)
	return attrs
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// RecoveryResult is what startup recovery found.
type RecoveryResult struct {
	FinishedAt          time.Time
	TempFilesRemoved    int
	TempFilesNotRemoved int
	UnreferencedFound   int
	Duration            time.Duration
}

// UnreferencedOriginal is a stored original with no catalog entry. It leaves
// the list when an import of those bytes commits.
type UnreferencedOriginal struct {
	ContentHash string
	Size        int64
}

// FailureEvent is one failure since the latest start. MessageID, ContentHash,
// and SourceID are nil where they don't apply. SourceID is set only for
// MessageTooLarge and MessageRemoved. Restored means an import has already
// replaced the stored original.
type FailureEvent struct {
	At          time.Time
	Category    Category
	MessageID   *int64
	ContentHash *string
	SourceID    *int64
	Restored    bool
	// CapturedAt and Size are the message's, set only for
	// StoredOriginalMissing and StoredOriginalDamaged.
	CapturedAt *time.Time
	Size       *int64
	// Detail is set only for the search categories. A repeat keeps the
	// first failure's detail.
	Detail *Detail
	// Repeats counts the failures this event stands for, at least 1, and
	// LastAt is the newest one's time. Only search failures repeat.
	Repeats int
	LastAt  time.Time
}

// Snapshot is a copy of the status at one moment. Unreferenced and Failures
// together list at most MaxDisplayedFindings missing, damaged, and unreferenced
// originals, and the totals count every one.
type Snapshot struct {
	StartedAt            time.Time
	Recovery             *RecoveryResult // Nil until recovery has run.
	Integrity            IntegrityCheck
	UnreferencedTotal    int
	MissingOriginalTotal int
	DamagedOriginalTotal int
	Unreferenced         []UnreferencedOriginal
	Failures             []FailureEvent
}

// Status is safe for concurrent use.
type Status struct {
	logger *slog.Logger
	now    func() time.Time

	mu        sync.Mutex
	startedAt time.Time
	recovery  *RecoveryResult
	// failures lists every failure, except that it holds only the first of
	// the messages in found. listed counts those.
	failures []FailureEvent
	listed   int
	// repeating says the newest event takes the next failure of its
	// category, because no success of that kind has come since.
	repeating bool

	// found is what recovery, failed reads, and the latest finished check
	// found and nothing has resolved.
	found findings
	// sinceCheck holds the messages in found that the latest finished check
	// didn't count.
	sinceCheck bitset
	// deleted holds every message deleted since the start.
	deleted bitset
	check   IntegrityCheck
	run     *integrityRun // Nil unless a check runs.
}

// New starts the status at the clock's current time.
func New(logger *slog.Logger, now func() time.Time) *Status {
	return &Status{logger: logger, now: now, startedAt: now(), check: IntegrityCheck{State: IntegrityNotRun}}
}

// RecordFailure lists the event at the current time and logs it. Search
// failures arrive without anyone acting, often in runs while the search
// process keeps failing, so a search failure of the newest event's category
// adds a repeat to that event instead, until RecordSuccess ends the run. That
// bounds the list by changes of category, not by time. A message whose original
// is missing or damaged is listed once, however often a read fails. Every
// failure logs.
func (s *Status) RecordFailure(event FailureEvent) {
	if event.Category == (Category{}) {
		panic("opstatus: a failure event needs a category")
	}
	now := s.now()

	s.mu.Lock()
	last := len(s.failures) - 1
	switch {
	case aboutOriginal(event):
		s.recordOriginal(event, now)
	case s.repeating && s.failures[last].Category == event.Category:
		s.failures[last].Repeats++
		s.failures[last].LastAt = now
	default:
		s.list(event, now)
	}
	s.mu.Unlock()

	attrs := []slog.Attr{slog.String("category", event.Category.String())}
	if event.MessageID != nil {
		attrs = append(attrs, slog.Int64("message_id", *event.MessageID))
	}
	if event.ContentHash != nil {
		attrs = append(attrs, slog.String("content_hash", *event.ContentHash))
	}
	if event.SourceID != nil {
		attrs = append(attrs, slog.Int64("source_id", *event.SourceID))
	}
	if event.Restored {
		attrs = append(attrs, slog.Bool("restored", true))
	}
	msg := "failure"
	if event.Category.search {
		msg = "search failure"
		if event.Detail != nil {
			attrs = append(attrs, event.Detail.attrs()...)
		}
	}
	s.logger.LogAttrs(context.Background(), slog.LevelError, msg, attrs...)
}

// list appends the event as a new one.
func (s *Status) list(event FailureEvent, now time.Time) {
	event.At, event.LastAt, event.Repeats = now, now, 1
	s.failures = append(s.failures, event)
	s.repeating = event.Category.search
}

// RecordSuccess ends the newest event's run of repeats if it has this
// category. A success is a started search process, an answered call, a
// committed batch, a finished maintenance run, or free space back at the
// resume level, matching the failure category it ends.
func (s *Status) RecordSuccess(category Category) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if last := len(s.failures) - 1; last >= 0 && s.failures[last].Category == category {
		s.repeating = false
	}
}

// RecordRecovery keeps startup recovery's result and logs it, with the duration
// the sizing test reads.
func (s *Status) RecordRecovery(result RecoveryResult) {
	s.mu.Lock()
	s.recovery = &result
	s.mu.Unlock()

	s.logger.LogAttrs(context.Background(), slog.LevelInfo, "recovery finished",
		slog.Int("temp_files_removed", result.TempFilesRemoved),
		slog.Int("temp_files_not_removed", result.TempFilesNotRemoved),
		slog.Int("unreferenced_found", result.UnreferencedFound),
		slog.Int64("duration_ms", result.Duration.Milliseconds()),
	)
}

// AddUnreferenced lists a stored original that has no catalog entry and logs it.
func (s *Status) AddUnreferenced(original UnreferencedOriginal) {
	s.mu.Lock()
	s.found.unreferencedTotal++
	if len(s.found.unreferenced) < MaxLoggedFindings {
		s.found.unreferenced = append(s.found.unreferenced, original)
	}
	s.mu.Unlock()

	s.logger.LogAttrs(context.Background(), slog.LevelWarn, "unreferenced original",
		slog.String("content_hash", original.ContentHash),
		slog.Int64("size", original.Size),
	)
}

// RemoveUnreferenced takes the original with this hash off the list, if it's
// there.
func (s *Status) RemoveUnreferenced(contentHash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.claim(contentHash, false)
}

// ProblemCount is this package's part of the number every signed-in page
// shows: each missing, damaged, or unreferenced original once, plus every other
// failure, counting each repeat.
func (s *Status) ProblemCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := s.found.unreferencedTotal + s.found.missing.Count() + s.found.damaged.Count()
	for _, event := range s.failures {
		if !isFinding(event) {
			count += event.Repeats
		}
	}
	return count
}

// Snapshot copies the status, so the caller can't change it.
func (s *Status) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot := Snapshot{
		StartedAt:            s.startedAt,
		Integrity:            s.check,
		UnreferencedTotal:    s.found.unreferencedTotal,
		MissingOriginalTotal: s.found.missing.Count(),
		DamagedOriginalTotal: s.found.damaged.Count(),
	}
	snapshot.Failures, snapshot.Unreferenced = s.displayed()
	if s.recovery != nil {
		recovery := *s.recovery
		snapshot.Recovery = &recovery
	}
	return snapshot
}
