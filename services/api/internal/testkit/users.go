package testkit

import (
	"context"
	"database/sql"
	"encoding/hex"
	"strings"
	"sync"
	"time"
	"uuid"

	"dexter/services/api/internal/domain/user"
)

// UserRepository is an in-memory user.Repository.
type UserRepository struct {
	mu       sync.Mutex
	byWallet map[string]*user.User
}

// NewUserRepository returns an empty repository.
func NewUserRepository() *UserRepository {
	return &UserRepository{byWallet: make(map[string]*user.User)}
}

// Create stores a new user and assigns its ID.
func (r *UserRepository) Create(_ context.Context, u *user.User) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.byWallet[u.WalletAddress]; exists {
		return user.ErrAlreadyExists
	}
	u.ID = uuid.NewV7()
	stored := *u
	r.byWallet[u.WalletAddress] = &stored
	return nil
}

// GetByID returns a copy of the user, or user.ErrNotFound.
func (r *UserRepository) GetByID(_ context.Context, id uuid.UUID) (*user.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, u := range r.byWallet {
		if u.ID == id {
			found := *u
			return &found, nil
		}
	}
	return nil, user.ErrNotFound
}

// GetByWalletAddress returns a copy of the user, or user.ErrNotFound.
func (r *UserRepository) GetByWalletAddress(_ context.Context, address string) (*user.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	u, ok := r.byWallet[strings.ToLower(address)]
	if !ok {
		return nil, user.ErrNotFound
	}
	found := *u
	return &found, nil
}

// UpdateLastLogin stamps the user's last-login time. Like the SQL update it
// stands for, it reports nothing when no such user exists.
func (r *UserRepository) UpdateLastLogin(_ context.Context, id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, u := range r.byWallet {
		if u.ID == id {
			u.LastLoginAt = sql.NullTime{Time: time.Now(), Valid: true}
		}
	}
	return nil
}

// Update replaces a stored user, or returns user.ErrNotFound.
func (r *UserRepository) Update(_ context.Context, u *user.User) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.byWallet[u.WalletAddress]; !ok {
		return user.ErrNotFound
	}
	stored := *u
	r.byWallet[u.WalletAddress] = &stored
	return nil
}

// NewWalletAddress returns a wallet address no other call returns, in the
// lower-case form users are stored under.
func NewWalletAddress() string {
	id := uuid.NewV7()
	return "0x00000000" + hex.EncodeToString(id[:])
}
