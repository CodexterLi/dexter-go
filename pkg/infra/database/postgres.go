package database

import (
	"context"
	"fmt"
	"time"

	"dexter/pkg/core/logger"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.uber.org/zap"
)

// PostgresConfig holds PostgreSQL connection settings.
type PostgresConfig struct {
	Host            string
	Port            int
	User            string
	Password        string
	DBName          string
	SSLMode         string
	RequireAuth     string
	MaxConns        int
	MinConns        int
	ConnMaxLifetime time.Duration
}

// PostgresDB wraps a PostgreSQL connection pool.
type PostgresDB struct {
	Pool *pgxpool.Pool
}

// NewPostgresDB creates a new PostgreSQL database connection.
func NewPostgresDB(cfg *PostgresConfig) (*PostgresDB, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Build the connection string
	connString := fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		cfg.Host, cfg.Port, cfg.User, cfg.Password, cfg.DBName, cfg.SSLMode,
	)
	if cfg.RequireAuth != "" {
		connString += fmt.Sprintf(" require_auth=%s", cfg.RequireAuth)
	}

	// Parse the configuration
	poolConfig, err := pgxpool.ParseConfig(connString)
	if err != nil {
		return nil, fmt.Errorf("failed to parse database config: %w", err)
	}

	// Configure the connection pool
	poolConfig.MaxConns = int32(cfg.MaxConns)
	poolConfig.MinConns = int32(cfg.MinConns)
	poolConfig.MaxConnLifetime = cfg.ConnMaxLifetime
	poolConfig.MaxConnIdleTime = 30 * time.Minute
	// Health check interval
	poolConfig.HealthCheckPeriod = 1 * time.Minute
	// OpenTelemetry: one client span per statement inside an active trace
	poolConfig.ConnConfig.Tracer = newQueryTracer(poolConfig.ConnConfig)

	// Create the connection pool
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create connection pool: %w", err)
	}

	// Verify connectivity
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	// OpenTelemetry: pool statistics as metrics
	if err := otelpgx.RecordStats(pool); err != nil {
		pool.Close()
		return nil, fmt.Errorf("failed to register pool metrics: %w", err)
	}

	logger.Info("🐘 PostgreSQL connected", zap.String("host", cfg.Host), zap.String("database", cfg.DBName))

	return &PostgresDB{Pool: pool}, nil
}

// newQueryTracer returns the OpenTelemetry instrumentation of a pool's
// connections. A statement run inside a recording span becomes a client span
// below it, named after the SQL operation; statements outside a trace (the
// startup ping, pool health checks) create none.
//
// A span carries the statement text and never its arguments, so statements
// must take every value as a placeholder ($1): a value concatenated into the
// SQL would be exported with it. The connection is described by host, port and
// database here, because the library's own attributes include the user name.
func newQueryTracer(conn *pgx.ConnConfig) *otelpgx.Tracer {
	return otelpgx.NewTracer(
		otelpgx.WithDisableAcquireTracer(),
		otelpgx.WithDisableConnectionDetailsInAttributes(),
		otelpgx.WithTracerAttributes(
			semconv.ServerAddress(conn.Host),
			semconv.ServerPort(int(conn.Port)),
			semconv.DBNamespace(conn.Database),
		),
	)
}

// Close closes the database connection.
func (db *PostgresDB) Close() {
	if db.Pool != nil {
		db.Pool.Close()
		logger.Info("PostgreSQL database connection closed")
	}
}

// GetPool returns the connection pool.
func (db *PostgresDB) GetPool() *pgxpool.Pool {
	return db.Pool
}

// ==================== Transaction management ====================

// txKey is the context key under which a transaction is stored.
type txKey struct{}

// TxManager manages database transactions.
type TxManager interface {
	// WithTx runs fn inside a transaction, committing or rolling back automatically.
	WithTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// txManager is the default TxManager implementation.
type txManager struct {
	pool *pgxpool.Pool
}

// NewTxManager creates a transaction manager.
func NewTxManager(db *PostgresDB) TxManager {
	return &txManager{pool: db.Pool}
}

// WithTx runs fn inside a transaction.
// It rolls back if fn returns an error or panics, and commits otherwise.
func (m *txManager) WithTx(ctx context.Context, fn func(ctx context.Context) error) error {
	// Check whether we are already inside a transaction (supports nested calls)
	if tx := TxFromContext(ctx); tx != nil {
		// Already in a transaction; run directly without starting a new one
		return fn(ctx)
	}

	// Begin a new transaction
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}

	// Store the transaction in the context
	txCtx := context.WithValue(ctx, txKey{}, tx)

	// Run the function, handling panics
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback(ctx)
			panic(r) // Re-throw the panic
		}
	}()

	// Run the business logic
	if err := fn(txCtx); err != nil {
		if rbErr := tx.Rollback(ctx); rbErr != nil {
			logger.Error("Failed to rollback transaction", zap.Error(rbErr))
		}
		return err
	}

	// Commit the transaction
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

// TxFromContext retrieves the transaction from the context, if any.
func TxFromContext(ctx context.Context) pgx.Tx {
	tx, _ := ctx.Value(txKey{}).(pgx.Tx)
	return tx
}

// ==================== Querier interface ====================

// Querier is the database query interface.
// Both pgx.Tx and pgxpool.Pool implement it.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// GetQuerier returns the query executor to use:
// the transaction from the context if present, otherwise the pool.
func GetQuerier(ctx context.Context, pool *pgxpool.Pool) Querier {
	if tx := TxFromContext(ctx); tx != nil {
		return tx
	}
	return pool
}
