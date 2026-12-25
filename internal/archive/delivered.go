package archive

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
)

// DeliveredMeta is what a delivery records besides the bytes.
type DeliveredMeta struct {
	// EnvelopeSender is nil when the sender gave none. It must be valid UTF-8.
	EnvelopeSender *string
	// SourceIDs are the SMTP sources the message was delivered to, at least
	// one and without repeats.
	SourceIDs []int64
}

// StoreDelivered stores one message that a mail server delivered, in the same
// capture order as Import. It skips the mail header check, because the sender
// deletes its copy once the delivery is confirmed, and refuses only an empty
// body and one over the size limit. Every source gets its entry, its count,
// and its last delivery time in the commit that stores the message. A source
// gets at most one entry per message, so a repeated delivery moves only the
// time.
//
// A failure is logged with its category and cause, and records no failure
// event, because intake reports it. A restored original still records its
// event.
func (a *Archive) StoreDelivered(ctx context.Context, body io.Reader, meta DeliveredMeta) (Result, error) {
	head, err := io.ReadAll(io.LimitReader(body, headSize))
	if err != nil {
		return Dropped{}, nil
	}
	if len(head) == 0 {
		return Refused{Reason: EmptyFile}, nil
	}
	return a.capture(context.WithoutCancel(ctx), head, body, a.delivering(meta))
}

func (a *Archive) delivering(meta DeliveredMeta) captureKind {
	return captureKind{
		record: func(ctx context.Context, tx *sql.Tx, messageID, observedAt int64) error {
			for _, sourceID := range meta.SourceIDs {
				if err := recordDelivery(ctx, tx, messageID, observedAt, sourceID, meta.EnvelopeSender); err != nil {
					return err
				}
			}
			return nil
		},
		fail: func(category opstatus.Category, _ string, cause error) Failed {
			a.logger.Error("delivery not stored", "category", category.String(), "error", cause.Error())
			return Failed{Category: category}
		},
	}
}

func recordDelivery(ctx context.Context, tx *sql.Tx, messageID, observedAt, sourceID int64, sender *string) error {
	inserted, err := tx.ExecContext(ctx,
		`INSERT INTO source_observation (message_id, source_type, observed_at, smtp_source_id, envelope_sender)
		 VALUES (?, 'smtp_delivery', ?, ?, ?)
		 ON CONFLICT (smtp_source_id, message_id) WHERE smtp_source_id IS NOT NULL DO NOTHING`,
		messageID, observedAt, sourceID, nullable(sender))
	if err != nil {
		return err
	}
	added, err := inserted.RowsAffected()
	if err != nil {
		return err
	}
	if added == 1 {
		// LastInsertId is only this row's when the insert added it.
		observationID, err := inserted.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE message SET latest_observation_id = ? WHERE id = ?", observationID, messageID); err != nil {
			return err
		}
	}
	// The time follows the clock, also back. Keeping a later one from a clock
	// that was ahead would hide a silence until the real time reaches it.
	_, err = tx.ExecContext(ctx,
		`INSERT INTO smtp_source_delivery (smtp_source_id, messages, last_delivery_at) VALUES (?, ?, ?)
		 ON CONFLICT (smtp_source_id) DO UPDATE SET messages = messages + excluded.messages,
		  last_delivery_at = excluded.last_delivery_at`,
		sourceID, added, observedAt)
	return err
}

// Deliveries is what an SMTP source has delivered so far.
type Deliveries struct {
	// Messages counts the distinct messages with an entry from the source.
	Messages int
	// LastAt is the latest confirmed delivery, or nil before the first.
	LastAt *time.Time
}

// DeliveryCounts returns what each SMTP source has delivered. Every ID asked
// for is in the map.
func (a *Archive) DeliveryCounts(ctx context.Context, sourceIDs []int64) (map[int64]Deliveries, error) {
	counts := make(map[int64]Deliveries, len(sourceIDs))
	if len(sourceIDs) == 0 {
		return counts, nil
	}
	args := make([]any, len(sourceIDs))
	for i, id := range sourceIDs {
		counts[id] = Deliveries{}
		args[i] = id
	}
	rows, err := a.db.Reader.QueryContext(ctx,
		"SELECT smtp_source_id, messages, last_delivery_at FROM smtp_source_delivery WHERE smtp_source_id IN (?"+
			strings.Repeat(", ?", len(sourceIDs)-1)+")", args...)
	if err != nil {
		return nil, fmt.Errorf("read delivery counts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, lastAt int64
		var messages int
		if err := rows.Scan(&id, &messages, &lastAt); err != nil {
			return nil, fmt.Errorf("read delivery counts: %w", err)
		}
		at := time.UnixMilli(lastAt).UTC()
		counts[id] = Deliveries{Messages: messages, LastAt: &at}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read delivery counts: %w", err)
	}
	return counts, nil
}
