package opstatus

import (
	"context"
	"log/slog"
	"slices"
	"time"
)

const (
	// MaxDisplayedFindings is how many findings a Snapshot lists. Its
	// totals count all of them.
	MaxDisplayedFindings = 100
	// MaxLoggedFindings is how many findings of one check get a log line,
	// and how many are kept with their details.
	MaxLoggedFindings = 1_000
)

// IntegrityState is where the integrity check stands.
type IntegrityState struct{ name string }

var (
	IntegrityNotRun   = IntegrityState{"not_run"}
	IntegrityRunning  = IntegrityState{"running"}
	IntegrityFinished = IntegrityState{"finished"}
	IntegrityStopped  = IntegrityState{"stopped"}
)

func (s IntegrityState) String() string { return s.name }

// IntegrityStopCause is why a check couldn't read the catalog or the stored
// originals.
type IntegrityStopCause struct{ name string }

var (
	StopCausePermissionDenied  = IntegrityStopCause{"permission_denied"}
	StopCauseStorageUnreadable = IntegrityStopCause{"storage_unreadable"}
	StopCauseStorageError      = IntegrityStopCause{"storage_error"}
)

func (c IntegrityStopCause) String() string { return c.name }

// IntegrityCounts is how many findings of each kind are left from the latest
// finished check. CatalogDamaged is 0 or 1.
type IntegrityCounts struct {
	MissingOriginal      int
	DamagedOriginal      int
	UnreferencedOriginal int
	CatalogDamaged       int
}

// IntegrityCheck is the state of the integrity check.
type IntegrityCheck struct {
	State IntegrityState
	// StartedAt, Checked, and Total are set only while a check runs.
	StartedAt *time.Time
	Checked   int64
	Total     int64
	// LastFinishedAt stays while a later check runs or after it stops.
	LastFinishedAt *time.Time
	// StoppedAt and StopCause are set only in IntegrityStopped.
	StoppedAt *time.Time
	StopCause IntegrityStopCause
	Counts    IntegrityCounts
}

// IntegrityFinding is one original a check reports. Category is
// StoredOriginalMissing, StoredOriginalDamaged, or OriginalUnreferenced.
// MessageID and CapturedAt are nil for an unreferenced one.
type IntegrityFinding struct {
	Category    Category
	MessageID   *int64
	CapturedAt  *time.Time
	Size        int64
	ContentHash string
}

// findings are the missing, damaged, and unreferenced originals known at one
// time. The counts are exact at any size, and unreferenced holds only the
// first entries.
type findings struct {
	// A message is in at most one of the two sets.
	missing, damaged  bitset
	unreferenced      []UnreferencedOriginal
	unreferencedTotal int
}

// originals is the set for StoredOriginalMissing or StoredOriginalDamaged.
func (f *findings) originals(category Category) *bitset {
	if category == StoredOriginalMissing {
		return &f.missing
	}
	return &f.damaged
}

// claim takes an original that got a message out of the unreferenced ones.
// counted says that the total includes it even when no entry does.
func (f *findings) claim(contentHash string, counted bool) {
	for i, original := range f.unreferenced {
		if original.ContentHash == contentHash {
			f.unreferenced = slices.Delete(f.unreferenced, i, i+1)
			f.unreferencedTotal--
			return
		}
	}
	if counted && f.unreferencedTotal > len(f.unreferenced) {
		f.unreferencedTotal--
	}
}

// integrityRun is what a running check has found. Nothing in it shows before
// the check finishes.
type integrityRun struct {
	findings
	// The first findings in detail. With unreferenced, they hold at most
	// MaxLoggedFindings.
	missingEvents, damagedEvents []FailureEvent
	// restored holds the messages an import confirmed since the check
	// started. The check may have read the original before that.
	restored bitset
	// lastUnreferenced is the newest unreferenced finding's hash. They
	// arrive in the order of their hashes, so it says how far the check is.
	lastUnreferenced string
}

func (r *integrityRun) stored() int {
	return len(r.missingEvents) + len(r.damagedEvents) + len(r.unreferenced)
}

