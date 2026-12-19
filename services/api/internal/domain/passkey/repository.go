package passkey

import (
	"context"
	"errors"
	"time"
	"uuid"
)

// Passkey errors.
var (
	ErrNotFound = errors.New("passkey not found")
	// ErrAlreadyExists means the credential is already registered, to this user or another.
	ErrAlreadyExists = errors.New("passkey already exists")
)

// Repository is the passkey repository interface.
type Repository interface {
	// Create stores a passkey. It returns ErrAlreadyExists when the credential ID is taken.
	Create(ctx context.Context, p *Passkey) error

	// GetByCredentialID looks a passkey up by its WebAuthn credential ID (used at sign-in).
	GetByCredentialID(ctx context.Context, credentialID []byte) (*Passkey, error)

	// ListByUserID returns the passkeys of a user, newest first.
	ListByUserID(ctx context.Context, userID uuid.UUID) ([]*Passkey, error)

	// UpdateUsage stores the credential record as it is after a sign-in (the
	// signature counter and backup state change) and the time of that sign-in.
	UpdateUsage(ctx context.Context, id uuid.UUID, record []byte, usedAt time.Time) error

	// Delete removes a passkey of the given user.
	Delete(ctx context.Context, id, userID uuid.UUID) error
}
