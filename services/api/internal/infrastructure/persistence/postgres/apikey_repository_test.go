package postgres

import (
	"database/sql"
	"errors"
	"testing"
	"time"
	"uuid"

	"dexter/services/api/internal/domain/apikey"

	"github.com/jackc/pgx/v5/pgxpool"
)

// newAPIKey stores an active key of the given user.
func newAPIKey(t *testing.T, pool *pgxpool.Pool, userID uuid.UUID, name string) *apikey.ApiKey {
	t.Helper()

	key := &apikey.ApiKey{
		UserID:     userID,
		Name:       name,
		Key:        "dk_" + uuid.NewV7().String(),
		SecretHash: "$2a$10$not-a-real-hash",
		IsActive:   true,
	}
	if err := NewApiKeyRepository(pool).Create(t.Context(), key); err != nil {
		t.Fatalf("create api key: %v", err)
	}
	return key
}

func TestApiKeyRepository_Create_RoundTrips(t *testing.T) {
	pool := newDatabase(t)
	repo := NewApiKeyRepository(pool)
	owner := newUser(t, pool)
	// PostgreSQL keeps microseconds: an expiry is compared at that precision.
	expiry := time.Now().Add(24 * time.Hour).Truncate(time.Microsecond)

	tests := []struct {
		name      string
		expiresAt sql.NullTime
	}{
		{"a key that never expires", sql.NullTime{}},
		{"a key with an expiry", sql.NullTime{Time: expiry, Valid: true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			created := &apikey.ApiKey{
				UserID: owner.ID, Name: "ci", Key: "dk_" + uuid.NewV7().String(),
				SecretHash: "$2a$10$not-a-real-hash", IsActive: true, ExpiresAt: tt.expiresAt,
			}
			if err := repo.Create(t.Context(), created); err != nil {
				t.Fatalf("Create() error = %v", err)
			}
			if created.ID == uuid.Nil() || created.CreatedAt.IsZero() {
				t.Fatalf("Create() left the entity incomplete: %+v", created)
			}

			got, err := repo.GetByKey(t.Context(), created.Key)
			if err != nil {
				t.Fatalf("GetByKey() error = %v", err)
			}
			if got.ID != created.ID || got.UserID != owner.ID || got.Name != "ci" ||
				got.SecretHash != created.SecretHash || !got.IsActive {
				t.Errorf("GetByKey() = %+v, want what was created: %+v", got, created)
			}
			if got.ExpiresAt.Valid != tt.expiresAt.Valid || !got.ExpiresAt.Time.Equal(tt.expiresAt.Time) {
				t.Errorf("ExpiresAt = %+v, want %+v", got.ExpiresAt, tt.expiresAt)
			}
			if got.LastUsedAt.Valid {
				t.Errorf("LastUsedAt = %v, want none before the first use", got.LastUsedAt.Time)
			}
		})
	}
}

func TestApiKeyRepository_GetByKey_FindsOnlyActiveKeys(t *testing.T) {
	pool := newDatabase(t)
	repo := NewApiKeyRepository(pool)
	owner := newUser(t, pool)
	key := newAPIKey(t, pool, owner.ID, "ci")

	if _, err := repo.GetByKey(t.Context(), "dk_unknown"); !errors.Is(err, apikey.ErrNotFound) {
		t.Fatalf("GetByKey() of an unknown key error = %v, want %v", err, apikey.ErrNotFound)
	}

	if err := repo.Revoke(t.Context(), key.ID, owner.ID); err != nil {
		t.Fatalf("Revoke() error = %v", err)
	}
	// A revoked key no longer authenticates anyone.
	if _, err := repo.GetByKey(t.Context(), key.Key); !errors.Is(err, apikey.ErrNotFound) {
		t.Fatalf("GetByKey() of a revoked key error = %v, want %v", err, apikey.ErrNotFound)
	}
}

