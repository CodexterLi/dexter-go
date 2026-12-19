package redisstore

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
	"uuid"

	authDomain "dexter/services/api/internal/domain/auth"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

const sessionTTL = 24 * time.Hour

// newTestRedis starts an in-process Redis and returns a client for it.
func newTestRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()

	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), Protocol: 2, DisableIdentity: true})
	t.Cleanup(func() { _ = client.Close() })
	return server, client
}

func newSession(userID uuid.UUID) *authDomain.Session {
	return &authDomain.Session{ID: uuid.NewV7(), UserID: userID, RefreshID: "refresh-1"}
}

func mustCreate(t *testing.T, store authDomain.SessionStore, session *authDomain.Session) {
	t.Helper()
	if err := store.Create(t.Context(), session, sessionTTL); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
}

func TestSessionStore_CreateAndGet(t *testing.T) {
	server, client := newTestRedis(t)
	store := NewSessionStore(client)
	session := newSession(uuid.NewV7())

	mustCreate(t, store, session)

	got, err := store.Get(t.Context(), session.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if *got != *session {
		t.Errorf("Get() = %+v, want %+v", *got, *session)
	}
	if ttl := server.TTL(sessionKey(session.ID)); ttl != sessionTTL {
		t.Errorf("session TTL = %v, want %v", ttl, sessionTTL)
	}
}

func TestSessionStore_Get_NotFound(t *testing.T) {
	server, client := newTestRedis(t)
	store := NewSessionStore(client)
	session := newSession(uuid.NewV7())

	if _, err := store.Get(t.Context(), session.ID); !errors.Is(err, authDomain.ErrSessionNotFound) {
		t.Fatalf("Get() of an unknown session error = %v, want %v", err, authDomain.ErrSessionNotFound)
	}

	// A session ends on its own when it is never refreshed.
	mustCreate(t, store, session)
	server.FastForward(sessionTTL + time.Second)
	if _, err := store.Get(t.Context(), session.ID); !errors.Is(err, authDomain.ErrSessionNotFound) {
		t.Fatalf("Get() of an expired session error = %v, want %v", err, authDomain.ErrSessionNotFound)
	}
}

func TestSessionStore_Rotate(t *testing.T) {
	server, client := newTestRedis(t)
	store := NewSessionStore(client)
	session := newSession(uuid.NewV7())
	mustCreate(t, store, session)

	// 1. The current refresh ID is exchanged for the next one, and the session lives on.
	server.FastForward(sessionTTL / 2)
	current, err := store.Rotate(t.Context(), session, "refresh-1", "refresh-2", sessionTTL)
	if err != nil || current != "refresh-2" {
		t.Fatalf("Rotate() = %q, %v, want refresh-2", current, err)
	}
	if ttl := server.TTL(sessionKey(session.ID)); ttl != sessionTTL {
		t.Errorf("session TTL after rotation = %v, want it extended to %v", ttl, sessionTTL)
	}
	got, err := store.Get(t.Context(), session.ID)
	if err != nil || got.RefreshID != "refresh-2" {
		t.Fatalf("Get() after rotation = %+v, %v, want refresh ID refresh-2", got, err)
	}

	// 2. A request that lost the race still holds the replaced ID: it joins the
	// rotation that already happened instead of starting another one.
	current, err = store.Rotate(t.Context(), session, "refresh-1", "refresh-3", sessionTTL)
	if err != nil || current != "refresh-2" {
		t.Fatalf("Rotate() with the just-replaced ID = %q, %v, want the current refresh-2", current, err)
	}
}

func TestSessionStore_Rotate_ReuseRevokesTheSession(t *testing.T) {
	tests := []struct {
		name      string
		presented string
		wait      time.Duration
	}{
		{name: "replaced ID after the grace period", presented: "refresh-1", wait: authDomain.RefreshReuseGrace + time.Second},
		{name: "ID the session never issued", presented: "refresh-0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, client := newTestRedis(t)
			store := NewSessionStore(client)
			session := newSession(uuid.NewV7())
			mustCreate(t, store, session)
			if _, err := store.Rotate(t.Context(), session, "refresh-1", "refresh-2", sessionTTL); err != nil {
				t.Fatalf("Rotate() error = %v", err)
			}

			// The grace period is measured on the caller's clock, not Redis's.
			if tt.wait > 0 {
				backdate(t, client, session, tt.wait)
			}

			if _, err := store.Rotate(t.Context(), session, tt.presented, "refresh-3", sessionTTL); !errors.Is(err, authDomain.ErrRefreshTokenReused) {
				t.Fatalf("Rotate() error = %v, want %v", err, authDomain.ErrRefreshTokenReused)
			}
			// Whoever holds the current token is logged out too: the session cannot be trusted any more.
			if _, err := store.Get(t.Context(), session.ID); !errors.Is(err, authDomain.ErrSessionNotFound) {
				t.Fatalf("Get() after a reuse error = %v, want %v", err, authDomain.ErrSessionNotFound)
			}
			if _, err := store.Rotate(t.Context(), session, "refresh-2", "refresh-3", sessionTTL); !errors.Is(err, authDomain.ErrSessionNotFound) {
				t.Fatalf("Rotate() of a revoked session error = %v, want %v", err, authDomain.ErrSessionNotFound)
			}
		})
	}
}

