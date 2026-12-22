package processing

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/fault"
	"github.com/maltehedderich/mailarkiv/internal/mailparse"
)

// batchSize is how many messages one pass takes from the catalog.
const batchSize = 100

// retryWait is how long processing waits after the catalog failed.
const retryWait = time.Second

// pollInterval is how often idle processing looks for new messages anyway,
// because another process, such as the import command, may add them without
// a signal here.
const pollInterval = 5 * time.Second

// Processor reads new captures first, then messages waiting to be read again.
type Processor struct {
	archive   *archive.Archive
	pool      *Pool
	logger    *slog.Logger
	processed chan struct{}
	// skipped holds messages with unavailable originals, and rereads whose
	// worker stopped, so each records its failure event once. A restore in
	// this process clears it, and so does a restart. A restore by another
	// process sends no signal here, so its message waits for the restart.
	// Only Run's goroutine touches it.
	skipped map[int64]bool
}

// New returns a processor that reads originals through background.
func New(a *archive.Archive, background *Pool, logger *slog.Logger) *Processor {
	return &Processor{
		archive:   a,
		pool:      background,
		logger:    logger,
		processed: make(chan struct{}, 1),
		skipped:   make(map[int64]bool),
	}
}

// Processed fires after a result is recorded, so the indexer can wake.
func (p *Processor) Processed() <-chan struct{} { return p.processed }

// Run processes until ctx ends. It wakes when a capture in this process adds
// a message or restores an original, and every pollInterval while idle.
func (p *Processor) Run(ctx context.Context) {
	for {
		select {
		case <-p.archive.RestoreSignal():
			clear(p.skipped)
		default:
		}
		taken, err := p.runOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			p.logger.Error("processing", "error", err.Error())
			select {
			case <-ctx.Done():
				return
			case <-time.After(retryWait):
			}
			continue
		}
		if taken > 0 {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-p.archive.CaptureSignal():
		case <-p.archive.RestoreSignal():
			clear(p.skipped)
		case <-time.After(pollInterval):
		}
	}
}

// runOnce processes one batch and returns how many messages it took.
func (p *Processor) runOnce(ctx context.Context) (int, error) {
	// A storage failure must not stop new captures from being processed.
	cleaned, cleanupErr := p.archive.Cleanup(ctx, batchSize)
	retries, err := p.archive.Retries(ctx, batchSize)
	if err != nil {
		return 0, err
	}
	for _, id := range retries {
		answer, first, trusted, err := p.readTrusted(ctx, id)
		if err != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			_, original := skipCategory(err)
			if !original {
				p.logger.Warn("retry failed", "message_id", id, "category", "worker")
			}
			if err := p.archive.FailRetry(ctx, id, original); err != nil {
				return 0, err
			}
			continue
		}
		result := resultOf(answer.Message, first)
		result.Trusted = trusted
		if err := p.archive.RecordRetry(ctx, id, result); err != nil {
			return 0, err
		}
		delete(p.skipped, id)
		select {
		case p.processed <- struct{}{}:
		default:
		}
	}
	ids, err := p.archive.NotProcessed(ctx, batchSize, p.skipped)
	if err != nil {
		return 0, err
	}
	reread := len(ids) == 0
	if reread {
		ids, err = p.archive.Rereads(ctx, batchSize, p.skipped)
		if err != nil {
			return 0, err
		}
	}
	for _, id := range ids {
		if err := p.process(ctx, id, reread); err != nil {
			return 0, err
		}
	}
	return len(ids) + len(retries) + cleaned, cleanupErr
}

func (p *Processor) process(ctx context.Context, id int64, reread bool) error {
	answer, firstArchivedAt, trusted, err := p.readTrusted(ctx, id)
	// A message deleted since it was listed has nothing left to process.
	if errors.Is(err, archive.ErrNotFound) {
		return nil
	}
	if category, ok := skipCategory(err); ok {
		p.skipped[id] = true
		p.logger.Warn("processing skipped", "message_id", id, "category", category)
		return nil
	}
	var result archive.ProcessingResult
	if stopped, ok := errors.AsType[*WorkerStoppedError](err); ok {
		// The message has a result, and no answer came to replace it. An
		// answer always replaces it, even one that the message can't be read:
		// the parser would give the same one again after every start.
		if reread {
			p.skipped[id] = true
			p.logger.Warn("reread skipped", "message_id", id, "category", "worker")
			return nil
		}
		result = stoppedResult(stopped, firstArchivedAt)
	} else if err != nil {
		return err
	} else {
		result = resultOf(answer.Message, firstArchivedAt)
	}
	// A message whose trust changed while it was read stays queued, and the
	// next pass reads it again.
	result.Trusted = trusted
	if reread {
		err = p.archive.RecordReread(ctx, id, result)
	} else {
		_, err = p.archive.RecordProcessed(ctx, id, result)
	}
	if err != nil {
		return err
	}
	_ = fault.At("after-processing-commit")
	select {
	case p.processed <- struct{}{}:
	default:
	}
	return nil
}

// skipCategory names the failure event OpenVerified recorded for an
// original processing can't read.
func skipCategory(err error) (string, bool) {
	switch {
	case errors.Is(err, archive.ErrOriginalMissing):
		return "stored_original_missing", true
	case errors.Is(err, archive.ErrOriginalDamaged):
		return "stored_original_damaged", true
	}
	return "", false
}

// stoppedResult is the result for a message no worker could finish: it took
// too long, or broke two workers in a row. The closed list of kinds has no
// better fit for the second than the message's structure.
func stoppedResult(stopped *WorkerStoppedError, firstArchivedAt time.Time) archive.ProcessingResult {
	kind := mailparse.MalformedStructure
	if stopped.TookTooLong {
		kind = mailparse.TookTooLong
	}
	return archive.ProcessingResult{
		State:    archive.Unreadable,
		ListDate: firstArchivedAt,
		Problems: []archive.Problem{{Position: "", Kind: string(kind)}},
	}
}

func resultOf(m mailparse.Message, firstArchivedAt time.Time) archive.ProcessingResult {
	var problems []archive.Problem
	for _, problem := range m.Problems {
		problems = append(problems, archive.Problem{
			Position: problem.Position, DeclaredType: nonEmpty(problem.DeclaredType), Kind: string(problem.Kind),
		})
	}
	if m.Unreadable {
		return archive.ProcessingResult{State: archive.Unreadable, ListDate: firstArchivedAt, Problems: problems}
	}
	listDate, reason := mailparse.ListDate(m.Date, firstArchivedAt)
	s := m.Summary()
	state := archive.Processed
	if len(problems) > 0 {
		state = archive.ProcessedWithProblems
	}
	return archive.ProcessingResult{
		State:    state,
		ListDate: listDate,
		Summary: &archive.Summary{
			SenderName:     s.SenderName,
			SenderAddress:  s.SenderAddress,
			MoreSenders:    s.MoreSenders,
			Subject:        s.Subject,
			DateHeader:     s.DateHeader,
			DateReason:     nonEmpty(string(reason)),
			HasAttachments: s.HasAttachments,
			Unwrapped:      m.Envelope != nil,
		},
		Problems: problems,
	}
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
