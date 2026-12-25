package intake

import "github.com/maltehedderich/mailarkiv/internal/smtpserver"

// reason is why a delivery from an allowed network was refused.
type reason struct{ name string }

var (
	unknownAddress    = reason{"unknown_address"}
	networkNotAllowed = reason{"network_not_allowed"}
)

type refusal struct {
	reason reason
	// sourceID is nil when no source is known.
	sourceID *int64
}

// Refused records a delivery that the SMTP server refused by itself. The
// sender hasn't named a recipient by then, so no source is known.
func (i *Intake) Refused(refused smtpserver.Refusal) {
	i.recordRefusal(refusal{reason: reason{refused.String()}})
}

// recordRefusal is the only place that says why a delivery was refused. The
// sender isn't told, and the log never holds an address.
func (i *Intake) recordRefusal(refused refusal) {
	fields := []any{"reason", refused.reason.name}
	if refused.sourceID != nil {
		fields = append(fields, "source_id", *refused.sourceID)
	}
	i.deps.Logger.Warn("delivery refused", fields...)
}