// backdate moves the recorded rotation time of a session into the past.
func backdate(t *testing.T, client *redis.Client, session *authDomain.Session, by time.Duration) {
	t.Helper()
	at := time.Now().Add(-by).UnixMilli()
	if err := client.HSet(t.Context(), sessionKey(session.ID), sessionFieldRotatedAt, at).Err(); err != nil {
		t.Fatalf("backdate rotation: %v", err)
	}
}

// TestSessionStore_Rotate_Concurrent checks that of many simultaneous
// refreshes exactly one rotates and all of them end up with the same ID.
func TestSessionStore_Rotate_Concurrent(t *testing.T) {
	_, client := newTestRedis(t)
	store := NewSessionStore(client)
	session := newSession(uuid.NewV7())
	mustCreate(t, store, session)

	const callers = 16
	results := make([]string, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			results[i], errs[i] = store.Rotate(t.Context(), session, "refresh-1", fmt.Sprintf("next-%d", i), sessionTTL)
		})
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("Rotate() of caller %d error = %v", i, err)
		}
		if results[i] != results[0] {
			t.Fatalf("callers were issued different refresh IDs: %q and %q", results[0], results[i])
		}
	}
	got, err := store.Get(t.Context(), session.ID)
	if err != nil || got.RefreshID != results[0] {
		t.Fatalf("Get() = %+v, %v, want the refresh ID every caller was issued (%q)", got, err, results[0])
	}
}

func TestSessionStore_Delete(t *testing.T) {
	_, client := newTestRedis(t)
	store := NewSessionStore(client)
	userID := uuid.NewV7()
	ended, kept := newSession(userID), newSession(userID)
	mustCreate(t, store, ended)
	mustCreate(t, store, kept)

	if err := store.Delete(t.Context(), userID, ended.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	// Deleting again is not an error: logout must be repeatable.
	if err := store.Delete(t.Context(), userID, ended.ID); err != nil {
		t.Fatalf("second Delete() error = %v", err)
	}

	if _, err := store.Get(t.Context(), ended.ID); !errors.Is(err, authDomain.ErrSessionNotFound) {
		t.Errorf("Get() of the deleted session error = %v, want %v", err, authDomain.ErrSessionNotFound)
	}
	if _, err := store.Get(t.Context(), kept.ID); err != nil {
		t.Errorf("Get() of the user's other session error = %v, want it untouched", err)
	}
}

func TestSessionStore_DeleteByUser(t *testing.T) {
	_, client := newTestRedis(t)
	store := NewSessionStore(client)
	userID, otherID := uuid.NewV7(), uuid.NewV7()
	first, second, others := newSession(userID), newSession(userID), newSession(otherID)
	for _, session := range []*authDomain.Session{first, second, others} {
		mustCreate(t, store, session)
	}

	count, err := store.DeleteByUser(t.Context(), userID)
	if err != nil || count != 2 {
		t.Fatalf("DeleteByUser() = %d, %v, want 2 sessions", count, err)
	}

	for _, session := range []*authDomain.Session{first, second} {
		if _, err := store.Get(t.Context(), session.ID); !errors.Is(err, authDomain.ErrSessionNotFound) {
			t.Errorf("Get() after DeleteByUser error = %v, want %v", err, authDomain.ErrSessionNotFound)
		}
	}
	if _, err := store.Get(t.Context(), others.ID); err != nil {
		t.Errorf("Get() of another user's session error = %v, want it untouched", err)
	}
	if count, err := store.DeleteByUser(t.Context(), userID); err != nil || count != 0 {
		t.Errorf("second DeleteByUser() = %d, %v, want 0", count, err)
	}
}

// TestSessionStore_IndexDropsExpiredSessions keeps the per-user index from
// growing with every login a user ever made.
func TestSessionStore_IndexDropsExpiredSessions(t *testing.T) {
	_, client := newTestRedis(t)
	store := NewSessionStore(client)
	userID := uuid.NewV7()
	old := newSession(userID)
	mustCreate(t, store, old)

	// The old session's index entry is scored with an expiry in the past.
	past := float64(time.Now().Add(-time.Minute).UnixMilli())
	if err := client.ZAdd(t.Context(), userSessionsKey(userID), redis.Z{Score: past, Member: old.ID.String()}).Err(); err != nil {
		t.Fatalf("ZAdd() error = %v", err)
	}
	mustCreate(t, store, newSession(userID))

	members, err := client.ZRange(t.Context(), userSessionsKey(userID), 0, -1).Result()
	if err != nil {
		t.Fatalf("ZRange() error = %v", err)
	}
	if len(members) != 1 || members[0] == old.ID.String() {
		t.Errorf("index = %v, want only the live session", members)
	}
}
