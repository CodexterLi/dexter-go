package postgres

import (
	"testing"

	"dexter/pkg/infra/database/dbtest"
	"dexter/services/api/internal/domain/user"
	"dexter/services/api/internal/testkit"

	"github.com/jackc/pgx/v5/pgxpool"
)

// migrationsDir is the schema the repositories are written against: the
// repository's migrations/, seen from this package.
const migrationsDir = "../../../../../../migrations"

// newDatabase returns a pool to an empty database with the schema applied. It
// skips the test when no PostgreSQL is available (see dbtest).
//
// This is the pattern for every repository test: a real database per test,
// the repository under test built on its pool, assertions on what comes back
// through the domain interface. No mocks of pgx, no shared rows.
func newDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return dbtest.New(t, migrationsDir)
}

// newUser stores an active user with a wallet address of its own.
func newUser(t *testing.T, pool *pgxpool.Pool) *user.User {
	t.Helper()

	u := &user.User{WalletAddress: testkit.NewWalletAddress(), IsActive: true}
	if err := NewUserRepository(pool).Create(t.Context(), u); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return u
}
