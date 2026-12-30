package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// maxSubjectBytes is the longest user ID OpenID Connect allows a provider.
const maxSubjectBytes = 255

var (
	// ErrNotLinked means no account is linked to that provider identity.
	ErrNotLinked = errors.New("no account is linked to that identity")

	// ErrLinkedElsewhere means the account is linked to another identity at the
	// same provider, such as after the address went to someone new there.
	ErrLinkedElsewhere = errors.New("that account is linked to another identity")
)

// ProviderIdentity is a person as an identity provider knows them.
type ProviderIdentity struct {
	Issuer string
	// Subject is the provider's permanent ID for the person: 1 to 255 bytes,
	// compared exactly.
	Subject string
}

// check refuses an identity that can't name one person. Everyone whose provider
// sent no user ID would otherwise share one link.
func (who ProviderIdentity) check() error {
	if who.Issuer == "" || who.Subject == "" || len(who.Subject) > maxSubjectBytes {
		return errors.New("a provider identity needs an issuer and a user ID of 1 to 255 bytes")
	}
	return nil
}

// SignInLinked starts a session for the account linked to who.
// Errors: ErrNotLinked, ErrDisabled.
func (id *Identity) SignInLinked(ctx context.Context, who ProviderIdentity) (token string, err error) {
	if err := who.check(); err != nil {
		return "", err
	}
	err = sqlitedb.InTx(ctx, id.db.Writer, func(tx *sql.Tx) error {
		token, err = id.signInLinked(ctx, tx, who)
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// LinkAndSignIn links who to the account with this address and starts a
// session. The caller has confirmed that the address belongs to who. It never
// creates an account. A block on password sign-ins doesn't stop it, and it
// leaves the address's failures as they are, or each provider sign-in would
// give someone guessing the password ten new tries.
// Errors: ErrNoAccount, ErrDisabled, ErrLinkedElsewhere.
func (id *Identity) LinkAndSignIn(ctx context.Context, who ProviderIdentity, address string) (token string, err error) {
	if err := who.check(); err != nil {
		return "", err
	}
	err = sqlitedb.InTx(ctx, id.db.Writer, func(tx *sql.Tx) error {
		// Another tab may have made the link since the caller looked.
		token, err = id.signInLinked(ctx, tx, who)
		if !errors.Is(err, ErrNotLinked) {
			return err
		}
		accountID, err := linkableAccount(ctx, tx, who, address)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO account_link (account_id, issuer, subject) VALUES (?, ?, ?)
			 ON CONFLICT (account_id) DO UPDATE SET issuer = excluded.issuer, subject = excluded.subject`,
			accountID, who.Issuer, who.Subject); err != nil {
			return fmt.Errorf("store the link: %w", err)
		}
		token, err = id.storeSession(ctx, tx, accountID, accesslog.SignInProvider)
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

func (id *Identity) signInLinked(ctx context.Context, tx *sql.Tx, who ProviderIdentity) (string, error) {
	var accountID int64
	err := tx.QueryRowContext(ctx,
		"SELECT account_id FROM account_link WHERE issuer = ? AND subject = ?", who.Issuer, who.Subject).Scan(&accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotLinked
	}
	if err != nil {
		return "", fmt.Errorf("read the link: %w", err)
	}
	return id.storeSession(ctx, tx, accountID, accesslog.SignInProvider)
}

// linkableAccount returns the account with this address if who, whom no account
// is linked to, may be linked to it. A link from another issuer doesn't count:
// the operator has connected another provider since.
func linkableAccount(ctx context.Context, tx *sql.Tx, who ProviderIdentity, address string) (int64, error) {
	email, err := ParseAddress(address)
	if err != nil || isLookAlike(address) {
		return 0, ErrNoAccount
	}
	var accountID int64
	var disabled bool
	var issuer sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT account.id, account.disabled, account_link.issuer
		 FROM account LEFT JOIN account_link ON account_link.account_id = account.id
		 WHERE account.email = ?`, email).Scan(&accountID, &disabled, &issuer)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoAccount
	}
	if err != nil {
		return 0, fmt.Errorf("read the account: %w", err)
	}
	if disabled {
		return 0, ErrDisabled
	}
	if issuer.Valid && issuer.String == who.Issuer {
		return 0, ErrLinkedElsewhere
	}
	return accountID, nil
}

// isLookAlike reports whether lowercasing the address turns a letter outside
// ASCII into an ASCII one. The Kelvin sign becomes k and İ becomes i, so such an
// address would otherwise open the account of whoever has the real one.
func isLookAlike(address string) bool {
	return strings.ContainsFunc(address, func(r rune) bool {
		return r > unicode.MaxASCII && unicode.ToLower(r) <= unicode.MaxASCII
	})
}
