package accesslog

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// The functions here add a record inside the transaction of what they record,
// so neither is saved without the other. They add nothing while recording is
// off, which is how the account commands learn whether to record.

// AddSignIn records that the account's owner signed in, by action.
func AddSignIn(ctx context.Context, tx *sql.Tx, at time.Time, accountID int64, action Action) error {
	return add(ctx, tx, at, Person, accountID, action, 0)
}

// AddSetup records that someone created the archive's first account for
// themselves.
func AddSetup(ctx context.Context, tx *sql.Tx, at time.Time, accountID int64) error {
	return add(ctx, tx, at, Person, accountID, AccountCreate, accountID)
}

// AddAccountCommand records what an account command did to an account.
func AddAccountCommand(ctx context.Context, tx *sql.Tx, at time.Time, action Action, accountID int64) error {
	return add(ctx, tx, at, Host, 0, action, accountID)
}

// AddBlock records that wrong passwords blocked the account. accountID is 0
// for an address without an account, which runs the same statement and leaves
// no record.
func AddBlock(ctx context.Context, tx *sql.Tx, at time.Time, accountID int64) error {
	return add(ctx, tx, at, Server, 0, accountBlocked, accountID)
}

// add writes 0 as NULL. Only a sign-in is about no account.
func add(ctx context.Context, tx *sql.Tx, at time.Time, actor Actor, accountID int64, action Action, aboutAccountID int64) error {
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO access_record (recorded_at, actor, account_id, action, outcome, about_account_id)
		 SELECT ?1, ?2, NULLIF(?3, 0), ?4, ?5, NULLIF(?6, 0) FROM access_log_state
		 WHERE recording = 1 AND (?3 <> 0 OR ?6 <> 0)`,
		at.UnixMilli(), string(actor), accountID, action.name, string(Done), aboutAccountID); err != nil {
		return fmt.Errorf("record %s: %w", action.name, err)
	}
	return nil
}
