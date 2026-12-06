package identity

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// SignOut ends the token's session by deleting its row. A token with no row
// is already signed out, so it isn't an error.
func (id *Identity) SignOut(ctx context.Context, token string) error {
	tokenHash := sha256.Sum256([]byte(token))
	if _, err := id.db.Writer.ExecContext(ctx, "DELETE FROM session WHERE token_hash = ?", tokenHash[:]); err != nil {
		return fmt.Errorf("delete the session: %w", err)
	}
	return nil
}

// SetPassword replaces an account's password. In the same transaction it ends
// all of that account's sessions and lifts the address's sign-in block and
// failures.
func (id *Identity) SetPassword(ctx context.Context, address, password string) error {
	email, err := ParseAddress(address)
	if err != nil {
		return err
	}
	if err := checkPassword(password); err != nil {
		return err
	}
	// Hashed before the transaction, so the writer isn't held for it.
	hash, err := id.passwords.hash(ctx, password)
	if err != nil {
		return err
	}

	return sqlitedb.InTx(ctx, id.db.Writer, func(tx *sql.Tx) error {
		var accountID int64
		err := tx.QueryRowContext(ctx,
			"UPDATE account SET password_hash = ? WHERE email = ? RETURNING id", hash, email).Scan(&accountID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoAccount
		}
		if err != nil {
			return fmt.Errorf("store the password: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM session WHERE account_id = ?", accountID); err != nil {
			return fmt.Errorf("delete the account's sessions: %w", err)
		}
		return clearLimit(ctx, tx, addressKey(email))
	})
}

// SessionActive reports whether the key's session still exists and hasn't
// expired. Sign-out, a new password, and expiry end it, as they end
// LookupSession's answer. An error means the catalog failed.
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
