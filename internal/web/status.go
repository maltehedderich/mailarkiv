package web

import (
	"context"
	"fmt"
	"net/http"

	"github.com/maltehedderich/mailarkiv/internal/intake"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/search"
)

type recoveryJSON struct {
	FinishedAt          string `json:"finished_at"`
	TempFilesRemoved    int    `json:"temp_files_removed"`
	TempFilesNotRemoved int    `json:"temp_files_not_removed"`
	UnreferencedFound   int    `json:"unreferenced_found"`
}

type unreferencedJSON struct {
	ContentHash string `json:"content_hash"`
	Size        int64  `json:"size"`
}

type problemSourceJSON struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Category       string `json:"category"`
	Since          string `json:"since"`
	FailedAttempts *int   `json:"failed_attempts"`
}

type failureJSON struct {
	At          string             `json:"at"`
	Category    string             `json:"category"`
	MessageID   *int64             `json:"message_id,omitempty"`
	ContentHash *string            `json:"content_hash,omitempty"`
	SourceID    *int64             `json:"source_id,omitempty"`
	SourceName  *string            `json:"source_name,omitempty"`
	CapturedAt  *string            `json:"captured_at,omitempty"`
	Size        *int64             `json:"size,omitempty"`
	Restored    bool               `json:"restored"`
	Repeats     int                `json:"repeats"`
	LastAt      string             `json:"last_at"`
	Detail      *failureDetailJSON `json:"detail,omitempty"`
}

// failureDetailJSON holds a search failure's IDs and closed words. Keys that don't
// apply are left out.
type failureDetailJSON struct {
	ExitStatus     *int   `json:"exit_status,omitempty"`
	Signal         *int   `json:"signal,omitempty"`
	Cause          string `json:"cause,omitempty"`
	Operation      string `json:"operation,omitempty"`
	GenerationID   *int64 `json:"generation_id,omitempty"`
	RebuildID      *int64 `json:"rebuild_id,omitempty"`
	FirstMessageID *int64 `json:"first_message_id,omitempty"`
	LastMessageID  *int64 `json:"last_message_id,omitempty"`
	FreeBytes      *int64 `json:"free_bytes,omitempty"`
}

func newFailureDetailJSON(d *opstatus.Detail) *failureDetailJSON {
	if d == nil {
		return nil
	}
	return &failureDetailJSON{
		ExitStatus: d.ExitStatus, Signal: d.Signal, Cause: d.Cause.String(), Operation: d.Operation.String(),
		GenerationID: d.GenerationID, RebuildID: d.RebuildID,
		FirstMessageID: d.FirstMessageID, LastMessageID: d.LastMessageID, FreeBytes: d.FreeBytes,
	}
}

type archiveJSON struct {
	Captured int `json:"captured"`
	// Indexed is null while search is Unavailable or Needs rebuild.
	Indexed    *int64 `json:"indexed"`
	Unreadable int    `json:"unreadable"`
}

type processingJSON struct {
	CleanupFailures       int `json:"cleanup_failures,omitempty"`
	PendingDeletions      int `json:"pending_deletions,omitempty"`
	NotProcessed          int `json:"not_processed"`
	Rereads               int `json:"rereads"`
	ProcessedWithProblems int `json:"processed_with_problems"`
}

type searchStatusJSON struct {
	State        string            `json:"state"`
	NextStartAt  *string           `json:"next_start_at"`
	NeedsRebuild *needsRebuildJSON `json:"needs_rebuild"`
	Restarts     int               `json:"restarts"`
	Indexing     indexingJSON      `json:"indexing"`
	Rebuild      *rebuildJSON      `json:"rebuild"`
}

type needsRebuildJSON struct {
	Cause string `json:"cause"`
	Since string `json:"since"`
}