// makeRoom reports whether one more finding of this category can be stored,
// giving up the last one of a kind that's shown later if it has to.
func (r *integrityRun) makeRoom(category Category) bool {
	switch {
	case r.stored() < MaxLoggedFindings:
	case category == OriginalUnreferenced:
		return false
	case len(r.unreferenced) > 0:
		r.unreferenced = r.unreferenced[:len(r.unreferenced)-1]
	case category == StoredOriginalMissing && len(r.damagedEvents) > 0:
		r.damagedEvents = r.damagedEvents[:len(r.damagedEvents)-1]
	default:
		return false
	}
	return true
}

func (r *integrityRun) addOriginal(event FailureEvent) {
	id := *event.MessageID
	set := r.originals(event.Category)
	if set.Has(id) {
		return
	}
	r.resolve(id)
	set.Set(id)
	if !r.makeRoom(event.Category) {
		return
	}
	if event.Category == StoredOriginalMissing {
		r.missingEvents = append(r.missingEvents, event)
	} else {
		r.damagedEvents = append(r.damagedEvents, event)
	}
}

func (r *integrityRun) resolve(id int64) {
	about := func(event FailureEvent) bool { return *event.MessageID == id }
	if r.missing.Has(id) {
		r.missing.Clear(id)
		r.missingEvents = slices.DeleteFunc(r.missingEvents, about)
	}
	if r.damaged.Has(id) {
		r.damaged.Clear(id)
		r.damagedEvents = slices.DeleteFunc(r.damagedEvents, about)
	}
}

// StartIntegrityCheck starts a check of total originals and returns its state
// and true. While one runs, it returns that one's state and false. The earlier
// findings stay until the check finishes.
func (s *Status) StartIntegrityCheck(total int64) (IntegrityCheck, bool) {
	now := s.now()
	s.mu.Lock()
	if s.run != nil {
		defer s.mu.Unlock()
		return s.check, false
	}
	s.run = &integrityRun{}
	s.check = IntegrityCheck{
		State: IntegrityRunning, StartedAt: &now, Total: total,
		LastFinishedAt: s.check.LastFinishedAt, Counts: s.check.Counts,
	}
	check := s.check
	s.mu.Unlock()

	s.logger.LogAttrs(context.Background(), slog.LevelInfo, "integrity check started", slog.Int64("total", total))
	return check, true
}

// IntegrityProgress sets how many originals the running check has read. The
// total rises with it when the archive grew since the start.
func (s *Status) IntegrityProgress(checked, total int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run == nil {
		return
	}
	s.check.Checked, s.check.Total = checked, max(checked, total)
}

// AddIntegrityFinding keeps a finding of the running check until the check
// finishes. Unreferenced originals must arrive in the order of their hashes,
// and while no import can be claiming them.
func (s *Status) AddIntegrityFinding(finding IntegrityFinding) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.run
	if run == nil {
		return
	}
	if finding.Category == OriginalUnreferenced {
		run.unreferencedTotal++
		run.lastUnreferenced = finding.ContentHash
		if run.makeRoom(OriginalUnreferenced) {
			run.unreferenced = append(run.unreferenced, UnreferencedOriginal{ContentHash: finding.ContentHash, Size: finding.Size})
		}
		return
	}
	if s.deleted.Has(*finding.MessageID) || run.restored.Has(*finding.MessageID) {
		return
	}
	run.addOriginal(FailureEvent{
		At: now, LastAt: now, Repeats: 1,
		Category: finding.Category, MessageID: finding.MessageID, ContentHash: &finding.ContentHash,
		CapturedAt: finding.CapturedAt, Size: &finding.Size,
	})
}

// KeepFindingsAfter adds the earlier missing and damaged originals of messages
// with a higher ID to the running check's findings. The check calls it when it
// ends without reading those messages.
func (s *Status) KeepFindingsAfter(messageID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.run
	if run == nil {
		return
	}
	// First the findings with details, because addOriginal skips a message
	// that's already in the set.
	for _, event := range s.failures {
		if isFinding(event) && *event.MessageID > messageID {
			run.addOriginal(event)
		}
	}
	run.missing.AddAfter(messageID, &s.found.missing)
	run.damaged.AddAfter(messageID, &s.found.damaged)
}

