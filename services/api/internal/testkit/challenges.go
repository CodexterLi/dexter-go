package testkit

import (
	"context"
	"sync"
	"time"

	authDomain "dexter/services/api/internal/domain/auth"
)

// ChallengeStore is an in-memory authDomain.ChallengeStore on the test's clock.
type ChallengeStore struct {
	mu      sync.Mutex
	entries map[string]challenge
}

type challenge struct {
	value     []byte
	expiresAt time.Time
}

// NewChallengeStore returns an empty store.
func NewChallengeStore() *ChallengeStore {
	return &ChallengeStore{entries: make(map[string]challenge)}
}

// Put remembers a value until it is taken or ttl passes.
func (s *ChallengeStore) Put(_ context.Context, kind, id string, value []byte, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[kind+":"+id] = challenge{value: value, expiresAt: time.Now().Add(ttl)}
	return nil
}

// Take returns a value and forgets it, or authDomain.ErrChallengeNotFound.
func (s *ChallengeStore) Take(_ context.Context, kind, id string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[kind+":"+id]
	delete(s.entries, kind+":"+id)
	if !ok || !time.Now().Before(entry.expiresAt) {
		return nil, authDomain.ErrChallengeNotFound
	}
	return entry.value, nil
}

// Count returns how many values are waiting to be taken, expired ones included.
func (s *ChallengeStore) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}