type indexingJSON struct {
	State           string `json:"state"`
	Waiting         int64  `json:"waiting"`
	Done            *int64 `json:"done"`
	ToDo            *int64 `json:"to_do"`
	FreeBytes       *int64 `json:"free_bytes"`
	PauseBelowBytes int64  `json:"pause_below_bytes"`
	ResumeAtBytes   int64  `json:"resume_at_bytes"`
}

func newSearchStatusJSON(report search.Report) searchStatusJSON {
	status := searchStatusJSON{
		State:       string(report.State.Search),
		NextStartAt: optionalTime(report.NextStartAt),
		Restarts:    report.Restarts,
		Indexing: indexingJSON{
			State:           string(report.State.Indexing),
			Waiting:         report.Waiting,
			FreeBytes:       report.FreeBytes,
			PauseBelowBytes: search.PauseBelowBytes,
			ResumeAtBytes:   search.ResumeAtBytes,
		},
	}
	if mark := report.NeedsRebuild; mark != nil {
		status.NeedsRebuild = &needsRebuildJSON{Cause: mark.Cause.String(), Since: formatTime(mark.Since)}
	}
	if progress := report.Progress; progress != nil {
		status.Indexing.Done, status.Indexing.ToDo = &progress.Done, &progress.ToDo
	}
	if rebuild := report.Rebuild; rebuild != nil {
		status.Rebuild = &rebuildJSON{ID: rebuild.ID, StartedAt: formatTime(rebuild.StartedAt), StartedBy: rebuild.StartedBy}
	}
	return status
}

type integrityJSON struct {
	State          string              `json:"state"`
	StartedAt      *string             `json:"started_at"`
	Checked        *int64              `json:"checked"`
	Total          *int64              `json:"total"`
	LastFinishedAt *string             `json:"last_finished_at"`
	StoppedAt      *string             `json:"stopped_at"`
	StopCause      *string             `json:"stop_cause"`
	Counts         integrityCountsJSON `json:"counts"`
}

type integrityCountsJSON struct {
	MissingOriginal      int `json:"missing_original"`
	DamagedOriginal      int `json:"damaged_original"`
	UnreferencedOriginal int `json:"unreferenced_original"`
	CatalogDamaged       int `json:"catalog_damaged"`
}

func newIntegrityJSON(check opstatus.IntegrityCheck) integrityJSON {
	integrity := integrityJSON{
		State:          check.State.String(),
		StartedAt:      optionalTime(check.StartedAt),
		LastFinishedAt: optionalTime(check.LastFinishedAt),
		StoppedAt:      optionalTime(check.StoppedAt),
		Counts:         integrityCountsJSON(check.Counts),
	}
	switch check.State {
	case opstatus.IntegrityRunning:
		integrity.Checked, integrity.Total = &check.Checked, &check.Total
	case opstatus.IntegrityStopped:
		cause := check.StopCause.String()
		integrity.StopCause = &cause
	}
	return integrity
}

type smtpStatusJSON struct {
	Intake             string                  `json:"intake"`
	Quiet              []quietSourceJSON       `json:"quiet"`
	Refused            []refusedDeliveriesJSON `json:"refused"`
	TurnedAway         *turnedAwayJSON         `json:"turned_away"`
	CertificateProblem *certificateProblemJSON `json:"certificate_problem"`
	CertificateExpiry  *certificateExpiryJSON  `json:"certificate_expiry"`
}

type quietSourceJSON struct {
	ID             int64   `json:"id"`
	Name           string  `json:"name"`
	LastDeliveryAt *string `json:"last_delivery_at"`
	Since          string  `json:"since"`
}

type refusedDeliveriesJSON struct {
	Reason     string  `json:"reason"`
	SourceID   *int64  `json:"source_id"`
	SourceName *string `json:"source_name"`
	Count      int     `json:"count"`
	LastAt     string  `json:"last_at"`
}

type turnedAwayJSON struct {
	Count       int    `json:"count"`
	LastAt      string `json:"last_at"`
	LastAddress string `json:"last_address"`
}

type certificateProblemJSON struct {
	Since string `json:"since"`
}