// FinishIntegrityCheck shows the running check's findings, with those that
// KeepFindingsAfter added, in place of every earlier one, whether recovery, a
// failed read, or another check found it, and logs them.
func (s *Status) FinishIntegrityCheck(catalogDamaged bool) {
	now := s.now()
	s.mu.Lock()
	run := s.run
	if run == nil {
		s.mu.Unlock()
		return
	}
	started := *s.check.StartedAt
	s.run = nil
	s.found, s.sinceCheck = run.findings, bitset{}
	counts := IntegrityCounts{
		MissingOriginal:      run.missing.Count(),
		DamagedOriginal:      run.damaged.Count(),
		UnreferencedOriginal: run.unreferencedTotal,
	}
	var events []FailureEvent
	if catalogDamaged {
		counts.CatalogDamaged = 1
		events = append(events, FailureEvent{At: now, LastAt: now, Repeats: 1, Category: CatalogDamaged})
	}
	events = slices.Concat(events, run.missingEvents, run.damagedEvents)
	s.failures = slices.DeleteFunc(s.failures, func(event FailureEvent) bool {
		return event.Category == CatalogDamaged || isFinding(event)
	})
	s.failures = append(s.failures, events...)
	s.listed = len(run.missingEvents) + len(run.damagedEvents)
	if len(events) > 0 {
		s.repeating = false
	}
	s.check = IntegrityCheck{State: IntegrityFinished, LastFinishedAt: &now, Counts: counts}
	unreferenced := slices.Clone(run.unreferenced)
	s.mu.Unlock()

	s.logFindings(counts, now.Sub(started), events, unreferenced)
}

func (s *Status) logFindings(counts IntegrityCounts, duration time.Duration, events []FailureEvent, unreferenced []UnreferencedOriginal) {
	events = events[:min(len(events), MaxLoggedFindings)]
	unreferenced = unreferenced[:min(len(unreferenced), MaxLoggedFindings-len(events))]

	attrs := []slog.Attr{
		slog.Int("missing_original", counts.MissingOriginal),
		slog.Int("damaged_original", counts.DamagedOriginal),
		slog.Int("unreferenced_original", counts.UnreferencedOriginal),
		slog.Int("catalog_damaged", counts.CatalogDamaged),
		slog.Int64("duration_ms", duration.Milliseconds()),
	}
	total := counts.MissingOriginal + counts.DamagedOriginal + counts.UnreferencedOriginal + counts.CatalogDamaged
	if omitted := total - len(events) - len(unreferenced); omitted > 0 {
		attrs = append(attrs, slog.Int("omitted_findings", omitted))
	}
	s.logger.LogAttrs(context.Background(), slog.LevelInfo, "integrity check finished", attrs...)

	for _, event := range events {
		attrs := []slog.Attr{slog.String("category", event.Category.String())}
		if event.MessageID != nil {
			attrs = append(attrs, slog.Int64("message_id", *event.MessageID))
		}
		if event.ContentHash != nil {
			attrs = append(attrs, slog.String("content_hash", *event.ContentHash))
		}
		if event.Size != nil {
			attrs = append(attrs, slog.Int64("size", *event.Size))
		}
		if event.CapturedAt != nil {
			attrs = append(attrs, slog.Time("captured_at", *event.CapturedAt))
		}
		s.logger.LogAttrs(context.Background(), slog.LevelError, "integrity finding", attrs...)
	}
	for _, original := range unreferenced {
		s.logger.LogAttrs(context.Background(), slog.LevelWarn, "integrity finding",
			slog.String("category", OriginalUnreferenced.String()),
			slog.String("content_hash", original.ContentHash),
			slog.Int64("size", original.Size),
		)
	}
}

// StopIntegrityCheck ends the running check because it couldn't read the
// catalog or the stored originals. It drops what the check found, and earlier
// findings stay.
func (s *Status) StopIntegrityCheck(cause IntegrityStopCause) {
	now := s.now()
	s.mu.Lock()
	if s.run == nil {
		s.mu.Unlock()
		return
	}
	s.run = nil
	s.check = IntegrityCheck{
		State: IntegrityStopped, LastFinishedAt: s.check.LastFinishedAt,
		StoppedAt: &now, StopCause: cause, Counts: s.check.Counts,
	}
	s.mu.Unlock()

	s.logger.LogAttrs(context.Background(), slog.LevelError, "integrity check stopped", slog.String("cause", cause.String()))
}

