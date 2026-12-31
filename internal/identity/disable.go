package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

var (
	// ErrDisabled means the operator disabled the account. A password sign-in
	// gives ErrInvalidCredentials instead, so a guesser doesn't learn it.
	ErrDisabled = errors.New("that account is disabled")

	// ErrNotDisabled means Enable had nothing to undo.
	ErrNotDisabled = errors.New("that account isn't disabled")
)

// Disable ends the account's sessions and refuses every sign-in to it.
// Error: ErrNoAccount.
func (id *Identity) Disable(ctx context.Context, address string) error {
	email, err := ParseAddress(address)
	if err != nil {
		return err
	}
	return sqlitedb.InTx(ctx, id.db.Writer, func(tx *sql.Tx) error {
		var accountID int64
		err := tx.QueryRowContext(ctx,
			"UPDATE account SET disabled = 1 WHERE email = ? RETURNING id", email).Scan(&accountID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoAccount
		}
		if err != nil {
			return fmt.Errorf("disable the account: %w", err)
		}
		if err := endSessions(ctx, tx, accountID); err != nil {
			return err
		}
		return accesslog.AddAccountCommand(ctx, tx, id.now(), accesslog.AccountDisable, accountID)
	})
}

// Enable undoes Disable and clears the account's link, so the next provider
// sign-in is matched by address again. That lets in someone the provider removed
// and added again under a new user ID. It also lifts the address's sign-in block
// and failures, because the person may have tried their password in the meantime.
// Errors: ErrNoAccount, ErrNotDisabled.
func (id *Identity) Enable(ctx context.Context, address string) error {
	email, err := ParseAddress(address)
	if err != nil {
		return err
	}
	return sqlitedb.InTx(ctx, id.db.Writer, func(tx *sql.Tx) error {
		var accountID int64
		var disabled bool
		err := tx.QueryRowContext(ctx,
			"SELECT id, disabled FROM account WHERE email = ?", email).Scan(&accountID, &disabled)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoAccount
		}
		if err != nil {
			return fmt.Errorf("read the account: %w", err)
		}
		if !disabled {
			return ErrNotDisabled
		}
		if _, err := tx.ExecContext(ctx, "UPDATE account SET disabled = 0 WHERE id = ?", accountID); err != nil {
			return fmt.Errorf("enable the account: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM account_link WHERE account_id = ?", accountID); err != nil {
			return fmt.Errorf("clear the link: %w", err)
		}
		if err := clearLimit(ctx, tx, addressKey(email)); err != nil {
			return err
		}
		return accesslog.AddAccountCommand(ctx, tx, id.now(), accesslog.AccountEnable, accountID)
	})
}
