package auth

import (
	"context"
	"errors"
	"time"
)

// Kinds of challenges kept in a ChallengeStore.
const (
	ChallengeWalletSignIn = "wallet" // the sign-in message a wallet was asked to sign
)

// ErrChallengeNotFound means the challenge expired, was already answered, or never existed.
var ErrChallengeNotFound = errors.New("challenge not found")

// ChallengeStore keeps the short-lived, single-use challenges of the sign-in
// flows: what the server asked a client to sign, waiting for the answer.
type ChallengeStore interface {
	// Put stores a challenge under kind and id until ttl passes.
	Put(ctx context.Context, kind, id string, value []byte, ttl time.Duration) error

	// Take returns a challenge and removes it in one step, so it can be
	// answered once and a replayed answer finds nothing. It returns
	// ErrChallengeNotFound when there is none.
	Take(ctx context.Context, kind, id string) ([]byte, error)
}