type certificateExpiryJSON struct {
	ExpiresAt string `json:"expires_at"`
	Expired   bool   `json:"expired"`
}

func newSMTPStatusJSON(state string, report intake.Report) smtpStatusJSON {
	status := smtpStatusJSON{
		Intake:  state,
		Quiet:   make([]quietSourceJSON, len(report.Quiet)),
		Refused: make([]refusedDeliveriesJSON, len(report.Refused)),
	}
	for i, source := range report.Quiet {
		status.Quiet[i] = quietSourceJSON{
			ID:             source.ID,
			Name:           source.Name,
			LastDeliveryAt: optionalTime(source.LastDeliveryAt),
			Since:          formatTime(*source.QuietSince),
		}
	}
	for i, refused := range report.Refused {
		status.Refused[i] = refusedDeliveriesJSON{
			Reason: refused.Reason.String(),
			Count:  refused.Count,
			LastAt: formatTime(refused.LastAt),
		}
		if source := refused.Source; source != nil {
			status.Refused[i].SourceID, status.Refused[i].SourceName = &source.ID, &source.Name
		}
	}
	if turnedAway := report.TurnedAway; turnedAway != nil {
		status.TurnedAway = &turnedAwayJSON{
			Count:       turnedAway.Count,
			LastAt:      formatTime(turnedAway.LastAt),
			LastAddress: turnedAway.LastAddress.String(),
		}
	}
	if since := report.CertificateProblemSince; since != nil {
		status.CertificateProblem = &certificateProblemJSON{Since: formatTime(*since)}
	}
	if expiry := report.CertificateExpiry; expiry != nil {
		status.CertificateExpiry = &certificateExpiryJSON{ExpiresAt: formatTime(expiry.At), Expired: expiry.Expired}
	}
	return status
}

// startIntegrityCheck answers POST /api/integrity/check, which has no body:
// 202 with the check it started, or 200 with the one that already runs.
func startIntegrityCheck(s *server, w http.ResponseWriter, r *http.Request) {
	check, started := s.archive.StartIntegrityCheck(r.Context())
	status := http.StatusOK
	if started {
		status = http.StatusAccepted
	}
	writeJSON(w, status, struct {
		Integrity integrityJSON `json:"integrity"`
	}{newIntegrityJSON(check)})
}

