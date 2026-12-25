package intake

import (
	"context"
	"crypto/subtle"
	"net/netip"
	"slices"
	"strings"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/smtpserver"
)

// Accepts reports whether recipient is the address of a source that allows
// from.
func (i *Intake) Accepts(recipient string, from netip.Addr) bool {
	_, ok := i.receiver(recipient, from)
	return ok
}

// receiver returns the ID of the source with the address recipient, when that
// source allows from.
func (i *Intake) receiver(recipient string, from netip.Addr) (int64, bool) {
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
		return 0, false
	}
	source := i.active[found]
	allowed := slices.ContainsFunc(source.networks, func(network netip.Prefix) bool { return network.Contains(from) })
	return source.id, allowed
}

// Store archives one delivery for the source of every recipient. Only an
// original that is on disk with its history counts as stored, because the
// mail server deletes its copy then.
func (i *Intake) Store(delivery smtpserver.Delivery) smtpserver.Outcome {
	var sourceIDs []int64
	for _, recipient := range delivery.Recipients {
		if id, ok := i.receiver(recipient, delivery.From); ok && !slices.Contains(sourceIDs, id) {
			sourceIDs = append(sourceIDs, id)
		}
	}
	if len(sourceIDs) == 0 {
		return smtpserver.NotStored
	}
	meta := archive.DeliveredMeta{SourceIDs: sourceIDs}
	if delivery.Sender != "" {
		sender := strings.ToValidUTF8(delivery.Sender, "\uFFFD")
		meta.EnvelopeSender = &sender
	}
	// A message whose last byte arrived is stored also when the connection
	// ends, so no context of the connection applies.
	result, err := i.deps.Archive.StoreDelivered(context.Background(), delivery.Body, meta)
	if err != nil {
		i.deps.Logger.Error("delivery not stored", "error", err.Error())
		return smtpserver.NotStored
	}
	if _, ok := result.(archive.Stored); !ok {
		return smtpserver.NotStored
	}
	return smtpserver.Stored
}
