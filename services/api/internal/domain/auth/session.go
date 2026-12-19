package auth

import (
	"context"
	"errors"
	"time"
	"uuid"
)

// RefreshReuseGrace is how long the previous refresh token of a session stays
// usable after a rotation. Two requests that refresh at the same moment (two
// browser tabs, a retry) both hold the old token; within the grace period the
// loser of that race joins the winner's rotation instead of being taken for a
// thief and losing the session.
const RefreshReuseGrace = 10 * time.Second

// Session errors.
var (
	// ErrSessionNotFound means the session expired, was logged out or revoked.
	ErrSessionNotFound = errors.New("session not found")
	// ErrRefreshTokenReused means a refresh token that had already been
	// exchanged was presented again; the session is revoked when this happens.
	ErrRefreshTokenReused = errors.New("refresh token reused")
)

// Session is one login. Tokens name their session in the "sid" claim, so
// ending the session (logout, revocation, a refresh token presented twice)
// invalidates every token issued for it, however long they still have to live.
type Session struct {
	ID     uuid.UUID
	UserID uuid.UUID
	// RefreshID is the ID ("jti") of the one refresh token the session
	// currently accepts. It changes every time the tokens are refreshed.
	RefreshID string
}

// SessionStore keeps the sessions tokens are checked against.
type SessionStore interface {
	// Create stores a new session that ends after ttl unless it is refreshed.
	Create(ctx context.Context, session *Session, ttl time.Duration) error

	// Get returns the session, or ErrSessionNotFound.
	Get(ctx context.Context, id uuid.UUID) (*Session, error)

	// Rotate exchanges the refresh token of a session: when presented is the
	// refresh ID the session currently accepts, next replaces it and the
	// session lives for another ttl. It returns the refresh ID the new refresh
	// token must carry, which is next, or the ID a concurrent rotation already
	// installed when presented was replaced less than RefreshReuseGrace ago.
	//
	// Any other presented ID is a refresh token used twice: the session is
	// deleted and ErrRefreshTokenReused returned. A session that no longer
	// exists yields ErrSessionNotFound.
	Rotate(ctx context.Context, session *Session, presented, next string, ttl time.Duration) (string, error)

	// Delete ends one session. Deleting a session that is already gone is not an error.
	Delete(ctx context.Context, userID, id uuid.UUID) error

	// DeleteByUser ends every session of a user and returns how many there were.
	DeleteByUser(ctx context.Context, userID uuid.UUID) (int, error)
}
