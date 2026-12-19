package postgres

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"
	"uuid"

	"dexter/services/api/internal/domain/passkey"

	"github.com/jackc/pgx/v5/pgxpool"
)

// newPasskey stores a passkey of the given user with a credential ID of its own.
func newPasskey(t *testing.T, pool *pgxpool.Pool, userID uuid.UUID, name string) *passkey.Passkey {
	t.Helper()

	credentialID := uuid.NewV7()
	p := &passkey.Passkey{
		UserID:       userID,
		Name:         name,
		CredentialID: credentialID[:],
		Record:       []byte(`{"publicKey":"cHVibGlj","authenticator":{"signCount":0}}`),
	}
	if err := NewPasskeyRepository(pool).Create(t.Context(), p); err != nil {
		t.Fatalf("create passkey: %v", err)
	}
	return p
}

// sameJSON reports whether two documents say the same thing. The record is
// stored as JSONB, which keeps its meaning but not its spelling: key order and
// spacing may come back different.
func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()

	var left, right any
	if err := json.Unmarshal(a, &left); err != nil {
		t.Fatalf("decode %s: %v", a, err)
	}
	if err := json.Unmarshal(b, &right); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	return reflect.DeepEqual(left, right)
}

func TestPasskeyRepository_Create_RoundTrips(t *testing.T) {
	pool := newDatabase(t)
	repo := NewPasskeyRepository(pool)
	owner := newUser(t, pool)

	created := newPasskey(t, pool, owner.ID, "MacBook")
	if created.ID == uuid.Nil() || created.CreatedAt.IsZero() {
		t.Fatalf("Create() left the entity incomplete: %+v", created)
	}

	got, err := repo.GetByCredentialID(t.Context(), created.CredentialID)
	if err != nil {
		t.Fatalf("GetByCredentialID() error = %v", err)
	}
	if got.ID != created.ID || got.UserID != owner.ID || got.Name != "MacBook" {
		t.Errorf("GetByCredentialID() = %+v, want what was created: %+v", got, created)
	}
	if !sameJSON(t, got.Record, created.Record) {
		t.Errorf("Record = %s, want the stored document %s", got.Record, created.Record)
	}
	if got.LastUsedAt.Valid {
		t.Errorf("LastUsedAt = %v, want none before the first sign-in", got.LastUsedAt.Time)
	}
}

func TestPasskeyRepository_DomainErrors(t *testing.T) {
	pool := newDatabase(t)
	repo := NewPasskeyRepository(pool)
	owner, other := newUser(t, pool), newUser(t, pool)
	existing := newPasskey(t, pool, owner.ID, "first")

	t.Run("a credential that is already registered, even to another user", func(t *testing.T) {
		duplicate := &passkey.Passkey{
			UserID: other.ID, Name: "copy", CredentialID: existing.CredentialID, Record: []byte(`{}`),
		}
		if err := repo.Create(t.Context(), duplicate); !errors.Is(err, passkey.ErrAlreadyExists) {
			t.Fatalf("Create() error = %v, want %v", err, passkey.ErrAlreadyExists)
		}
	})

	t.Run("an unknown credential", func(t *testing.T) {
		if _, err := repo.GetByCredentialID(t.Context(), []byte("nobody")); !errors.Is(err, passkey.ErrNotFound) {
			t.Fatalf("GetByCredentialID() error = %v, want %v", err, passkey.ErrNotFound)
		}
	})

	t.Run("recording the use of a passkey that is gone", func(t *testing.T) {
		err := repo.UpdateUsage(t.Context(), uuid.NewV7(), []byte(`{}`), time.Now())
		if !errors.Is(err, passkey.ErrNotFound) {
			t.Fatalf("UpdateUsage() error = %v, want %v", err, passkey.ErrNotFound)
		}
	})
}

func TestPasskeyRepository_ListByUserID(t *testing.T) {
	pool := newDatabase(t)
	repo := NewPasskeyRepository(pool)
	owner, other := newUser(t, pool), newUser(t, pool)

	// A user without passkeys gets an empty list, not nil: handlers send it as [].
	empty, err := repo.ListByUserID(t.Context(), owner.ID)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("ListByUserID() without passkeys = %v, %v, want an empty list", empty, err)
	}

	first := newPasskey(t, pool, owner.ID, "first")
	second := newPasskey(t, pool, owner.ID, "second")
	newPasskey(t, pool, other.ID, "someone else's")

	passkeys, err := repo.ListByUserID(t.Context(), owner.ID)
	if err != nil {
		t.Fatalf("ListByUserID() error = %v", err)
	}
	if len(passkeys) != 2 || passkeys[0].ID != second.ID || passkeys[1].ID != first.ID {
		t.Fatalf("ListByUserID() = %d passkeys, want the user's two with the newest first", len(passkeys))
	}
}

// A sign-in moves the signature counter: the record is replaced and the time kept.
func TestPasskeyRepository_UpdateUsage(t *testing.T) {
	pool := newDatabase(t)
	repo := NewPasskeyRepository(pool)
	p := newPasskey(t, pool, newUser(t, pool).ID, "MacBook")
	record := []byte(`{"publicKey":"cHVibGlj","authenticator":{"signCount":7}}`)
	usedAt := time.Now().Truncate(time.Microsecond)

	if err := repo.UpdateUsage(t.Context(), p.ID, record, usedAt); err != nil {
		t.Fatalf("UpdateUsage() error = %v", err)
	}

	got, err := repo.GetByCredentialID(t.Context(), p.CredentialID)
	if err != nil {
		t.Fatalf("GetByCredentialID() error = %v", err)
	}
	if !sameJSON(t, got.Record, record) {
		t.Errorf("Record = %s, want the new one %s", got.Record, record)
	}
	if !got.LastUsedAt.Valid || !got.LastUsedAt.Time.Equal(usedAt) {
		t.Errorf("LastUsedAt = %+v, want %v", got.LastUsedAt, usedAt)
	}
}

func TestPasskeyRepository_OnlyTheOwnerDeletes(t *testing.T) {
	pool := newDatabase(t)
	repo := NewPasskeyRepository(pool)
	owner, other := newUser(t, pool), newUser(t, pool)
	p := newPasskey(t, pool, owner.ID, "MacBook")

	if err := repo.Delete(t.Context(), p.ID, other.ID); !errors.Is(err, passkey.ErrNotFound) {
		t.Fatalf("Delete() by another user error = %v, want %v", err, passkey.ErrNotFound)
	}
	if _, err := repo.GetByCredentialID(t.Context(), p.CredentialID); err != nil {
		t.Fatalf("GetByCredentialID() error = %v, want the passkey untouched", err)
	}

	if err := repo.Delete(t.Context(), p.ID, owner.ID); err != nil {
		t.Fatalf("Delete() by the owner error = %v", err)
	}
	if _, err := repo.GetByCredentialID(t.Context(), p.CredentialID); !errors.Is(err, passkey.ErrNotFound) {
		t.Fatalf("GetByCredentialID() after delete error = %v, want %v", err, passkey.ErrNotFound)
	}
}
