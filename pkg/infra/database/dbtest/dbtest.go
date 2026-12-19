// Package dbtest gives a test a real PostgreSQL database of its own.
//
// Repositories are SQL: what they get wrong (a constraint that is not there,
// a column that does not round-trip, an error that is not mapped) only shows
// against the real thing. A test asks for a database with New, gets an empty
// one with the schema applied, and never sees another test's rows; the
// database is dropped when the test ends.
//
// These tests need a server, so they are opt-in: without TEST_DATABASE_URL
// they are skipped and `make test` needs no infrastructure. `make test-db`
// starts a throwaway PostgreSQL, runs them and removes it.
package dbtest

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// EnvURL names the environment variable that points at the PostgreSQL server
// tests may create databases on, as a connection URL of a role allowed to.
const EnvURL = "TEST_DATABASE_URL"

// setupTimeout bounds creating, migrating and dropping a test database.
const setupTimeout = 30 * time.Second

// New returns a connection pool to a new, empty database with every *.sql
// file of migrationsDir applied in name order; pass "" for no schema at all.
// The pool is closed and the database dropped when the test ends.
//
// The test is skipped when TEST_DATABASE_URL is not set. Only databases this
// function created are ever touched: each gets a random name of its own.
func New(t *testing.T, migrationsDir string) *pgxpool.Pool {
	t.Helper()

	serverURL := os.Getenv(EnvURL)
	if serverURL == "" {
		t.Skipf("%s is not set: this test needs PostgreSQL (run `make test-db`)", EnvURL)
	}

	ctx, cancel := context.WithTimeout(context.Background(), setupTimeout)
	defer cancel()

	// 1. Create the database on a connection of its own.
	admin, err := pgx.Connect(ctx, serverURL)
	if err != nil {
		t.Fatalf("dbtest: connect to %s: %v", EnvURL, err)
	}
	name := pgx.Identifier{"dexter_test_" + strings.ToLower(rand.Text())}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name.Sanitize()); err != nil {
		_ = admin.Close(ctx)
		t.Fatalf("dbtest: create database: %v", err)
	}
	t.Cleanup(func() {
		// The test's own context is already cancelled when cleanups run.
		ctx, cancel := context.WithTimeout(context.Background(), setupTimeout)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("dbtest: drop database %s: %v", name[0], err)
		}
		_ = admin.Close(ctx)
	})

	// 2. Connect to it. Registered after the drop, so the pool closes first.
	cfg, err := pgxpool.ParseConfig(serverURL)
	if err != nil {
		t.Fatalf("dbtest: parse %s: %v", EnvURL, err)
	}
	cfg.ConnConfig.Database = name[0]
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("dbtest: connect to the test database: %v", err)
	}
	t.Cleanup(pool.Close)

	// 3. Apply the schema.
	if migrationsDir != "" {
		if err := migrate(ctx, pool, migrationsDir); err != nil {
			t.Fatalf("dbtest: %v", err)
		}
	}
	return pool
}

// migrate runs the *.sql files of dir in name order, each as it would run in
// psql: a file may hold several statements and its own transaction.
func migrate(ctx context.Context, pool *pgxpool.Pool, dir string) error {
	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		return fmt.Errorf("list migrations: %w", err)
	}
	if len(files) == 0 {
		return fmt.Errorf("no *.sql files in %s", dir)
	}
	slices.Sort(files)

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()

	for _, file := range files {
		script, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("read migration: %w", err)
		}
		// The simple query protocol runs a whole script in one round trip.
		if _, err := conn.Conn().PgConn().Exec(ctx, string(script)).ReadAll(); err != nil {
			return fmt.Errorf("apply %s: %w", filepath.Base(file), err)
		}
	}
	return nil
}
