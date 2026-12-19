// Package apikey is the application-service layer for the API Key domain.
//
// Position in the DDD layering:
//   - Lives in the application layer, alongside application/user and application/session.
//   - Handles API Key use cases such as generation (prefix + random string +
//     bcrypt digest) and verification; persistence is delegated to the injected
//     domain/apikey.Repository.
package apikey

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
	"uuid"

	"dexter/pkg/core/logger"
	"dexter/services/api/internal/domain/apikey"

	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
)

const (
	keyPrefix   = "dk_" // dexter key
	keyBytes    = 20    // yields 40 hex characters
	secretBytes = 32    // yields 64 hex characters

	// lastUsedTimeout bounds the background update of a key's last-used time,
	// so that it ends on its own even when the database hangs.
	lastUsedTimeout = 5 * time.Second
)

// Service defines the API Key service interface.
type Service interface {
	// Create creates an API Key and returns the plaintext secret, which is
	// only available this one time.
	Create(ctx context.Context, userID uuid.UUID, name string, expiresIn *time.Duration) (*apikey.ApiKey, string, error)

	// Authenticate verifies a key + secret pair and returns the owning user ID.
	Authenticate(ctx context.Context, key, secret string) (uuid.UUID, error)

	// List returns all API Keys belonging to a user.
	List(ctx context.Context, userID uuid.UUID) ([]*apikey.ApiKey, error)

	// Revoke revokes an API Key.
	Revoke(ctx context.Context, id, userID uuid.UUID) error

	// Delete deletes an API Key.
	Delete(ctx context.Context, id, userID uuid.UUID) error
}

type service struct {
	repo apikey.Repository
}

// NewService creates an API Key service.
func NewService(repo apikey.Repository) Service {
	return &service{repo: repo}
}

// Create creates an API Key.
func (s *service) Create(ctx context.Context, userID uuid.UUID, name string, expiresIn *time.Duration) (*apikey.ApiKey, string, error) {
	// 1. Generate the key and secret.
	key, err := generateKey()
	if err != nil {
		return nil, "", fmt.Errorf("failed to generate key: %w", err)
	}

	secret, err := generateSecret()
	if err != nil {
		return nil, "", fmt.Errorf("failed to generate secret: %w", err)
	}

	// 2. Hash the secret.
	hash, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.DefaultCost)
	if err != nil {
		return nil, "", fmt.Errorf("failed to hash secret: %w", err)
	}

	// 3. Build the entity.
	ak := &apikey.ApiKey{
		UserID:     userID,
		Name:       name,
		Key:        key,
		SecretHash: string(hash),
		IsActive:   true,
	}

	if expiresIn != nil {
		ak.ExpiresAt.Valid = true
		ak.ExpiresAt.Time = time.Now().Add(*expiresIn)
	}

	// 4. Persist it.
	if err := s.repo.Create(ctx, ak); err != nil {
		return nil, "", fmt.Errorf("failed to create api key: %w", err)
	}

	return ak, secret, nil
}

// Authenticate authenticates an API Key.
func (s *service) Authenticate(ctx context.Context, key, secret string) (uuid.UUID, error) {
	// 1. Look up by key.
	ak, err := s.repo.GetByKey(ctx, key)
	if errors.Is(err, apikey.ErrNotFound) {
		// Both sentinels stay matchable: it is a refused credential, and the reason is that no such key exists.
		return uuid.Nil(), fmt.Errorf("%w: %w", apikey.ErrInvalidCredentials, err)
	}
	if err != nil {
		// Not the caller's fault: a storage failure must not look like a bad key.
		return uuid.Nil(), fmt.Errorf("failed to look up api key: %w", err)
	}

	// 2. Reject expired keys.
	if ak.ExpiresAt.Valid && ak.ExpiresAt.Time.Before(time.Now()) {
		return uuid.Nil(), fmt.Errorf("api key expired: %w", apikey.ErrInvalidCredentials)
	}

	// 3. Verify the secret.
	if err := bcrypt.CompareHashAndPassword([]byte(ak.SecretHash), []byte(secret)); err != nil {
		return uuid.Nil(), fmt.Errorf("wrong api secret: %w", apikey.ErrInvalidCredentials)
	}

	// 4. Record the use in the background: it must neither slow authentication
	// down nor fail it. The update outlives the request, so it drops the
	// request's cancellation while keeping its trace.
	go s.recordUse(context.WithoutCancel(ctx), ak.ID)

	return ak.UserID, nil
}

// recordUse stamps a key's last-used time. A failure costs nothing but the
// timestamp, so it is logged and not returned; the timeout is what ends the
// goroutine when the database does not answer.
func (s *service) recordUse(ctx context.Context, id uuid.UUID) {
	ctx, cancel := context.WithTimeout(ctx, lastUsedTimeout)
	defer cancel()

	if err := s.repo.UpdateLastUsed(ctx, id); err != nil {
		logger.Ctx(ctx).Warn("Failed to record api key use", zap.Stringer("api_key_id", id), zap.Error(err))
	}
}

// List returns all API Keys belonging to a user.
func (s *service) List(ctx context.Context, userID uuid.UUID) ([]*apikey.ApiKey, error) {
	return s.repo.ListByUserID(ctx, userID)
}

// Revoke revokes an API Key.
func (s *service) Revoke(ctx context.Context, id, userID uuid.UUID) error {
	return s.repo.Revoke(ctx, id, userID)
}

// Delete deletes an API Key.
func (s *service) Delete(ctx context.Context, id, userID uuid.UUID) error {
	return s.repo.Delete(ctx, id, userID)
}

func generateKey() (string, error) {
	b := make([]byte, keyBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return keyPrefix + hex.EncodeToString(b), nil
}

func generateSecret() (string, error) {
	b := make([]byte, secretBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
