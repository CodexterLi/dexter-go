package user

import (
	"context"
	"errors"
	"uuid"
)

// ==================== Errors ====================

var (
	// ErrNotFound is returned when the user does not exist.
	ErrNotFound = errors.New("user not found")
	// ErrAlreadyExists is returned when the user already exists.
	ErrAlreadyExists = errors.New("user already exists")
)

// ==================== Repository interface ====================

// Repository is the user repository interface.
// It defines all user data-access operations.
type Repository interface {
	// Create creates a new user.
	Create(ctx context.Context, u *User) error

	// GetByID fetches a user by ID.
	GetByID(ctx context.Context, id uuid.UUID) (*User, error)

	// GetByWalletAddress fetches a user by wallet address.
	GetByWalletAddress(ctx context.Context, address string) (*User, error)

	// UpdateLastLogin updates the last-login timestamp.
	UpdateLastLogin(ctx context.Context, userID uuid.UUID) error

	// Update updates user data.
	Update(ctx context.Context, u *User) error
}
