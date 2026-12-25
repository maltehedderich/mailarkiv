package intake

import (
	"context"
	"database/sql"
	"fmt"
	"net/netip"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// EditInput is a change to a source. Nil keeps the stored value.
type EditInput struct {
	Name           *string
	Networks       *[]string
	JournalReports *bool
}

// Edit changes a source's name, networks, and journal report setting
// together. It returns an *InvalidFieldsError or ErrNotFound, and changes
// nothing then. Like ReplaceAddress and Remove, it also works while intake is
// off.
func (i *Intake) Edit(ctx context.Context, id int64, in EditInput) (SourceDetails, error) {
	var broken []string
	var name *string
	if in.Name != nil {
		parsed, ok := parseName(*in.Name)
		if !ok {
			broken = append(broken, "name")
		}
		name = &parsed
	}
	var networks []netip.Prefix
	if in.Networks != nil {
		var ok bool
		if networks, ok = parseNetworks(*in.Networks); !ok {
			broken = append(broken, "networks")
		}
	}
	if broken != nil {
		return SourceDetails{}, &InvalidFieldsError{Fields: broken}
	}

	err := i.change(ctx, func(tx *sql.Tx) error {
		if err := updateSource(ctx, tx,
			"UPDATE smtp_source SET name = COALESCE(?, name) WHERE id = ? AND removed_at IS NULL", name, id); err != nil {
			return err
		}
		if networks != nil {
			if err := deleteNetworks(ctx, tx, id); err != nil {
				return err
			}
			if err := insertNetworks(ctx, tx, id, networks); err != nil {
				return err
			}
		}
		if in.JournalReports != nil {
			return i.deps.Archive.SetSMTPJournalSource(ctx, tx, id, *in.JournalReports)
		}
		return nil
	})
	if err != nil {
		return SourceDetails{}, fmt.Errorf("edit SMTP source %d: %w", id, err)
	}
	return i.Source(ctx, id)
}

// ReplaceAddress gives a source a new address. The old one stops working at
// once, also for a message that is still arriving, and nothing keeps it. It
// returns ErrNotFound for a source that isn't active.
func (i *Intake) ReplaceAddress(ctx context.Context, id int64) (SourceDetails, error) {
	err := i.change(ctx, func(tx *sql.Tx) error {
		return updateSource(ctx, tx,
			"UPDATE smtp_source SET address_key = ? WHERE id = ? AND removed_at IS NULL", newAddress(), id)
	})
	if err != nil {
		return SourceDetails{}, fmt.Errorf("replace the address of SMTP source %d: %w", id, err)
	}
	return i.Source(ctx, id)
}

// Remove ends a source for good. Its address stops working at once. Its
// messages, their history, and its journal report setting stay, so what it
// delivered shows as before. It returns ErrNotFound for a source that isn't
// active.
func (i *Intake) Remove(ctx context.Context, id int64) error {
	err := i.change(ctx, func(tx *sql.Tx) error {
		if err := updateSource(ctx, tx,
			"UPDATE smtp_source SET removed_at = ?, address_key = NULL WHERE id = ? AND removed_at IS NULL",
			i.deps.Now().UnixMilli(), id); err != nil {
			return err
		}
		return deleteNetworks(ctx, tx, id)
	})
	if err != nil {
		return fmt.Errorf("remove SMTP source %d: %w", id, err)
	}
	return nil
}

// change saves a change to the sources, which decides on deliveries from then
// on. It waits for the messages that are being stored, and none is stored
// until it's done. The sources are read again before the commit, so nothing
// can fail between the commit and its effect.
func (i *Intake) change(ctx context.Context, save func(tx *sql.Tx) error) error {
	i.changes.Lock()
	defer i.changes.Unlock()
	var active []activeSource
	err := sqlitedb.InTx(ctx, i.deps.DB.Writer, func(tx *sql.Tx) error {
		if err := save(tx); err != nil {
			return err
		}
		var err error
		active, err = loadActive(ctx, tx)
		return err
	})
	if err != nil {
		return err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.active = active
	return nil
}

// updateSource runs an UPDATE of one active source, and returns ErrNotFound
// when there is none.
func updateSource(ctx context.Context, tx *sql.Tx, query string, args ...any) error {
	updated, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := updated.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func deleteNetworks(ctx context.Context, tx *sql.Tx, sourceID int64) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM smtp_source_network WHERE source_id = ?", sourceID)
	return err
}

func insertNetworks(ctx context.Context, tx *sql.Tx, sourceID int64, networks []netip.Prefix) error {
	for _, network := range networks {
		if _, err := tx.ExecContext(ctx, "INSERT INTO smtp_source_network (source_id, network) VALUES (?, ?)",
			sourceID, network.String()); err != nil {
			return err
		}
	}
	return nil
}
