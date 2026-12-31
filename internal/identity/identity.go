// Package identity owns accounts, passwords, and sessions, and the account,
// account_link, session, sign_in_failure, and sign_in_block tables. The web
// server and the command line both call it, so they share one set of rules.
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/maltehedderich/mailarkiv/internal/accesslog"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

const (
	// minPasswordLength is counted in Unicode code points.
	minPasswordLength = 12

	// MaxAddressBytes bounds both the submitted address and its lowercase form.
	MaxAddressBytes = 1024
	// MaxPasswordBytes bounds the UTF-8 password, before JSON escaping.
	MaxPasswordBytes = 4096

	// sessionLifetime runs from sign-in and is never extended.
	sessionLifetime = 12 * time.Hour

	tokenLength = 32
)

var (
	ErrInvalidAddress   = errors.New("that email address isn't valid")
	ErrAddressTooLong   = errors.New("email addresses must be at most 1024 bytes")
	ErrPasswordTooShort = errors.New("passwords must have at least 12 characters")
	ErrPasswordTooLong  = errors.New("passwords must be at most 4096 bytes")
	ErrPasswordEncoding = errors.New("passwords must contain valid UTF-8 text")
	ErrAccountExists    = errors.New("an account with that email address already exists")

	// ErrInvalidCredentials is the one answer to a wrong password, an unknown
	// address, a malformed address, and an account that is disabled or has no
	// password, so a caller can't tell which.
	ErrInvalidCredentials = errors.New("that email address and password don't match")

	// ErrSignInBlocked means the address had 10 failed sign-ins within 15
	// minutes, and the block hasn't ended.
	ErrSignInBlocked = errors.New("too many failed sign-ins for this address")

	// ErrSignInUnavailable means both password slots are occupied. Sign-in
	// never queues credentials while it waits for expensive work.
	ErrSignInUnavailable = errors.New("sign-in is busy; try again")

	// ErrNoAccount means no account has the address.
	ErrNoAccount = errors.New("no account has that email address")

	// ErrNoSession means the token names no unexpired session.
	ErrNoSession = errors.New("no valid session")
)

// Account is a signed-in administrator.
type Account struct {
	ID int64
	// Email is the stored, lowercase form.
	Email string
}

// SessionKey is the SHA-256 of a session's token, which is the session
// table's key. It names a session without the token.
type SessionKey [sha256.Size]byte

// Session is an unexpired session.
type Session struct {
	Account Account
	Key     SessionKey
	// ExpiresIn is the time left at lookup. It is always positive.
	ExpiresIn time.Duration
}

// Identity is safe for concurrent use.
type Identity struct {
	db        *sqlitedb.DB
	now       func() time.Time
	passwords *passwords
	// setup is nil while setup isn't allowed.
	setup *setupRules
}

// New returns the module over an open catalog. now is the clock, which tests
// replace.
func New(db *sqlitedb.DB, now func() time.Time) *Identity {
	return &Identity{db: db, now: now, passwords: newPasswords()}
}

// ParseAddress applies the address rule: exactly one @, text on both sides,
// and no whitespace. It returns the stored form, which is strings.ToLower of
// the address given, and the only form ever stored.
func ParseAddress(address string) (string, error) {
	if len(address) > MaxAddressBytes {
		return "", ErrAddressTooLong
	}
	local, domain, found := strings.Cut(address, "@")
	if !found || local == "" || domain == "" || strings.Contains(domain, "@") ||
		strings.ContainsFunc(address, unicode.IsSpace) || !utf8.ValidString(address) {
		return "", ErrInvalidAddress
	}
	email := strings.ToLower(address)
	if len(email) > MaxAddressBytes {
		return "", ErrAddressTooLong
	}
	return email, nil
}

// checkPassword enforces the minimum length in Unicode code points.
func checkPassword(password string) error {
	if len(password) > MaxPasswordBytes {
		return ErrPasswordTooLong
	}
	if !utf8.ValidString(password) {
		return ErrPasswordEncoding
	}
	if utf8.RuneCountInString(password) < minPasswordLength {
		return ErrPasswordTooShort
	}
	return nil
}

// CreateAccount adds an administrator. A second account for the same address,
// whatever its capital letters, is refused, and the existing one doesn't change.
func (id *Identity) CreateAccount(ctx context.Context, address, password string) error {
	email, err := ParseAddress(address)
	if err != nil {
		return err
	}
	if err := checkPassword(password); err != nil {
		return err
	}
	hash, err := id.passwords.hash(ctx, password)
	if err != nil {
		return err
	}
	return id.insertAccount(ctx, email, sql.NullString{String: hash, Valid: true})
}

