package accesslog

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// addAll adds one record with each function that writes inside a transaction.
func (f *fixture) addAll(t *testing.T) {
	t.Helper()
	err := sqlitedb.InTx(t.Context(), f.db.Writer, func(tx *sql.Tx) error {
		for _, add := range []func(context.Context, *sql.Tx) error{
			func(ctx context.Context, tx *sql.Tx) error { return AddSetup(ctx, tx, start, 1) },
			func(ctx context.Context, tx *sql.Tx) error { return AddSignIn(ctx, tx, start, 1, SignInPassword) },
			func(ctx context.Context, tx *sql.Tx) error {
				return AddAccountCommand(ctx, tx, start, AccountDisable, 1)
			},
			func(ctx context.Context, tx *sql.Tx) error { return AddBlock(ctx, tx, start, 1) },
			// An address without an account.
			func(ctx context.Context, tx *sql.Tx) error { return AddBlock(ctx, tx, start, 0) },
		} {
			if err := add(t.Context(), tx); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRecordsInsideATransaction(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addAll(t)

	account := int64(1)
	want := []Entry{
		{Actor: Server, Action: "account_blocked", AboutAccountID: &account},
		{Actor: Host, Action: "account_disable", AboutAccountID: &account},
		{Actor: Person, AccountID: &account, Action: "sign_in_password"},
		{Actor: Person, AccountID: &account, Action: "account_create", AboutAccountID: &account},
	}
	got := f.entries(t)
	if len(got) != len(want) {
		t.Fatalf("%d entries, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if !got[i].At.Equal(start) || got[i].Outcome != Done {
			t.Errorf("entry %d = %+v, want it done at %v", i, got[i], start)
		}
		if got[i].Actor != want[i].Actor || got[i].Action != want[i].Action ||
			!equalID(got[i].AccountID, want[i].AccountID) || !equalID(got[i].AboutAccountID, want[i].AboutAccountID) {
			t.Errorf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func equalID(a, b *int64) bool {
	return a == b || a != nil && b != nil && *a == *b
}

// The account commands don't know whether access is recorded. The catalog does.
func TestNoRecordsInsideATransactionWhileOff(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.setRecording(t, false)
	f.addAll(t)
	page, err := f.List(t.Context(), Filter{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range page.Entries {
		got = append(got, entry.Action)
	}
	if want := []string{"recording_off", "recording_on"}; !slices.Equal(got, want) {
		t.Errorf("records = %v, want %v", got, want)
	}
}