// readStatus answers GET /api/status. It reads opstatus, the names of the
// sources its events point to, the sources with problems, the message counts,
// and the reports of the intake and search modules. No route here changes the
// archive.
func readStatus(s *server, w http.ResponseWriter, r *http.Request) {
	problemSources, err := s.collect.ProblemSources(r.Context())
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	counts, err := s.archive.ProcessingCounts(r.Context())
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	report, err := s.search.Report(r.Context())
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	deliveries, err := s.intake.Report(r.Context())
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}
	snapshot := s.status.Snapshot()
	var sourceIDs []int64
	for _, failure := range snapshot.Failures {
		if failure.SourceID != nil {
			sourceIDs = append(sourceIDs, *failure.SourceID)
		}
	}
	labels, err := s.collect.SourceLabels(r.Context(), sourceIDs)
	if err != nil {
		s.writeInternalError(w, r, err)
		return
	}

	// Recovery runs before the server listens, so a served request always has one.
	var recovery *recoveryJSON
	if result := snapshot.Recovery; result != nil {
		recovery = &recoveryJSON{
			FinishedAt:          formatTime(result.FinishedAt),
			TempFilesRemoved:    result.TempFilesRemoved,
			TempFilesNotRemoved: result.TempFilesNotRemoved,
			UnreferencedFound:   result.UnreferencedFound,
		}
	}
	unreferenced := make([]unreferencedJSON, 0, len(snapshot.Unreferenced))
	for _, original := range snapshot.Unreferenced {
		unreferenced = append(unreferenced, unreferencedJSON{original.ContentHash, original.Size})
	}
	failures := make([]failureJSON, 0, len(snapshot.Failures))
	for _, failure := range snapshot.Failures {
		event := failureJSON{
			At:          formatTime(failure.At),
			Category:    failure.Category.String(),
			MessageID:   failure.MessageID,
			ContentHash: failure.ContentHash,
			SourceID:    failure.SourceID,
			CapturedAt:  optionalTime(failure.CapturedAt),
			Size:        failure.Size,
			Restored:    failure.Restored,
			Repeats:     failure.Repeats,
			LastAt:      formatTime(failure.LastAt),
			Detail:      newFailureDetailJSON(failure.Detail),
		}
		if failure.SourceID != nil {
			// A source is never deleted, only marked removed, so its name stays.
			label, ok := labels[*failure.SourceID]
			if !ok {
				s.writeInternalError(w, r, fmt.Errorf("source %d has no name", *failure.SourceID))
				return
			}
			event.SourceName = &label.Name
		}
		failures = append(failures, event)
	}

	sources := make([]problemSourceJSON, len(problemSources))
	for i, source := range problemSources {
		sources[i] = problemSourceJSON{
			ID:             source.ID,
			Name:           source.Name,
			Category:       source.Category.String(),
			Since:          formatTime(source.Since),
			FailedAttempts: source.FailedAttempts,
		}
	}

	writeJSON(w, http.StatusOK, struct {
		StartedAt            string              `json:"started_at"`
		Archive              archiveJSON         `json:"archive"`
		Processing           processingJSON      `json:"processing"`
		Search               searchStatusJSON    `json:"search"`
		Integrity            integrityJSON       `json:"integrity"`
		Recovery             *recoveryJSON       `json:"recovery"`
		Sources              []problemSourceJSON `json:"sources"`
		SMTP                 smtpStatusJSON      `json:"smtp"`
		UnreferencedTotal    int                 `json:"unreferenced_total"`
		Unreferenced         []unreferencedJSON  `json:"unreferenced"`
		MissingOriginalTotal int                 `json:"missing_original_total"`
		DamagedOriginalTotal int                 `json:"damaged_original_total"`
		Failures             []failureJSON       `json:"failures"`
		License              *licenseJSON        `json:"license"`
	}{
		formatTime(snapshot.StartedAt),
		archiveJSON{counts.Captured, report.Indexed, counts.Unreadable},
		processingJSON{
			CleanupFailures: counts.CleanupFailures, PendingDeletions: counts.PendingDeletions,
			NotProcessed: counts.NotProcessed, Rereads: counts.Rereads,
			ProcessedWithProblems: counts.ProcessedWithProblems,
		},
		newSearchStatusJSON(report),
		newIntegrityJSON(snapshot.Integrity),
		recovery, sources, newSMTPStatusJSON(s.intakeState(), deliveries),
		snapshot.UnreferencedTotal, unreferenced,
		snapshot.MissingOriginalTotal, snapshot.DamagedOriginalTotal, failures,
		s.licenseAnswer(),
	})
}

// problemCount is the number every signed-in page shows: each missing,
// damaged, and unreferenced original once, a damaged catalog, every other
// failure with its repeats, the problem sources, and the problems with SMTP
// deliveries, plus one while search is Unavailable or Needs rebuild, one while
// indexing is Paused, and one for a license that is about to expire, has
// expired, or can't be used. Messages with processing problems have their own
// list and don't count, and neither do messages waiting to be read again.
func (s *server) problemCount(ctx context.Context) (int, error) {
	sources, err := s.collect.ProblemSources(ctx)
	if err != nil {
		return 0, err
	}
	deliveries, err := s.intake.Report(ctx)
	if err != nil {
		return 0, err
	}
	count := s.status.ProblemCount() + len(sources) + deliveries.Problems()
	state := s.search.State()
	if state.Search != search.SearchAvailable {
		count++
	}
	if state.Indexing == search.IndexingPaused {
		count++
	}
	if s.license != nil && s.license().isProblem() {
		count++
	}
	return count, nil
}