// ResolveDeletedMessages drops every missing or damaged original of these
// messages, which are gone from the catalog. A read or a check that was under
// way can't list them again.
func (s *Status) ResolveDeletedMessages(ids []int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		s.deleted.Set(id)
		s.resolve(id)
		if s.run != nil {
			s.run.resolve(id)
		}
	}
}

// ResolveRestoredOriginal drops what is listed about a message's original
// after a capture left a matching one in place. wasUnreferenced says that the
// capture made a new message for an original that was already on disk. It
// keeps the total right for an unreferenced original past the stored entries.
func (s *Status) ResolveRestoredOriginal(messageID int64, contentHash string, wasUnreferenced bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resolve(messageID)
	s.claim(contentHash, wasUnreferenced)
	if run := s.run; run != nil {
		run.resolve(messageID)
		run.restored.Set(messageID)
		run.claim(contentHash, wasUnreferenced && contentHash <= run.lastUnreferenced)
	}
}

// isFinding reports whether the event is in found's missing or damaged set.
func isFinding(event FailureEvent) bool {
	return aboutOriginal(event) && !event.Restored
}

func aboutOriginal(event FailureEvent) bool {
	return (event.Category == StoredOriginalMissing || event.Category == StoredOriginalDamaged) && event.MessageID != nil
}

// recordOriginal lists a failed read of a message's original. A message is
// listed once, under what the newest read found.
func (s *Status) recordOriginal(event FailureEvent, now time.Time) {
	id := *event.MessageID
	if event.Restored {
		// ResolveRestoredOriginal drops a listed one. Listing the
		// restoration as well would put the problem back.
		if !s.found.missing.Has(id) && !s.found.damaged.Has(id) {
			s.list(event, now)
		}
		return
	}
	if s.deleted.Has(id) {
		return
	}
	if s.run != nil {
		found := event
		found.At, found.LastAt, found.Repeats = now, now, 1
		s.run.addOriginal(found)
	}
	set := s.found.originals(event.Category)
	if set.Has(id) {
		return
	}
	s.resolve(id)
	set.Set(id)
	s.sinceCheck.Set(id)
	if s.listed < MaxLoggedFindings {
		s.list(event, now)
		s.listed++
	}
}

// resolve drops the message's missing or damaged original.
func (s *Status) resolve(id int64) {
	var counted *int
	switch {
	case s.found.missing.Has(id):
		s.found.missing.Clear(id)
		counted = &s.check.Counts.MissingOriginal
	case s.found.damaged.Has(id):
		s.found.damaged.Clear(id)
		counted = &s.check.Counts.DamagedOriginal
	default:
		return
	}
	if s.sinceCheck.Has(id) {
		s.sinceCheck.Clear(id)
	} else {
		*counted--
	}
	before := len(s.failures)
	s.failures = slices.DeleteFunc(s.failures, func(event FailureEvent) bool {
		return isFinding(event) && *event.MessageID == id
	})
	s.listed -= before - len(s.failures)
}

func (s *Status) claim(contentHash string, counted bool) {
	s.found.claim(contentHash, counted)
	if s.check.LastFinishedAt != nil {
		s.check.Counts.UnreferencedOriginal = s.found.unreferencedTotal
	}
}

// displayed picks what the screen lists: every failure, except that only the
// first MaxDisplayedFindings of the findings show, in the order catalog
// damaged, missing, damaged, unreferenced.
func (s *Status) displayed() ([]FailureEvent, []UnreferencedOriginal) {
	listed := map[Category]int{}
	for _, event := range s.failures {
		if isFinding(event) {
			listed[event.Category]++
		}
	}
	room := MaxDisplayedFindings - s.check.Counts.CatalogDamaged
	take := func(n int) int {
		n = min(n, room)
		room -= n
		return n
	}
	left := map[Category]int{}
	for _, category := range []Category{StoredOriginalMissing, StoredOriginalDamaged} {
		left[category] = take(listed[category])
	}

	failures := make([]FailureEvent, 0, len(s.failures))
	for _, event := range s.failures {
		if isFinding(event) {
			if left[event.Category] == 0 {
				continue
			}
			left[event.Category]--
		}
		failures = append(failures, event)
	}
	return failures, slices.Clone(s.found.unreferenced[:take(len(s.found.unreferenced))])
}
