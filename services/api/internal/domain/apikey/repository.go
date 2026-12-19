package apikey

import (
	"context"
	"errors"
	"uuid"
)

var (
	ErrNotFound = errors.New("api key not found")
	// ErrInvalidCredentials means a key and secret pair was refused: unknown
	// key, wrong secret or expired key. It is the caller's fault, unlike a
	// failure to reach the store.
	ErrInvalidCredentials = errors.New("invalid api credentials")
)

// Repository is the API key repository interface.
type Repository interface {
	// Create creates an API Key.
	Create(ctx context.Context, ak *ApiKey) error

	// GetByKey looks up an API Key by its key string (used for authentication).
	GetByKey(ctx context.Context, key string) (*ApiKey, error)

	// ListByUserID returns all API Keys belonging to a user.
	ListByUserID(ctx context.Context, userID uuid.UUID) ([]*ApiKey, error)

	// UpdateLastUsed updates the last-used timestamp.
	UpdateLastUsed(ctx context.Context, id uuid.UUID) error

	// Revoke soft-deletes the key by setting is_active=false.
	Revoke(ctx context.Context, id, userID uuid.UUID) error

	// Delete permanently deletes the key.
	Delete(ctx context.Context, id, userID uuid.UUID) error
}