// CreateAccountWithoutPassword adds an administrator who can sign in only
// through a provider until SetPassword gives them a password.
// Errors: as CreateAccount for the address.
func (id *Identity) CreateAccountWithoutPassword(ctx context.Context, address string) error {
	email, err := ParseAddress(address)
	if err != nil {
		return err
	}
	return id.insertAccount(ctx, email, sql.NullString{})
}

// SeedTestAccount adds an administrator with a minimal-cost Argon2id hash so
// tests outside identity can sign in without waiting on full hashing or
// writing to the account table directly. archtest forbids calling it from
// production code.
func (id *Identity) SeedTestAccount(ctx context.Context, address, password string) error {
	email, err := ParseAddress(address)
	if err != nil {
		return err
	}
	return id.insertAccount(ctx, email, sql.NullString{String: lowCostHash(password), Valid: true})
}

// insertAccount stores hash as NULL for an account without a password.
func (id *Identity) insertAccount(ctx context.Context, email string, hash sql.NullString) error {
	now := id.now()
	return sqlitedb.InTx(ctx, id.db.Writer, func(tx *sql.Tx) error {
		var accountID int64
		err := tx.QueryRowContext(ctx,
			`INSERT INTO account (email, password_hash, created_at) VALUES (?, ?, ?)
			 ON CONFLICT (email) DO NOTHING RETURNING id`,
			email, hash, now.UnixMilli()).Scan(&accountID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAccountExists
		}
		if err != nil {
			return fmt.Errorf("store the account: %w", err)
		}
		return accesslog.AddAccountCommand(ctx, tx, now, accesslog.AccountCreate, accountID)
	})
}

// Addresses returns the address of each account ID that exists, in one query.
func (id *Identity) Addresses(ctx context.Context, accountIDs []int64) (map[int64]string, error) {
	addresses := make(map[int64]string, len(accountIDs))
	if len(accountIDs) == 0 {
		return addresses, nil
	}
	args := make([]any, len(accountIDs))
	for i, accountID := range accountIDs {
		args[i] = accountID
	}
	rows, err := id.db.Reader.QueryContext(ctx,
		"SELECT id, email FROM account WHERE id IN (?"+strings.Repeat(", ?", len(accountIDs)-1)+")", args...)
	if err != nil {
		return nil, fmt.Errorf("read addresses: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var accountID int64
		var email string
		if err := rows.Scan(&accountID, &email); err != nil {
			return nil, fmt.Errorf("read addresses: %w", err)
		}
		addresses[accountID] = email
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read addresses: %w", err)
	}
	return addresses, nil
}

// SignIn checks the password and starts a session. It returns the session
// token, which only the caller's cookie holds. Within the credential size and
// encoding limits, every address takes the same steps.
func (id *Identity) SignIn(ctx context.Context, address, password string) (string, error) {
	// No supported account has credentials outside these byte/encoding bounds.
	// Reject them before allocating the lowercase address or hashing a password.
	if len(address) > MaxAddressBytes || len(password) > MaxPasswordBytes || !utf8.ValidString(password) {
		return "", ErrInvalidCredentials
	}
	email := strings.ToLower(address)
	if len(email) > MaxAddressBytes {
		return "", ErrInvalidCredentials
	}
	key := addressKey(email)

	// Refuse excess work before any catalog access. Keep the slot until a
	// failure is stored, so at most maxConcurrentHashes guesses are checked
	// after the ninth failure. A blocked attempt neither counts nor extends
	// the block.
	if err := id.passwords.admit(ctx); err != nil {
		return "", err
	}
	defer id.passwords.release()
	if err := id.refuseBlocked(ctx, key); err != nil {
		return "", err
	}

	var accountID int64
	var hash sql.NullString
	var disabled bool
	err := id.db.Reader.QueryRowContext(ctx,
		"SELECT id, password_hash, disabled FROM account WHERE email = ?", email).Scan(&accountID, &hash, &disabled)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("read the account: %w", err)
	}

	// An unknown address and an account without a password still pay for a full
	// check against dummyHash, and a disabled account for one of its own hash.
	stored := dummyHash
	if hash.Valid {
		stored = hash.String
	}
	match, err := id.passwords.verify(stored, password)
	if err != nil {
		return "", err
	}
	if !hash.Valid || !match || disabled {
		if err := id.recordFailure(ctx, key, email); err != nil {
			return "", err
		}
		return "", ErrInvalidCredentials
	}
	return id.startSession(ctx, accountID, stored, key)
}

