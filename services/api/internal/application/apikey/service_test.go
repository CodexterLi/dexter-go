package apikey

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"dexter/pkg/core/logger"
	"dexter/services/api/internal/domain/apikey"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fakeRepository is an in-memory apikey.Repository.
type fakeRepository struct {
	mu            sync.Mutex
	byKey         map[string]*apikey.ApiKey
	lastUsedCalls map[uuid.UUID]int
	lastUsedDelay time.Duration // simulated latency of UpdateLastUsed
	lastUsedErr   error         // what UpdateLastUsed fails with, if anything
	lastUsedHangs bool          // UpdateLastUsed blocks until its context ends
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		byKey:         make(map[string]*apikey.ApiKey),
		lastUsedCalls: make(map[uuid.UUID]int),
	}
}

func (r *fakeRepository) Create(_ context.Context, ak *apikey.ApiKey) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	ak.ID = uuid.NewV7()
	ak.CreatedAt = time.Now()
	stored := *ak
	r.byKey[ak.Key] = &stored
	return nil
}

func (r *fakeRepository) GetByKey(_ context.Context, key string) (*apikey.ApiKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	ak, ok := r.byKey[key]
	if !ok || !ak.IsActive {
		return nil, apikey.ErrNotFound
	}
	found := *ak
	return &found, nil
}

func (r *fakeRepository) ListByUserID(_ context.Context, userID uuid.UUID) ([]*apikey.ApiKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var keys []*apikey.ApiKey
	for _, ak := range r.byKey {
		if ak.UserID == userID {
			found := *ak
			keys = append(keys, &found)
		}
	}
	return keys, nil
}

func (r *fakeRepository) UpdateLastUsed(ctx context.Context, id uuid.UUID) error {
	if r.lastUsedHangs {
		<-ctx.Done()
		return ctx.Err()
	}
	if r.lastUsedDelay > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(r.lastUsedDelay):
		}
	}
	if r.lastUsedErr != nil {
		return r.lastUsedErr
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastUsedCalls[id]++
	return nil
}

func (r *fakeRepository) Revoke(_ context.Context, id, userID uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, ak := range r.byKey {
		if ak.ID == id && ak.UserID == userID {
			ak.IsActive = false
			return nil
		}
	}
	return apikey.ErrNotFound
}

func (r *fakeRepository) Delete(_ context.Context, id, userID uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for key, ak := range r.byKey {
		if ak.ID == id && ak.UserID == userID {
			delete(r.byKey, key)
			return nil
		}
	}
	return apikey.ErrNotFound
}

func (r *fakeRepository) lastUsedCount(id uuid.UUID) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastUsedCalls[id]
}

func TestService_Create_Success(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo)
	userID := uuid.NewV7()

	ak, secret, err := svc.Create(t.Context(), userID, "ci", nil)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if ak.ID == uuid.Nil() {
		t.Error("Create() left the ID unset")
	}
	if ak.UserID != userID {
		t.Errorf("UserID = %s, want %s", ak.UserID, userID)
	}
	if !ak.IsActive {
		t.Error("new key must be active")
	}
	if ak.ExpiresAt.Valid {
		t.Errorf("ExpiresAt = %v, want unset when no TTL is given", ak.ExpiresAt.Time)
	}
	if !strings.HasPrefix(ak.Key, keyPrefix) || len(ak.Key) != len(keyPrefix)+keyBytes*2 {
		t.Errorf("Key = %q, want %q prefix and %d hex chars", ak.Key, keyPrefix, keyBytes*2)
	}
	if len(secret) != secretBytes*2 {
		t.Errorf("len(secret) = %d, want %d", len(secret), secretBytes*2)
	}
	if ak.SecretHash == "" || strings.Contains(ak.SecretHash, secret) {
		t.Error("the stored hash must not expose the plaintext secret")
	}
}

func TestService_Authenticate(t *testing.T) {
	repo := newFakeRepository()
	svc := NewService(repo)
	userID := uuid.NewV7()

	active, activeSecret, err := svc.Create(t.Context(), userID, "active", nil)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	revoked, revokedSecret, err := svc.Create(t.Context(), userID, "revoked", nil)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := svc.Revoke(t.Context(), revoked.ID, userID); err != nil {
		t.Fatalf("Revoke() error = %v", err)
	}

	tests := []struct {
		name      string
		key       string
		secret    string
		wantErr   bool
		wantErrIs error
	}{
		{name: "success", key: active.Key, secret: activeSecret},
		{name: "wrong secret", key: active.Key, secret: revokedSecret, wantErr: true},
		{name: "unknown key", key: "dk_missing", secret: activeSecret, wantErr: true, wantErrIs: apikey.ErrNotFound},
		{name: "revoked key", key: revoked.Key, secret: revokedSecret, wantErr: true, wantErrIs: apikey.ErrNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := svc.Authenticate(t.Context(), tt.key, tt.secret)

			if tt.wantErr {
				if err == nil {
					t.Fatal("Authenticate() error = nil, want error")
				}
				if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
					t.Fatalf("Authenticate() error = %v, want errors.Is %v", err, tt.wantErrIs)
				}
				if got != uuid.Nil() {
					t.Fatalf("Authenticate() user = %s, want nil UUID on failure", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Authenticate() error = %v", err)
			}
			if got != userID {
				t.Fatalf("Authenticate() user = %s, want %s", got, userID)
			}
		})
	}
}

