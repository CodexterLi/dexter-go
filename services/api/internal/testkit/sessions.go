package testkit

import (
	"context"
	"sync"
	"time"
	"uuid"

	authDomain "dexter/services/api/internal/domain/auth"
)

// SessionStore is an in-memory authDomain.SessionStore with the semantics of
// the Redis one, on the test's clock.
type SessionStore struct {
	mu       sync.Mutex
	sessions map[uuid.UUID]*storedSession
	err      error
}

type storedSession struct {
	authDomain.Session
	prevRefreshID string
	rotatedAt     time.Time
	expiresAt     time.Time
}

// NewSessionStore returns an empty store.
func NewSessionStore() *SessionStore {
	return &SessionStore{sessions: make(map[uuid.UUID]*storedSession)}
}

// FailWith makes every later call return err, to simulate an unreachable
// store; nil makes it work again.
func (s *SessionStore) FailWith(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// Count returns how many sessions are stored.
func (s *SessionStore) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// live returns the session if it exists and has not expired. Callers hold mu.
func (s *SessionStore) live(id uuid.UUID) *storedSession {
	session, ok := s.sessions[id]
	if !ok || !time.Now().Before(session.expiresAt) {
		delete(s.sessions, id)
		return nil
	}
	return session
}

// Create stores a new session that ends after ttl unless it is refreshed.
func (s *SessionStore) Create(_ context.Context, session *authDomain.Session, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.sessions[session.ID] = &storedSession{Session: *session, expiresAt: time.Now().Add(ttl)}
	return nil
}

// Get returns the session, or authDomain.ErrSessionNotFound.
func (s *SessionStore) Get(_ context.Context, id uuid.UUID) (*authDomain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	session := s.live(id)
	if session == nil {
		return nil, authDomain.ErrSessionNotFound
	}
	found := session.Session
	return &found, nil
}

// Rotate exchanges the refresh token of a session, as the Redis script does.
func (s *SessionStore) Rotate(
	_ context.Context, session *authDomain.Session, presented, next string, ttl time.Duration,
) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return "", s.err
	}
	stored := s.live(session.ID)
	switch {
	case stored == nil:
		return "", authDomain.ErrSessionNotFound
	case stored.RefreshID == presented:
		stored.prevRefreshID, stored.RefreshID = presented, next
		stored.rotatedAt, stored.expiresAt = time.Now(), time.Now().Add(ttl)
		return next, nil
	case stored.prevRefreshID == presented && time.Since(stored.rotatedAt) <= authDomain.RefreshReuseGrace:
		return stored.RefreshID, nil
	default:
		delete(s.sessions, session.ID)
		return "", authDomain.ErrRefreshTokenReused
	}
}

// Delete ends one session.
func (s *SessionStore) Delete(_ context.Context, _, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	delete(s.sessions, id)
	return nil
}

// DeleteByUser ends every session of a user and returns how many there were.
func (s *SessionStore) DeleteByUser(_ context.Context, userID uuid.UUID) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return 0, s.err
	}
	count := 0
	for id, session := range s.sessions {
		if session.UserID == userID {
			delete(s.sessions, id)
			count++
		}
	}
	return count, nil
}
