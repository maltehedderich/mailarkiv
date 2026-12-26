package intake

import (
	"context"
	"fmt"
	"time"
)

// Report is what Status shows about deliveries. The refusals and connections
// are those since the latest start.
type Report struct {
	// Quiet are the sources that delivered nothing for 24 hours, by name, then
	// ID. They are quiet while intake is off too, because their mail stops
	// then as well.
	Quiet []Source
	// Refused has one entry for each reason and source, in the order they
	// first happened.
	Refused []RefusedDeliveries
	// TurnedAway is nil before the first connection that no source allows.
	TurnedAway *TurnedAway
	// CertificateProblemSince is since when the operator's certificate files
	// can't be used, or nil while they can.
	CertificateProblemSince *time.Time
	// CertificateExpiry is nil until the renewal of the operator's certificate
	// is overdue. It can be set together with CertificateProblemSince, because
	// connections then still get the earlier certificate.
	CertificateExpiry *CertificateExpiry
}

// RefusedDeliveries counts the deliveries that failed for one reason.
type RefusedDeliveries struct {
	Reason Reason
	// Source is nil when the sender's source isn't known.
	Source *RefusedSource
	Count  int
	LastAt time.Time
}

// RefusedSource names a source, removed or not.
type RefusedSource struct {
	ID   int64
	Name string
}

// Problems is what the report adds to the problem count. A refusal adds one
// however often it repeats, because a queued message is refused again at
// every retry. Connections that were turned away add nothing, because
// scanners try every open mail port on the internet.
func (r Report) Problems() int {
	n := len(r.Quiet) + len(r.Refused)
	if r.CertificateProblemSince != nil {
		n++
	}
	if r.CertificateExpiry != nil {
		n++
	}
	return n
}

// Report also looks at the certificate files, so a renewal that went wrong
// shows before the next delivery.
func (i *Intake) Report(ctx context.Context) (Report, error) {
	var report Report
	sources, err := i.Sources(ctx)
	if err != nil {
		return Report{}, err
	}
	for _, source := range sources {
		if source.QuietSince != nil {
			report.Quiet = append(report.Quiet, source)
		}
	}

	refused, turnedAway := i.refusals.snapshot()
	report.TurnedAway = turnedAway
	var sourceIDs []int64
	for _, entry := range refused {
		if entry.sourceID != nil {
			sourceIDs = append(sourceIDs, *entry.sourceID)
		}
	}
	labels, err := i.Labels(ctx, sourceIDs)
	if err != nil {
		return Report{}, err
	}
	for _, entry := range refused {
		deliveries := RefusedDeliveries{Reason: entry.reason, Count: entry.count, LastAt: entry.lastAt}
		if entry.sourceID != nil {
			// A source is never deleted, only marked removed, so its name stays.
			label, ok := labels[*entry.sourceID]
			if !ok {
				return Report{}, fmt.Errorf("SMTP source %d has no name", *entry.sourceID)
			}
			deliveries.Source = &RefusedSource{ID: *entry.sourceID, Name: label.Name}
		}
		report.Refused = append(report.Refused, deliveries)
	}

	if i.files != nil {
		report.CertificateProblemSince, report.CertificateExpiry = i.files.report()
	}
	return report, nil
}
