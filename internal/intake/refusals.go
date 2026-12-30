package intake

import (
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/smtpserver"
)

// Reason is why a delivery from an allowed network was refused, failed, or
// broke off.
type Reason struct{ name string }

var (
	unknownAddress    = Reason{"unknown_address"}
	networkNotAllowed = Reason{"network_not_allowed"}
	noEncryption      = Reason{smtpserver.NoEncryption.String()}
	tlsFailed         = Reason{smtpserver.TLSFailed.String()}
	// interrupted is a message whose end never arrived.
	interrupted = Reason{"interrupted"}
	tooLarge    = Reason{"too_large"}
	empty       = Reason{"empty"}
)

func (r Reason) String() string { return r.name }

// counted reports whether Status lists a refusal. The others are only logged:
// no retry can deliver a message that is too large or empty, and the rest say
// nothing about a message.
func (r Reason) counted() bool {
	switch r {
	case unknownAddress, networkNotAllowed, noEncryption, tlsFailed, interrupted:
		return true
	default:
		return false
	}
}

type refusal struct {
	reason Reason
	// sourceID is nil when no source is known.
	sourceID *int64
	// cause is the error behind it, or nil when the reason says it all.
	cause error
}

// Refused records what the SMTP server refused by itself. The sender hasn't
// named a recipient by then, or its command couldn't be read, so no source is
// known.
func (i *Intake) Refused(refused smtpserver.Refusal, cause error) {
	i.recordRefusal(refusal{reason: Reason{refused.String()}, cause: cause})
}

// recordForEach records one refusal for every source of a delivery.
func (i *Intake) recordForEach(sourceIDs []int64, why Reason, cause error) {
	for _, id := range sourceIDs {
		i.recordRefusal(refusal{reason: why, sourceID: &id, cause: cause})
	}
}

// recordRefusal is the only place that says why a delivery was refused. The
// sender isn't told, and the log never holds an address.
func (i *Intake) recordRefusal(refused refusal) {
	if refused.reason.counted() {
		i.refusals.count(refused.reason, refused.sourceID, i.deps.Now())
	}
	fields := []any{"reason", refused.reason.name}
	if refused.sourceID != nil {
		fields = append(fields, "source_id", *refused.sourceID)
	}
	if refused.cause != nil {
		fields = append(fields, "error", withoutAddresses(refused.cause).Error())
	}
	i.deps.Logger.Warn("delivery refused", fields...)
}

// countFailure counts a storage failure for every source of a delivery. The
// failure has its own line in the log.
func (i *Intake) countFailure(sourceIDs []int64, category opstatus.Category) {
	for _, id := range sourceIDs {
		i.refusals.count(Reason{category.String()}, &id, i.deps.Now())
	}
}

// withoutAddresses drops both ends' network addresses, which Go puts into the
// text of a connection's error.
func withoutAddresses(err error) error {
	if failed, ok := errors.AsType[*net.OpError](err); ok {
		return &net.OpError{Op: failed.Op, Net: failed.Net, Err: failed.Err}
	}
	return err
}

// refusals counts what Status shows about senders that couldn't deliver since
// the latest start. Its zero value is empty.
type refusals struct {
	mu sync.Mutex
	// refused has one entry for each reason and source, in the order they
	// first happened.
	refused    []refusedCount
	turnedAway *TurnedAway
}

type refusedCount struct {
	reason Reason
	// sourceID is nil when no source is known.
	sourceID *int64
	count    int
	lastAt   time.Time
}

// TurnedAway counts the connections from networks that no source allows.
type TurnedAway struct {
	Count  int
	LastAt time.Time
	// LastAddress is where the latest one came from.
	LastAddress netip.Addr
}

func (r *refusals) count(why Reason, sourceID *int64, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := slices.IndexFunc(r.refused, func(entry refusedCount) bool {
		return entry.reason == why && equalID(entry.sourceID, sourceID)
	})
	if n < 0 {
		n = len(r.refused)
		r.refused = append(r.refused, refusedCount{reason: why, sourceID: sourceID})
	}
	r.refused[n].count++
	r.refused[n].lastAt = at
}

// WaitingRefusal is a reason for refusals since a source was added that still
// waits for its first delivery.
type WaitingRefusal struct {
	Reason Reason
	LastAt time.Time
}

// whileWaiting returns the refusals that can concern a source added at
// addedAt, one for each reason, in the order they first happened. A refusal
// that names no source can be any mail server's, so every waiting source gets
// it.
func (r *refusals) whileWaiting(sourceID int64, addedAt time.Time) []WaitingRefusal {
	refused, _ := r.snapshot()
	var waiting []WaitingRefusal
	for _, entry := range refused {
		if (entry.sourceID == nil || *entry.sourceID == sourceID) && !entry.lastAt.Before(addedAt) {
			waiting = append(waiting, WaitingRefusal{Reason: entry.reason, LastAt: entry.lastAt})
		}
	}
	return waiting
}

func equalID(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (r *refusals) countTurnedAway(from netip.Addr, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 1
	if r.turnedAway != nil {
		count += r.turnedAway.Count
	}
	r.turnedAway = &TurnedAway{Count: count, LastAt: at, LastAddress: from}
}

// snapshot returns copies, which later refusals don't change.
func (r *refusals) snapshot() ([]refusedCount, *TurnedAway) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.refused), r.turnedAway
}