func TestApiKeyRepository_ListByUserID(t *testing.T) {
	pool := newDatabase(t)
	repo := NewApiKeyRepository(pool)
	owner, other := newUser(t, pool), newUser(t, pool)

	// A user without keys gets an empty list, not nil: handlers send it as [].
	empty, err := repo.ListByUserID(t.Context(), owner.ID)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("ListByUserID() without keys = %v, %v, want an empty list", empty, err)
	}

	first := newAPIKey(t, pool, owner.ID, "first")
	second := newAPIKey(t, pool, owner.ID, "second")
	newAPIKey(t, pool, other.ID, "someone else's")
	if err := repo.Revoke(t.Context(), first.ID, owner.ID); err != nil {
		t.Fatalf("Revoke() error = %v", err)
	}

	keys, err := repo.ListByUserID(t.Context(), owner.ID)
	if err != nil {
		t.Fatalf("ListByUserID() error = %v", err)
	}
	// Newest first, the user's own only, revoked ones included.
	if len(keys) != 2 || keys[0].ID != second.ID || keys[1].ID != first.ID {
		t.Fatalf("ListByUserID() = %d keys, want the user's two with the newest first", len(keys))
	}
	if keys[1].IsActive {
		t.Error("the revoked key is listed as active")
	}
}

func TestApiKeyRepository_UpdateLastUsed(t *testing.T) {
	pool := newDatabase(t)
	repo := NewApiKeyRepository(pool)
	key := newAPIKey(t, pool, newUser(t, pool).ID, "ci")

	if err := repo.UpdateLastUsed(t.Context(), key.ID); err != nil {
		t.Fatalf("UpdateLastUsed() error = %v", err)
	}

	got, err := repo.GetByKey(t.Context(), key.Key)
	if err != nil {
		t.Fatalf("GetByKey() error = %v", err)
	}
	if !got.LastUsedAt.Valid {
		t.Error("LastUsedAt is still empty after a use")
	}
}

// Revoking and deleting name the owner as well as the key: one user can never
// touch another's.
func TestApiKeyRepository_OnlyTheOwnerRevokesAndDeletes(t *testing.T) {
	pool := newDatabase(t)
	repo := NewApiKeyRepository(pool)
	owner, other := newUser(t, pool), newUser(t, pool)
	key := newAPIKey(t, pool, owner.ID, "ci")

	if err := repo.Revoke(t.Context(), key.ID, other.ID); !errors.Is(err, apikey.ErrNotFound) {
		t.Fatalf("Revoke() by another user error = %v, want %v", err, apikey.ErrNotFound)
	}
	if err := repo.Delete(t.Context(), key.ID, other.ID); !errors.Is(err, apikey.ErrNotFound) {
		t.Fatalf("Delete() by another user error = %v, want %v", err, apikey.ErrNotFound)
	}
	if _, err := repo.GetByKey(t.Context(), key.Key); err != nil {
		t.Fatalf("GetByKey() error = %v, want the key untouched", err)
	}

	if err := repo.Delete(t.Context(), key.ID, owner.ID); err != nil {
		t.Fatalf("Delete() by the owner error = %v", err)
	}
	if err := repo.Delete(t.Context(), key.ID, owner.ID); !errors.Is(err, apikey.ErrNotFound) {
		t.Fatalf("second Delete() error = %v, want %v", err, apikey.ErrNotFound)
	}
	if keys, _ := repo.ListByUserID(t.Context(), owner.ID); len(keys) != 0 {
		t.Errorf("keys after delete = %d, want 0", len(keys))
	}
}

// The key string is what a request presents: two rows must never share one.
func TestApiKeyRepository_Create_RefusesADuplicateKey(t *testing.T) {
	pool := newDatabase(t)
	repo := NewApiKeyRepository(pool)
	owner := newUser(t, pool)
	key := newAPIKey(t, pool, owner.ID, "ci")

	duplicate := &apikey.ApiKey{UserID: owner.ID, Name: "copy", Key: key.Key, SecretHash: "x", IsActive: true}
	if err := repo.Create(t.Context(), duplicate); err == nil {
		t.Fatal("Create() stored a second row with the same key string")
	}
}

// Keys belong to their user: the schema removes them with the account.
func TestApiKeyRepository_KeysGoWithTheirUser(t *testing.T) {
	pool := newDatabase(t)
	owner := newUser(t, pool)
	key := newAPIKey(t, pool, owner.ID, "ci")

	if _, err := pool.Exec(t.Context(), "DELETE FROM users WHERE id = $1", owner.ID); err != nil {
		t.Fatalf("delete user: %v", err)
	}

	if _, err := NewApiKeyRepository(pool).GetByKey(t.Context(), key.Key); !errors.Is(err, apikey.ErrNotFound) {
		t.Fatalf("GetByKey() after the user was deleted error = %v, want %v", err, apikey.ErrNotFound)
	}
}
