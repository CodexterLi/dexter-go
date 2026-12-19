package database

import (
	"context"
	"errors"
	"testing"

	"dexter/pkg/infra/database/dbtest"

	"github.com/jackc/pgx/v5/pgxpool"
)

// newLedger returns a transaction manager and a pool over a database holding
// one empty table to write to.
func newLedger(t *testing.T) (TxManager, *pgxpool.Pool) {
	t.Helper()

	pool := dbtest.New(t, "")
	if _, err := pool.Exec(t.Context(), "CREATE TABLE ledger (entry text PRIMARY KEY)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	return NewTxManager(&PostgresDB{Pool: pool}), pool
}

// record writes an entry the way a repository does: through the transaction
// of the context when there is one, through the pool otherwise.
func record(ctx context.Context, pool *pgxpool.Pool, entry string) error {
	_, err := GetQuerier(ctx, pool).Exec(ctx, "INSERT INTO ledger (entry) VALUES ($1)", entry)
	return err
}

// entries counts the rows visible outside any transaction.
func entries(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()

	var count int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM ledger").Scan(&count); err != nil {
		t.Fatalf("count entries: %v", err)
	}
	return count
}

func TestWithTx_CommitsWhenTheFunctionSucceeds(t *testing.T) {
	txManager, pool := newLedger(t)

	err := txManager.WithTx(t.Context(), func(ctx context.Context) error {
		if err := record(ctx, pool, "first"); err != nil {
			return err
		}
		// Not visible outside the transaction until it commits.
		if got := entries(t, pool); got != 0 {
			t.Errorf("entries visible before commit = %d, want 0", got)
		}
		return record(ctx, pool, "second")
	})

	if err != nil {
		t.Fatalf("WithTx() error = %v", err)
	}
	if got := entries(t, pool); got != 2 {
		t.Errorf("entries after commit = %d, want 2", got)
	}
}

func TestWithTx_RollsBackWhenTheFunctionFails(t *testing.T) {
	txManager, pool := newLedger(t)
	failure := errors.New("second step failed")

	err := txManager.WithTx(t.Context(), func(ctx context.Context) error {
		if err := record(ctx, pool, "first"); err != nil {
			return err
		}
		return failure
	})

	if !errors.Is(err, failure) {
		t.Fatalf("WithTx() error = %v, want the function's own error", err)
	}
	if got := entries(t, pool); got != 0 {
		t.Errorf("entries after a failed transaction = %d, want none: the first write must be undone", got)
	}
}

func TestWithTx_RollsBackOnPanic(t *testing.T) {
	txManager, pool := newLedger(t)

	func() {
		defer func() {
			if recover() == nil {
				t.Error("WithTx() swallowed the panic")
			}
		}()
		_ = txManager.WithTx(t.Context(), func(ctx context.Context) error {
			if err := record(ctx, pool, "first"); err != nil {
				return err
			}
			panic("boom")
		})
	}()

	if got := entries(t, pool); got != 0 {
		t.Errorf("entries after a panic = %d, want none", got)
	}
	// The connection went back to the pool usable: the next transaction works.
	if err := txManager.WithTx(t.Context(), func(ctx context.Context) error { return record(ctx, pool, "next") }); err != nil {
		t.Fatalf("WithTx() after a panic error = %v", err)
	}
}

// A use case that calls another one inside its transaction must stay one
// transaction: the inner call joins it, and a later failure undoes both.
func TestWithTx_NestedCallsJoinTheOuterTransaction(t *testing.T) {
	txManager, pool := newLedger(t)
	failure := errors.New("outer step failed")

	err := txManager.WithTx(t.Context(), func(ctx context.Context) error {
		inner := txManager.WithTx(ctx, func(ctx context.Context) error { return record(ctx, pool, "inner") })
		if inner != nil {
			return inner
		}
		if got := entries(t, pool); got != 0 {
			t.Errorf("entries visible after the inner call = %d, want 0: it must not commit on its own", got)
		}
		return failure
	})

	if !errors.Is(err, failure) {
		t.Fatalf("WithTx() error = %v, want the outer failure", err)
	}
	if got := entries(t, pool); got != 0 {
		t.Errorf("entries after the outer failure = %d, want none", got)
	}
}

func TestGetQuerier_UsesThePoolOutsideATransaction(t *testing.T) {
	_, pool := newLedger(t)

	if TxFromContext(t.Context()) != nil {
		t.Fatal("TxFromContext() outside a transaction is not nil")
	}
	if err := record(t.Context(), pool, "direct"); err != nil {
		t.Fatalf("write through the pool: %v", err)
	}
	if got := entries(t, pool); got != 1 {
		t.Errorf("entries = %d, want the write committed at once", got)
	}
}
