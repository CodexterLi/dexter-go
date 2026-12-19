package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"dexter/pkg/infra/database"
	"dexter/services/api/internal/domain/apikey"
	db "dexter/services/api/internal/infrastructure/persistence/sqlc/db"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type apiKeyRepository struct {
	db *pgxpool.Pool
}

// NewApiKeyRepository creates an API key repository instance.
func NewApiKeyRepository(db *pgxpool.Pool) apikey.Repository {
	return &apiKeyRepository{db: db}
}

func (r *apiKeyRepository) q(ctx context.Context) *db.Queries {
	return db.New(database.GetQuerier(ctx, r.db))
}

// Create creates an API key.
func (r *apiKeyRepository) Create(ctx context.Context, ak *apikey.ApiKey) error {
	ak.ID = uuid.NewV7()

	now := time.Now()
	row, err := r.q(ctx).CreateApiKey(ctx, db.CreateApiKeyParams{
		ID:         ak.ID,
		UserID:     ak.UserID,
		Name:       ak.Name,
		Key:        ak.Key,
		SecretHash: ak.SecretHash,
		IsActive:   ak.IsActive,
		ExpiresAt:  nullTimeToPgTimestamptz(ak.ExpiresAt),
		CreatedAt:  toPgTimestamptz(now),
		UpdatedAt:  toPgTimestamptz(now),
	})

	if err != nil {
		return fmt.Errorf("failed to create api key: %w", err)
	}
	ak.CreatedAt = row.CreatedAt.Time
	ak.UpdatedAt = row.UpdatedAt.Time
	return nil
}

// GetByKey looks up an API key by its key string.
func (r *apiKeyRepository) GetByKey(ctx context.Context, key string) (*apikey.ApiKey, error) {
	row, err := r.q(ctx).GetApiKeyByKey(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apikey.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get api key: %w", err)
	}
	return toDomainApiKey(row), nil
}

// ListByUserID lists all API keys belonging to a user.
func (r *apiKeyRepository) ListByUserID(ctx context.Context, userID uuid.UUID) ([]*apikey.ApiKey, error) {
	rows, err := r.q(ctx).ListApiKeysByUserID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list api keys: %w", err)
	}

	keys := make([]*apikey.ApiKey, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, toDomainApiKey(row))
	}
	return keys, nil
}

// UpdateLastUsed updates the key's last used time.
func (r *apiKeyRepository) UpdateLastUsed(ctx context.Context, id uuid.UUID) error {
	if err := r.q(ctx).UpdateApiKeyLastUsed(ctx, db.UpdateApiKeyLastUsedParams{
		LastUsedAt: toPgTimestamptz(time.Now()),
		ID:         id,
	}); err != nil {
		return fmt.Errorf("failed to update last used: %w", err)
	}
	return nil
}

// Revoke revokes an API key.
func (r *apiKeyRepository) Revoke(ctx context.Context, id, userID uuid.UUID) error {
	rowsAffected, err := r.q(ctx).RevokeApiKey(ctx, db.RevokeApiKeyParams{
		UpdatedAt: toPgTimestamptz(time.Now()),
		ID:        id,
		UserID:    userID,
	})
	if err != nil {
		return fmt.Errorf("failed to revoke api key: %w", err)
	}
	if rowsAffected == 0 {
		return apikey.ErrNotFound
	}
	return nil
}

// Delete permanently deletes an API key.
func (r *apiKeyRepository) Delete(ctx context.Context, id, userID uuid.UUID) error {
	rowsAffected, err := r.q(ctx).DeleteApiKey(ctx, db.DeleteApiKeyParams{
		ID:     id,
		UserID: userID,
	})
	if err != nil {
		return fmt.Errorf("failed to delete api key: %w", err)
	}
	if rowsAffected == 0 {
		return apikey.ErrNotFound
	}
	return nil
}

func toDomainApiKey(row db.ApiKey) *apikey.ApiKey {
	return &apikey.ApiKey{
		ID:         row.ID,
		UserID:     row.UserID,
		Name:       row.Name,
		Key:        row.Key,
		SecretHash: row.SecretHash,
		IsActive:   row.IsActive,
		ExpiresAt:  pgTimestamptzToNullTime(row.ExpiresAt),
		LastUsedAt: pgTimestamptzToNullTime(row.LastUsedAt),
		CreatedAt:  row.CreatedAt.Time,
		UpdatedAt:  row.UpdatedAt.Time,
	}
}
