package identity

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// SignOut ends the token's session by deleting its row. A token with no row
// is already signed out, so it isn't an error. The session ends even if the
// client has left, because closing the tab right after signing out must not
// leave it open.
func (id *Identity) SignOut(ctx context.Context, token string) error {
	ctx = context.WithoutCancel(ctx)
	tokenHash := sha256.Sum256([]byte(token))
	if _, err := id.db.Writer.ExecContext(ctx, "DELETE FROM session WHERE token_hash = ?", tokenHash[:]); err != nil {
		return fmt.Errorf("delete the session: %w", err)
	}
	return nil
}

// SetPassword replaces an account's password. In the same transaction it ends
// all of that account's sessions and lifts the address's sign-in block and
// failures. A disabled account stays disabled, and disabled then reports true.
func (id *Identity) SetPassword(ctx context.Context, address, password string) (disabled bool, err error) {
	email, err := ParseAddress(address)
	if err != nil {
		return false, err
	}
	if err := checkPassword(password); err != nil {
		return false, err
	}
	// Hashed before the transaction, so the writer isn't held for it.
	hash, err := id.passwords.hash(ctx, password)
	if err != nil {
		return false, err
	}

	err = sqlitedb.InTx(ctx, id.db.Writer, func(tx *sql.Tx) error {
		var accountID int64
		err := tx.QueryRowContext(ctx,
			"UPDATE account SET password_hash = ? WHERE email = ? RETURNING id, disabled", hash, email).Scan(&accountID, &disabled)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoAccount
		}
		if err != nil {
			return fmt.Errorf("store the password: %w", err)
		}
		if err := endSessions(ctx, tx, accountID); err != nil {
			return err
		}
		if err := clearLimit(ctx, tx, addressKey(email)); err != nil {
			return err
		}
		return accesslog.AddAccountCommand(ctx, tx, id.now(), accesslog.AccountSetPassword, accountID)
	})
	if err != nil {
		return false, err
	}
	return disabled, nil
}

// endSessions deletes every session of the account, inside the caller's
// transaction.
func endSessions(ctx context.Context, tx *sql.Tx, accountID int64) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM session WHERE account_id = ?", accountID); err != nil {
		return fmt.Errorf("delete the account's sessions: %w", err)
	}
	return nil
}

// SessionActive reports whether the key's session still exists and hasn't
// expired. Sign-out, a new password, disabling the account, and expiry end it,
// as they end LookupSession's answer. An error means the catalog failed.
func (id *Identity) SessionActive(ctx context.Context, key SessionKey) (bool, error) {
	var found int
	err := id.db.Reader.QueryRowContext(ctx,
		"SELECT 1 FROM session WHERE token_hash = ? AND expires_at > ?", key[:], id.now().UnixMilli()).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the session: %w", err)
	}
	return true, nil
}
