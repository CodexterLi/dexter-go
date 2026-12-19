package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"dexter/pkg/infra/database"
	"dexter/services/api/internal/domain/passkey"
	db "dexter/services/api/internal/infrastructure/persistence/sqlc/db"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgUniqueViolation is the PostgreSQL error code of a unique constraint violation.
const pgUniqueViolation = "23505"

type passkeyRepository struct {
	db *pgxpool.Pool
}

// NewPasskeyRepository creates a passkey repository instance.
func NewPasskeyRepository(db *pgxpool.Pool) passkey.Repository {
	return &passkeyRepository{db: db}
}

func (r *passkeyRepository) q(ctx context.Context) *db.Queries {
	return db.New(database.GetQuerier(ctx, r.db))
}

// Create stores a passkey.
func (r *passkeyRepository) Create(ctx context.Context, p *passkey.Passkey) error {
	p.ID = uuid.NewV7()

	now := time.Now()
	row, err := r.q(ctx).CreatePasskey(ctx, db.CreatePasskeyParams{
		ID:           p.ID,
		UserID:       p.UserID,
		Name:         p.Name,
		CredentialID: p.CredentialID,
		Credential:   p.Record,
		CreatedAt:    toPgTimestamptz(now),
		UpdatedAt:    toPgTimestamptz(now),
	})
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == pgUniqueViolation {
		return passkey.ErrAlreadyExists
	}
	if err != nil {
		return fmt.Errorf("failed to create passkey: %w", err)
	}
	p.CreatedAt = row.CreatedAt.Time
	p.UpdatedAt = row.UpdatedAt.Time
	return nil
}

// GetByCredentialID looks a passkey up by its WebAuthn credential ID.
func (r *passkeyRepository) GetByCredentialID(ctx context.Context, credentialID []byte) (*passkey.Passkey, error) {
	row, err := r.q(ctx).GetPasskeyByCredentialID(ctx, credentialID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, passkey.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get passkey: %w", err)
	}
	return toDomainPasskey(row), nil
}

// ListByUserID lists the passkeys of a user.
func (r *passkeyRepository) ListByUserID(ctx context.Context, userID uuid.UUID) ([]*passkey.Passkey, error) {
	rows, err := r.q(ctx).ListPasskeysByUserID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list passkeys: %w", err)
	}

	passkeys := make([]*passkey.Passkey, 0, len(rows))
	for _, row := range rows {
		passkeys = append(passkeys, toDomainPasskey(row))
	}
	return passkeys, nil
}

// UpdateUsage stores the credential record and time of a sign-in.
func (r *passkeyRepository) UpdateUsage(ctx context.Context, id uuid.UUID, record []byte, usedAt time.Time) error {
	rowsAffected, err := r.q(ctx).UpdatePasskeyUsage(ctx, db.UpdatePasskeyUsageParams{
		Credential: record,
		LastUsedAt: toPgTimestamptz(usedAt),
		ID:         id,
	})
	if err != nil {
		return fmt.Errorf("failed to update passkey: %w", err)
	}
	if rowsAffected == 0 {
		return passkey.ErrNotFound
	}
	return nil
}

// Delete removes a passkey of the given user.
func (r *passkeyRepository) Delete(ctx context.Context, id, userID uuid.UUID) error {
	rowsAffected, err := r.q(ctx).DeletePasskey(ctx, db.DeletePasskeyParams{
		ID:     id,
		UserID: userID,
	})
	if err != nil {
		return fmt.Errorf("failed to delete passkey: %w", err)
	}
	if rowsAffected == 0 {
		return passkey.ErrNotFound
	}
	return nil
}

func toDomainPasskey(row db.Passkey) *passkey.Passkey {
	return &passkey.Passkey{
		ID:           row.ID,
		UserID:       row.UserID,
		Name:         row.Name,
		CredentialID: row.CredentialID,
		Record:       row.Credential,
		LastUsedAt:   pgTimestamptzToNullTime(row.LastUsedAt),
		CreatedAt:    row.CreatedAt.Time,
		UpdatedAt:    row.UpdatedAt.Time,
	}
}
