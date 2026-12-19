package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	"dexter/pkg/infra/database"
	"dexter/services/api/internal/domain/user"
	db "dexter/services/api/internal/infrastructure/persistence/sqlc/db"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type userRepository struct {
	db *pgxpool.Pool
}

// NewUserRepository creates a user repository instance.
func NewUserRepository(db *pgxpool.Pool) user.Repository {
	return &userRepository{db: db}
}

// q returns the query executor, preferring the transaction from the context if present.
func (r *userRepository) q(ctx context.Context) *db.Queries {
	return db.New(database.GetQuerier(ctx, r.db))
}

// Create creates a new user.
func (r *userRepository) Create(ctx context.Context, u *user.User) error {
	// UUIDv7 is time-ordered, so new rows stay index-friendly without any
	// per-instance coordination.
	u.ID = uuid.NewV7()

	now := time.Now()
	row, err := r.q(ctx).CreateUser(ctx, db.CreateUserParams{
		ID:            u.ID,
		WalletAddress: u.WalletAddress,
		IsActive:      u.IsActive,
		CreatedAt:     toPgTimestamptz(now),
		UpdatedAt:     toPgTimestamptz(now),
	})

	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "wallet_address") {
			return user.ErrAlreadyExists
		}
		return fmt.Errorf("failed to create user: %w", err)
	}

	u.CreatedAt = row.CreatedAt.Time
	u.UpdatedAt = row.UpdatedAt.Time
	return nil
}

// GetByID retrieves a user by ID.
func (r *userRepository) GetByID(ctx context.Context, id uuid.UUID) (*user.User, error) {
	row, err := r.q(ctx).GetUserByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, user.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get user: %w", err)
	}

	return toDomainUser(row), nil
}

// GetByWalletAddress retrieves a user by wallet address.
func (r *userRepository) GetByWalletAddress(ctx context.Context, address string) (*user.User, error) {
	row, err := r.q(ctx).GetUserByWalletAddress(ctx, strings.ToLower(address))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, user.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get user: %w", err)
	}

	return toDomainUser(row), nil
}

// UpdateLastLogin updates the user's last login time.
func (r *userRepository) UpdateLastLogin(ctx context.Context, userID uuid.UUID) error {
	now := time.Now()
	if err := r.q(ctx).UpdateUserLastLogin(ctx, db.UpdateUserLastLoginParams{
		LastLoginAt: toPgTimestamptz(now),
		UpdatedAt:   toPgTimestamptz(now),
		ID:          userID,
	}); err != nil {
		return fmt.Errorf("failed to update last login: %w", err)
	}

	return nil
}

// Update updates the user's information.
func (r *userRepository) Update(ctx context.Context, u *user.User) error {
	now := time.Now()
	rowsAffected, err := r.q(ctx).UpdateUser(ctx, db.UpdateUserParams{
		WalletAddress: u.WalletAddress,
		IsActive:      u.IsActive,
		UpdatedAt:     toPgTimestamptz(now),
		ID:            u.ID,
	})
	if err != nil {
		return fmt.Errorf("failed to update user: %w", err)
	}

	if rowsAffected == 0 {
		return user.ErrNotFound
	}

	u.UpdatedAt = now
	return nil
}

func toDomainUser(row db.User) *user.User {
	return &user.User{
		ID:            row.ID,
		WalletAddress: row.WalletAddress,
		IsActive:      row.IsActive,
		CreatedAt:     row.CreatedAt.Time,
		UpdatedAt:     row.UpdatedAt.Time,
		LastLoginAt:   pgTimestamptzToNullTime(row.LastLoginAt),
	}
}