// startSession starts a session for a sign-in with a password, and deletes the
// address's failed sign-ins.
//
// checkedHash is the hash the sign-in read. If the account's password changed
// or the account was disabled since, the session isn't stored and the answer is
// ErrInvalidCredentials, because both end every session.
func (id *Identity) startSession(ctx context.Context, accountID int64, checkedHash string, key []byte) (string, error) {
	var token string
	err := sqlitedb.InTx(ctx, id.db.Writer, func(tx *sql.Tx) error {
		var current int
		err := tx.QueryRowContext(ctx,
			"SELECT 1 FROM account WHERE id = ? AND password_hash = ?", accountID, checkedHash).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInvalidCredentials
		}
		if err != nil {
			return fmt.Errorf("read the password again: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sign_in_failure WHERE address_key = ?", key); err != nil {
			return fmt.Errorf("delete the address's failures: %w", err)
		}
		token, err = id.storeSession(ctx, tx, accountID, accesslog.SignInPassword)
		if errors.Is(err, ErrDisabled) {
			return ErrInvalidCredentials
		}
		return err
	})
	if err != nil {
		return "", fmt.Errorf("start a session: %w", err)
	}
	return token, nil
}

// storeSession adds a session for the account inside the caller's transaction,
// and returns its token. Every way to sign in ends here, so all sessions follow
// the same rules. A disabled account gets none, and the answer is ErrDisabled.
//
// Only the token's SHA-256 reaches the catalog. Expired sessions go in the same
// transaction, so the table can't grow without limit. how is what the access
// log records.
func (id *Identity) storeSession(ctx context.Context, tx *sql.Tx, accountID int64, how accesslog.Action) (string, error) {
	random := make([]byte, tokenLength)
	// crypto/rand.Read never returns an error. It crashes the program instead.
	_, _ = rand.Read(random)
	token := base64.RawURLEncoding.EncodeToString(random)
	tokenHash := sha256.Sum256([]byte(token))
	now := id.now()

	if _, err := tx.ExecContext(ctx, "DELETE FROM session WHERE expires_at <= ?", now.UnixMilli()); err != nil {
		return "", fmt.Errorf("delete expired sessions: %w", err)
	}
	result, err := tx.ExecContext(ctx,
		`INSERT INTO session (token_hash, account_id, created_at, expires_at)
		 SELECT ?, id, ?, ? FROM account WHERE id = ? AND disabled = 0`,
		tokenHash[:], now.UnixMilli(), now.Add(sessionLifetime).UnixMilli(), accountID)
	if err != nil {
		return "", fmt.Errorf("store the session: %w", err)
	}
	added, err := result.RowsAffected()
	if err != nil {
		return "", fmt.Errorf("store the session: %w", err)
	}
	if added == 0 {
		return "", ErrDisabled
	}
	if err := accesslog.AddSignIn(ctx, tx, now, accountID, how); err != nil {
		return "", err
	}
	return token, nil
}

// LookupSession returns the session a token names. A missing, unknown, or
// expired token gives ErrNoSession. Any other error means the catalog failed,
// and the session may still be valid.
func (id *Identity) LookupSession(ctx context.Context, token string) (Session, error) {
	tokenHash := sha256.Sum256([]byte(token))
	now := id.now()
	var session Session
	var expiresAt int64
	err := id.db.Reader.QueryRowContext(ctx,
		`SELECT account.id, account.email, session.expires_at
		 FROM session JOIN account ON account.id = session.account_id
		 WHERE session.token_hash = ? AND session.expires_at > ?`,
		tokenHash[:], now.UnixMilli()).Scan(&session.Account.ID, &session.Account.Email, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNoSession
	}
	if err != nil {
		return Session{}, fmt.Errorf("read the session: %w", err)
	}
	session.Key = tokenHash
	session.ExpiresIn = time.UnixMilli(expiresAt).Sub(now)
	return session, nil
}

// ClearEphemeral deletes every session and every sign-in failure and block in
// tx, and keeps the accounts. A backup's copy of the catalog runs it, so a
// restore lets no one in on an old session and keeps no one out.
func ClearEphemeral(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{"DELETE FROM session", "DELETE FROM sign_in_failure", "DELETE FROM sign_in_block"} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("%s: %w", statement, err)
		}
	}
	return nil
}
