package redisstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	authDomain "dexter/services/api/internal/domain/auth"

	"github.com/redis/go-redis/v9"
)

// challengeStore is the Redis implementation of authDomain.ChallengeStore.
type challengeStore struct {
	client *redis.Client
}

// NewChallengeStore creates a Redis-backed challenge store.
func NewChallengeStore(client *redis.Client) authDomain.ChallengeStore {
	return &challengeStore{client: client}
}

func challengeKey(kind, id string) string {
	return fmt.Sprintf(authDomain.CacheKeyChallenge, kind, id)
}

// Put implements authDomain.ChallengeStore.
func (s *challengeStore) Put(ctx context.Context, kind, id string, value []byte, ttl time.Duration) error {
	if err := s.client.Set(ctx, challengeKey(kind, id), value, ttl).Err(); err != nil {
		return fmt.Errorf("store challenge: %w", err)
	}
	return nil
}

// Take implements authDomain.ChallengeStore. GETDEL reads and deletes in one
// command, so of two requests answering the same challenge only one gets it.
func (s *challengeStore) Take(ctx context.Context, kind, id string) ([]byte, error) {
	value, err := s.client.GetDel(ctx, challengeKey(kind, id)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, authDomain.ErrChallengeNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("take challenge: %w", err)
	}
	return value, nil
}
