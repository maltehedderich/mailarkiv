package intake

import (
	"errors"
	"net"

	"github.com/maltehedderich/mailarkiv/internal/smtpserver"
)

// reason is why a delivery from an allowed network was refused or broke off.
type reason struct{ name string }

var (
	unknownAddress    = reason{"unknown_address"}
	networkNotAllowed = reason{"network_not_allowed"}
	tooLarge          = reason{"too_large"}
	empty             = reason{"empty"}
	// interrupted is a message whose end never arrived.
	interrupted = reason{"interrupted"}
)

type refusal struct {
	reason reason
	// sourceID is nil when no source is known.
	sourceID *int64
	// cause is the error behind it, or nil when the reason says it all.
	cause error
}

// Refused records what the SMTP server refused by itself. The sender hasn't
// named a recipient by then, or its command couldn't be read, so no source is
// known.
func (i *Intake) Refused(refused smtpserver.Refusal, cause error) {
	i.recordRefusal(refusal{reason: reason{refused.String()}, cause: cause})
}

// recordForEach records one refusal for every source of a delivery.
func (i *Intake) recordForEach(sourceIDs []int64, why reason, cause error) {
	for _, id := range sourceIDs {
		i.recordRefusal(refusal{reason: why, sourceID: &id, cause: cause})
	}
}

// recordRefusal is the only place that says why a delivery was refused. The
// sender isn't told, and the log never holds an address.
func (i *Intake) recordRefusal(refused refusal) {
	fields := []any{"reason", refused.reason.name}
	if refused.sourceID != nil {
		fields = append(fields, "source_id", *refused.sourceID)
	}
	if refused.cause != nil {
		fields = append(fields, "error", withoutAddresses(refused.cause).Error())
	}
	i.deps.Logger.Warn("delivery refused", fields...)
}

// withoutAddresses drops both ends' network addresses, which Go puts into the
// text of a connection's error.
func withoutAddresses(err error) error {
	if failed, ok := errors.AsType[*net.OpError](err); ok {
		return &net.OpError{Op: failed.Op, Net: failed.Net, Err: failed.Err}
	}
	return err
}
