package identity

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

var (
	// ErrSetupClosed means that the first account can't be created without
	// signing in: there is one already, there is mail, or setup was never
	// allowed.
	ErrSetupClosed = errors.New("setup is closed")

	// ErrSetupCode means setup needs a code, and the one given isn't it.
	ErrSetupCode = errors.New("that setup code isn't right")

	// ErrSetupBlocked means setup had 10 wrong codes within 15 minutes, and
	// the block hasn't ended.
	ErrSetupBlocked = errors.New("too many wrong setup codes")

	errEmptySetupCode = errors.New("the setup code is empty")
)

// SetupState says whether someone without a session can create the first
// account. Its values are the ones the API uses.
type SetupState string

const (
	SetupClosed    SetupState = "closed"
	SetupOpen      SetupState = "open"
	SetupNeedsCode SetupState = "code_required"
)

// setupKey counts wrong setup codes in the sign-in limit's tables. Addresses
// have 32-byte keys there, so nobody can block setup through sign-in.
var setupKey = []byte("setup-code")

// setupRules is what AllowSetup was given.
type setupRules struct {
	hasMail func(context.Context) (bool, error)
	// codeHash is nil when setup needs no code.
	codeHash []byte
}

// AllowSetup lets someone without a session create the first account, while
// the archive has no account and hasMail reports no mail. Without this call,
// setup is closed. Call it before the server listens.
//
// code is nil when setup needs none, and whoever comes first then gets the
// archive. White space around a code doesn't count, and a code of nothing else
// is an error, because it would leave setup open to everyone.
func (id *Identity) AllowSetup(code *string, hasMail func(context.Context) (bool, error)) error {
	rules := &setupRules{hasMail: hasMail}
	if code != nil {
		if strings.TrimSpace(*code) == "" {
			return errEmptySetupCode
		}
		rules.codeHash = hashSetupCode(*code)
	}
	id.setup = rules
	return nil
}

// hashSetupCode gives codes of any length one length to compare.
func hashSetupCode(code string) []byte {
	sum := sha256.Sum256([]byte(strings.TrimSpace(code)))
	return sum[:]
}

// SetupState reports whether SetUp would go ahead.
func (id *Identity) SetupState(ctx context.Context) (SetupState, error) {
	if id.setup == nil {
		return SetupClosed, nil
	}
	var hasAccount bool
	if err := id.db.Reader.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM account)").Scan(&hasAccount); err != nil {
		return "", fmt.Errorf("look for an account: %w", err)
	}
	if hasAccount {
		return SetupClosed, nil
	}
	hasMail, err := id.setup.hasMail(ctx)
	if err != nil {
		return "", fmt.Errorf("look for mail: %w", err)
	}
	switch {
	case hasMail:
		return SetupClosed, nil
	case id.setup.codeHash != nil:
		return SetupNeedsCode, nil
	default:
		return SetupOpen, nil
	}
}

// SetUp creates the archive's first account and starts a session for it. code
// counts only when setup needs one. Of several calls at once, one succeeds.
//
// Errors: ErrSetupClosed, ErrSetupBlocked, ErrSetupCode, ErrSignInUnavailable,
// and those of CreateAccount for the address and the password, both in one
// error when both are refused.
func (id *Identity) SetUp(ctx context.Context, code, address, password string) (token string, err error) {
	state, err := id.SetupState(ctx)
	if err != nil {
		return "", err
	}
	if state == SetupClosed {
		return "", ErrSetupClosed
	}
	// As for sign-in: anyone can call this, so excess work is refused and
	// never queued, and the slot is kept until a wrong code is counted.
	if err := id.passwords.admit(ctx); err != nil {
		return "", err
	}
	defer id.passwords.release()
	if state == SetupNeedsCode {
		if err := id.checkSetupCode(ctx, code); err != nil {
			return "", err
		}
	}

	email, addressErr := ParseAddress(address)
	if err := errors.Join(addressErr, checkPassword(password)); err != nil {
		return "", err
	}
	hash := newHash(password)
	now := id.now()
	err = sqlitedb.InTx(ctx, id.db.Writer, func(tx *sql.Tx) error {
		var accountID int64
		// Another setup or an account command may have come first.
		err := tx.QueryRowContext(ctx,
			`INSERT INTO account (email, password_hash, created_at)
			 SELECT ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM account)
			 RETURNING id`, email, hash, now.UnixMilli()).Scan(&accountID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSetupClosed
		}
		if err != nil {
			return fmt.Errorf("store the first account: %w", err)
		}
		if err := accesslog.AddSetup(ctx, tx, now, accountID); err != nil {
			return err
		}
		token, err = id.storeSession(ctx, tx, accountID, accesslog.SignInPassword)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("set up the archive: %w", err)
	}
	return token, nil
}

// checkSetupCode counts a wrong code. All callers share one count, so a block
// stops everyone.
func (id *Identity) checkSetupCode(ctx context.Context, code string) error {
	err := id.refuseBlocked(ctx, setupKey)
	if errors.Is(err, ErrSignInBlocked) {
		return ErrSetupBlocked
	}
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(hashSetupCode(code), id.setup.codeHash) == 1 {
		return nil
	}
	if err := id.recordFailure(ctx, setupKey, ""); err != nil {
		return err
	}
	return ErrSetupCode
}
