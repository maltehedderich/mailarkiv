package collect

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// Edit changes a source's name, port, security, password, folders, and
// journal mailbox setting together. A new port, security, or password signs
// in with the new values first, within the check limit, and nothing changes
// if that fails. Host and user name can't change, nor can any sign-in detail of
// a source that signs in with OAuth. It returns an
// *InvalidFieldsError, ErrNotFound, ErrNoKey, or a *CheckFailedError. It
// returns the source as its page shows it.
//
// A saved password clears a rejected sign-in and the unreadable mark. It,
// and an added folder, sync at once unless the source is paused. A sync
// that is running goes on with the old values, and the next one starts when
// it ends. The journal mailbox setting needs no sync: the source's messages
// are read again from their stored originals.
func (c *Collector) Edit(ctx context.Context, id int64, in EditInput) (SourceDetail, error) {
	change, err := parseEdit(in)
	if err != nil {
		return SourceDetail{}, err
	}
	stored, err := c.loadStored(ctx, id)
	if err != nil {
		return SourceDetail{}, err
	}
	if err := refuseChange(stored.box, change.change); err != nil {
		return SourceDetail{}, err
	}
	box := stored.box
	if signsIn(stored.box, change.change) {
		if box, err = c.mailboxFor(stored, change.change); err != nil {
			return SourceDetail{}, err
		}
		check, cancel := context.WithTimeout(ctx, c.cfg.check)
		session, err := c.signIn(check, box)
		if err == nil {
			_ = session.logout()
		}
		// Canceling closes the connection, so it waits for the logout.
		cancel()
		if err != nil {
			return SourceDetail{}, checkFailed(err)
		}
	}

	c.manage.Lock()
	defer c.manage.Unlock()
	var row adminRow
	var added bool
	err = sqlitedb.InTx(ctx, c.deps.DB.Writer, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `
SELECT paused_at IS NOT NULL, sign_in_rejected_at IS NOT NULL, failed_attempts
FROM imap_source WHERE id = ? AND removed_at IS NULL`, id).Scan(&row.paused, &row.rejected, &row.failedAttempts)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		// A nil interface binds as NULL, which keeps the stored password.
		var sealed any
		if change.change.password != nil {
			sealed = c.seal(box)
			row.rejected = false
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE imap_source SET name = COALESCE(?, name), port = ?, security = ?,
       sealed_password = COALESCE(?, sealed_password),
       sign_in_rejected_at = CASE WHEN ? IS NULL THEN sign_in_rejected_at END
WHERE id = ?`, change.name, box.port, box.security.String(), sealed, sealed, id); err != nil {
			return err
		}
		if change.folders != nil {
			if added, err = setFolders(ctx, tx, id, change.folders); err != nil {
				return err
			}
		}
		if change.journal != nil {
			return c.deps.Archive.SetIMAPJournalSource(ctx, tx, id, *change.journal)
		}
		return nil
	})
	if errors.Is(err, ErrNotFound) {
		return SourceDetail{}, err
	}
	if err != nil {
		return SourceDetail{}, fmt.Errorf("edit source %d: %w", id, err)
	}

	saved := change.change.password != nil
	if saved {
		c.clearUnreadable(id)
	}
	if saved || added {
		defer c.syncChanged(id, row)()
	}
	return c.Detail(ctx, id)
}

// syncChanged syncs a source at once after a change to it, unless it is
// paused or needs an administrator. It returns the function that starts the
// sync, for a caller that answers with the source, as with startRunner.
func (c *Collector) syncChanged(id int64, row adminRow) (start func()) {
	if row.paused {
		return func() {}
	}
	c.mu.Lock()
	if r, running := c.runners[id]; running {
		defer c.mu.Unlock()
		return c.requestSync(r)
	}
	_, unreadable := c.unreadable[id]
	c.mu.Unlock()
	if row.rejected || unreadable {
		return func() {}
	}
	return c.startRunner(id, row.failedAttempts)
}

// signsIn reports whether change needs a sign-in: a password, or a port or
// security other than the stored one.
func signsIn(stored mailbox, change mailboxChange) bool {
	return change.password != nil ||
		change.port != nil && *change.port != stored.port ||
		change.security != nil && *change.security != stored.security
}
