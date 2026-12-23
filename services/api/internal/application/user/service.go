// Package user is the application-service layer for the user domain.
//
// Position in the DDD layering:
//   - Lives in the application layer, alongside application/session and application/apikey.
//   - Adds a read-through cache concern on top of the domain repository
//     (domain/user.Repository): read Redis first, fall back to the database on a
//     miss and backfill the cache asynchronously; proactively invalidate the
//     cache when user data changes.
//   - Contains no persistence or caching implementation details; everything is
//     delegated to the injected Repository and RedisClient.
package user

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"dexter/pkg/core/logger"
	"dexter/pkg/infra/database"
	"dexter/services/api/internal/domain/user"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// Service defines the user service interface.
type Service interface {
	GetByID(ctx context.Context, id uuid.UUID) (*user.User, error)
	GetByWalletAddress(ctx context.Context, walletAddress string) (*user.User, error)
	// RecordLogin stamps the user's last-login time and drops the cached copy
	// of the user, so that the next read shows it.
	RecordLogin(ctx context.Context, id uuid.UUID) error
	InvalidateCache(ctx context.Context, id uuid.UUID) error
}

type service struct {
	userRepo user.Repository
	redis    *database.RedisClient
}

// NewService creates a user service instance.
func NewService(userRepo user.Repository, redis *database.RedisClient) Service {
	return &service{
		userRepo: userRepo,
		redis:    redis,
	}
}

// GetByID fetches a user by ID, with caching.
func (s *service) GetByID(ctx context.Context, id uuid.UUID) (*user.User, error) {
	cacheKey := fmt.Sprintf(user.CacheKeyUser, id)

	// 1. Check the cache first.
	var cached user.User
	err := s.redis.GetJSON(ctx, cacheKey, &cached)
	if err == nil {
		return &cached, nil
	}

	// 2. Cache miss: query the database.
	if !errors.Is(err, redis.Nil) {
		logger.Ctx(ctx).Debug("Redis get error", zap.Error(err))
	}

	u, err := s.userRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	// 3. Backfill the cache asynchronously so the response is not blocked.
	go func() {
		if err := s.redis.SetJSON(context.Background(), cacheKey, u, user.CacheTTLUser); err != nil {
			logger.Ctx(ctx).Debug("Failed to cache user", zap.Error(err))
		}
	}()

	return u, nil
}

// GetByWalletAddress fetches a user by wallet address.
func (s *service) GetByWalletAddress(ctx context.Context, walletAddress string) (*user.User, error) {
	return s.userRepo.GetByWalletAddress(ctx, walletAddress)
}

// RecordLogin stamps the user's last-login time. The cached copy goes with it:
// otherwise GetByID keeps serving the old timestamp until the entry expires.
func (s *service) RecordLogin(ctx context.Context, id uuid.UUID) error {
	if err := s.userRepo.UpdateLastLogin(ctx, id); err != nil {
		return fmt.Errorf("update last login: %w", err)
	}
	if err := s.InvalidateCache(ctx, id); err != nil {
		// The row is current; a stale entry is bounded by the cache TTL.
		logger.Ctx(ctx).Warn("Failed to invalidate user cache", zap.Stringer("user_id", id), zap.Error(err))
	}
	return nil
}

// InvalidateCache removes the cached user entry; call it whenever user data is updated.
func (s *service) InvalidateCache(ctx context.Context, id uuid.UUID) error {
	cacheKey := fmt.Sprintf(user.CacheKeyUser, id)
	return s.redis.Del(ctx, cacheKey)
}