// TestService_Authenticate_ExpiredKey runs on synctest's fake clock, so letting
// a one-hour key expire takes no real time.
func TestService_Authenticate_ExpiredKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := NewService(newFakeRepository())
		ttl := time.Hour

		ak, secret, err := svc.Create(t.Context(), uuid.NewV7(), "short-lived", &ttl)
		if err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		if _, err := svc.Authenticate(t.Context(), ak.Key, secret); err != nil {
			t.Fatalf("Authenticate() before expiry error = %v", err)
		}

		time.Sleep(ttl + time.Second)

		if _, err := svc.Authenticate(t.Context(), ak.Key, secret); err == nil {
			t.Fatal("Authenticate() after expiry error = nil, want error")
		}
	})
}

// TestService_Authenticate_RecordsLastUsedInBackground checks that a slow
// last-used update never delays authentication, and that it still completes.
func TestService_Authenticate_RecordsLastUsedInBackground(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := newFakeRepository()
		repo.lastUsedDelay = 2 * time.Second
		svc := NewService(repo)

		ak, secret, err := svc.Create(t.Context(), uuid.NewV7(), "ci", nil)
		if err != nil {
			t.Fatalf("Create() error = %v", err)
		}

		start := time.Now()
		if _, err := svc.Authenticate(t.Context(), ak.Key, secret); err != nil {
			t.Fatalf("Authenticate() error = %v", err)
		}
		if elapsed := time.Since(start); elapsed != 0 {
			t.Fatalf("Authenticate() blocked for %v waiting on the last-used update", elapsed)
		}

		// The background update is now parked inside the simulated latency.
		synctest.Wait()
		if got := repo.lastUsedCount(ak.ID); got != 0 {
			t.Fatalf("last-used recorded %d times before the update finished, want 0", got)
		}

		synctest.Sleep(repo.lastUsedDelay)
		if got := repo.lastUsedCount(ak.ID); got != 1 {
			t.Fatalf("last-used recorded %d times, want 1", got)
		}
	})
}

// observeLogs captures what is logged during the test.
func observeLogs(t *testing.T) *observer.ObservedLogs {
	t.Helper()
	core, logs := observer.New(zapcore.WarnLevel)
	t.Cleanup(logger.Replace(zap.New(core)))
	return logs
}

// TestService_Authenticate_LogsAFailedLastUsedUpdate guards the background
// update against failing silently: the error used to be discarded, so a
// database that rejected every update left no trace anywhere.
func TestService_Authenticate_LogsAFailedLastUsedUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := observeLogs(t)
		repo := newFakeRepository()
		repo.lastUsedErr = errors.New("database is down")
		svc := NewService(repo)

		ak, secret, err := svc.Create(t.Context(), uuid.NewV7(), "ci", nil)
		if err != nil {
			t.Fatalf("Create() error = %v", err)
		}

		if _, err := svc.Authenticate(t.Context(), ak.Key, secret); err != nil {
			t.Fatalf("Authenticate() error = %v, want the key accepted although its use cannot be recorded", err)
		}

		synctest.Wait()
		entries := logs.FilterMessage("Failed to record api key use").All()
		if len(entries) != 1 {
			t.Fatalf("logged the failed update %d times, want 1", len(entries))
		}
		if got := entries[0].ContextMap()["api_key_id"]; got != ak.ID.String() {
			t.Errorf("logged api_key_id = %v, want %s", got, ak.ID)
		}
	})
}

// TestService_Authenticate_LastUsedUpdateIsBounded guards the lifetime of the
// background update. It used to run on context.Background(), so an update the
// database never answered stayed around for good; now the request ending does
// not cancel it, and its own timeout does.
func TestService_Authenticate_LastUsedUpdateIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := observeLogs(t)
		repo := newFakeRepository()
		repo.lastUsedHangs = true
		svc := NewService(repo)

		ak, secret, err := svc.Create(t.Context(), uuid.NewV7(), "ci", nil)
		if err != nil {
			t.Fatalf("Create() error = %v", err)
		}

		request, endRequest := context.WithCancel(t.Context())
		if _, err := svc.Authenticate(request, ak.Key, secret); err != nil {
			t.Fatalf("Authenticate() error = %v", err)
		}
		endRequest()

		// The request is over; the update must still be waiting on the database.
		synctest.Wait()
		if got := logs.Len(); got != 0 {
			t.Fatalf("the update ended with the request (%d log entries), want it to outlive the request", got)
		}

		// synctest.Test fails with a deadlock if the update is still blocked
		// when the test ends, so reaching the assertion below proves it ended.
		time.Sleep(lastUsedTimeout)
		synctest.Wait()
		if got := logs.FilterMessage("Failed to record api key use").Len(); got != 1 {
			t.Fatalf("logged the abandoned update %d times, want 1", got)
		}
	})
}
