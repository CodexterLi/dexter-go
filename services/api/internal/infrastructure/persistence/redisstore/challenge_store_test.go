package redisstore

import (
	"errors"
	"sync"
	"testing"
	"time"

	authDomain "dexter/services/api/internal/domain/auth"
)

func TestChallengeStore_TakeIsSingleUse(t *testing.T) {
	_, client := newTestRedis(t)
	store := NewChallengeStore(client)

	if err := store.Put(t.Context(), authDomain.ChallengeWalletSignIn, "nonce-1", []byte("message"), time.Minute); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	got, err := store.Take(t.Context(), authDomain.ChallengeWalletSignIn, "nonce-1")
	if err != nil || string(got) != "message" {
		t.Fatalf("Take() = %q, %v, want the stored value", got, err)
	}
	if _, err := store.Take(t.Context(), authDomain.ChallengeWalletSignIn, "nonce-1"); !errors.Is(err, authDomain.ErrChallengeNotFound) {
		t.Fatalf("second Take() error = %v, want %v", err, authDomain.ErrChallengeNotFound)
	}
}

func TestChallengeStore_Take_NotFound(t *testing.T) {
	server, client := newTestRedis(t)
	store := NewChallengeStore(client)
	if err := store.Put(t.Context(), authDomain.ChallengeWalletSignIn, "nonce-1", []byte("message"), time.Minute); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	// Kinds do not share IDs: a wallet nonce cannot answer another flow.
	if _, err := store.Take(t.Context(), "other", "nonce-1"); !errors.Is(err, authDomain.ErrChallengeNotFound) {
		t.Errorf("Take() under another kind error = %v, want %v", err, authDomain.ErrChallengeNotFound)
	}

	server.FastForward(time.Minute + time.Second)
	if _, err := store.Take(t.Context(), authDomain.ChallengeWalletSignIn, "nonce-1"); !errors.Is(err, authDomain.ErrChallengeNotFound) {
		t.Errorf("Take() after expiry error = %v, want %v", err, authDomain.ErrChallengeNotFound)
	}
}

// Of many requests answering one challenge at the same moment, one wins.
func TestChallengeStore_Take_Concurrent(t *testing.T) {
	_, client := newTestRedis(t)
	store := NewChallengeStore(client)
	if err := store.Put(t.Context(), authDomain.ChallengeWalletSignIn, "nonce-1", []byte("message"), time.Minute); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	const callers = 16
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		wins int
	)
	for range callers {
		wg.Go(func() {
			if _, err := store.Take(t.Context(), authDomain.ChallengeWalletSignIn, "nonce-1"); err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	if wins != 1 {
		t.Errorf("%d callers took the challenge, want exactly 1", wins)
	}
}
