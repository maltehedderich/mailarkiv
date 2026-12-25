package intake

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net/netip"
	"slices"
	"strings"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/smtpserver"
)

// Allows reports whether any source accepts deliveries from an address, and
// counts the connection as turned away when none does.
func (i *Intake) Allows(from netip.Addr) bool {
	i.mu.RLock()
	allowed := slices.ContainsFunc(i.active, func(source activeSource) bool { return source.allows(from) })
	i.mu.RUnlock()
	if !allowed {
		i.refusals.countTurnedAway(from, i.deps.Now())
	}
	return allowed
}

// Accepts reports whether recipient is the address of a source that allows
// from, and records the refusal when it isn't.
func (i *Intake) Accepts(recipient string, from netip.Addr) bool {
	_, refused := i.receiver(recipient, from)
	if refused != nil {
		i.recordRefusal(*refused)
	}
	return refused == nil
}

func (s activeSource) allows(from netip.Addr) bool {
	return slices.ContainsFunc(s.networks, func(network netip.Prefix) bool { return network.Contains(from) })
}

// receiver returns the ID of the source with the address recipient, or why it
// can't receive from from.
func (i *Intake) receiver(recipient string, from netip.Addr) (int64, *refusal) {
	address := []byte(strings.ToLower(recipient))
	i.mu.RLock()
	defer i.mu.RUnlock()
	// How long the search takes must not tell a stranger how much of an
	// address is right, so it compares every address in full.
	found := -1
	for n, source := range i.active {
		if subtle.ConstantTimeCompare([]byte(source.address), address) == 1 {
			found = n
		}
	}
	if found < 0 {
		return 0, &refusal{reason: unknownAddress}
	}
	source := i.active[found]
	if !source.allows(from) {
		return 0, &refusal{reason: networkNotAllowed, sourceID: &source.id}
	}
	return source.id, nil
}

// receivers returns the source of every recipient, each once, or why one of
// them can't receive the delivery.
func (i *Intake) receivers(delivery smtpserver.Delivery) ([]int64, *refusal) {
	var sourceIDs []int64
	for _, recipient := range delivery.Recipients {
		id, refused := i.receiver(recipient, delivery.From)
		if refused != nil {
			return nil, refused
		}
		if !slices.Contains(sourceIDs, id) {
			sourceIDs = append(sourceIDs, id)
		}
	}
	return sourceIDs, nil
}

// Store archives one delivery for the source of every recipient. Only an
// original that is on disk with its history counts as stored, because the
// mail server deletes its copy then.
//
// A transfer can take long enough for a source to change meanwhile. So the
// sources are asked again once the last byte has arrived, and can't change
// from then until the message is stored. Otherwise a message to an address
// could still arrive after its replacement was confirmed.
func (i *Intake) Store(delivery smtpserver.Delivery) smtpserver.Outcome {
	sourceIDs, refused := i.receivers(delivery)
	if refused != nil {
		i.recordRefusal(*refused)
		return smtpserver.NotAccepted
	}
	body := &recheckedBody{body: delivery.Body, recheck: func() bool {
		i.changes.RLock()
		_, refused = i.receivers(delivery)
		return refused == nil
	}}
	defer func() {
		if body.ended {
			i.changes.RUnlock()
		}
	}()

	meta := archive.DeliveredMeta{SourceIDs: sourceIDs}
	if delivery.Sender != "" {
		sender := strings.ToValidUTF8(delivery.Sender, "\uFFFD")
		meta.EnvelopeSender = &sender
	}
	// A message whose last byte arrived is stored also when the connection
	// ends, so no context of the connection applies.
	result, err := i.deps.Archive.StoreDelivered(context.Background(), body, meta)
	if refused != nil {
		i.recordRefusal(*refused)
		return smtpserver.NotAccepted
	}
	if err != nil {
		i.deps.Logger.Error("delivery not stored",
			"category", opstatus.CatalogWriteFailed.String(), "error", err.Error())
		i.countFailure(sourceIDs, opstatus.CatalogWriteFailed)
		return smtpserver.NotStored
	}
	switch result := result.(type) {
	case archive.Stored:
		return smtpserver.Stored
	case archive.Refused:
		switch result.Reason {
		case archive.TooLarge:
			i.recordForEach(sourceIDs, tooLarge, nil)
			return smtpserver.TooLarge
		case archive.EmptyFile:
			i.recordForEach(sourceIDs, empty, nil)
			return smtpserver.Empty
		}
	case archive.Dropped:
		if !errors.Is(body.broken, smtpserver.ErrStopping) {
			i.recordForEach(sourceIDs, interrupted, body.broken)
		}
	case archive.Failed:
		// The archive has logged it.
		i.countFailure(sourceIDs, result.Category)
		if result.Category == opstatus.StorageFull {
			return smtpserver.StorageFull
		}
	}
	// Only the two refusals above are permanent. After any other result the
	// sender keeps its copy and tries again.
	return smtpserver.NotStored
}

// errNotAccepted ends a message that its recipients no longer accept, so the
// archive drops it like one that broke off.
var errNotAccepted = errors.New("a recipient no longer accepts the message")

// recheckedBody is a message that ends with io.EOF only when recheck agrees.
type recheckedBody struct {
	body io.Reader
	// recheck runs once, when the last byte has arrived. The archive can read
	// the end more than once.
	recheck func() bool
	ended   bool
	end     error
	// broken is the error that ended the message early.
	broken error
}

func (b *recheckedBody) Read(p []byte) (int, error) {
	n, err := b.body.Read(p)
	if err == nil {
		return n, nil
	}
	if !errors.Is(err, io.EOF) {
		b.broken = err
		return n, err
	}
	if !b.ended {
		b.ended, b.end = true, io.EOF
		if !b.recheck() {
			b.end = errNotAccepted
		}
	}
	return n, b.end
}
