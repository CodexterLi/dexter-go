package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"
	"uuid"

	"dexter/pkg/infra/database"
	"dexter/services/api/internal/domain/user"
)

func TestUserRepository_Create_RoundTrips(t *testing.T) {
	pool := newDatabase(t)
	repo := NewUserRepository(pool)

	created := &user.User{WalletAddress: "0x00000000000000000000000000000000000000aa", IsActive: true}
	if err := repo.Create(t.Context(), created); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID == uuid.Nil() || created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatalf("Create() left the entity incomplete: %+v", created)
	}

	got, err := repo.GetByID(t.Context(), created.ID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if got.ID != created.ID || got.WalletAddress != created.WalletAddress || !got.IsActive {
		t.Errorf("GetByID() = %+v, want what was created: %+v", got, created)
	}
	if !got.CreatedAt.Equal(created.CreatedAt) || !got.UpdatedAt.Equal(created.UpdatedAt) {
		t.Errorf("timestamps = %v / %v, want those Create reported: %v / %v",
			got.CreatedAt, got.UpdatedAt, created.CreatedAt, created.UpdatedAt)
	}
	if got.LastLoginAt.Valid {
		t.Errorf("LastLoginAt = %v, want none before the first sign-in", got.LastLoginAt.Time)
	}
}

// The wallet address is stored lower-cased and looked up in any case.
func TestUserRepository_GetByWalletAddress_IgnoresCase(t *testing.T) {
	pool := newDatabase(t)
	repo := NewUserRepository(pool)
	created := &user.User{WalletAddress: "0x00000000000000000000000000000000000000ab", IsActive: true}
	if err := repo.Create(t.Context(), created); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	got, err := repo.GetByWalletAddress(t.Context(), strings.ToUpper(created.WalletAddress))
	if err != nil {
		t.Fatalf("GetByWalletAddress() error = %v", err)
	}
	if got.ID != created.ID {
		t.Errorf("GetByWalletAddress() found %s, want %s", got.ID, created.ID)
	}
}

// Storage errors reach the application as domain errors it can tell apart.
func TestUserRepository_DomainErrors(t *testing.T) {
	pool := newDatabase(t)
	repo := NewUserRepository(pool)
	existing := newUser(t, pool)

	t.Run("a wallet that is already registered", func(t *testing.T) {
		err := repo.Create(t.Context(), &user.User{WalletAddress: existing.WalletAddress, IsActive: true})
		if !errors.Is(err, user.ErrAlreadyExists) {
			t.Fatalf("Create() error = %v, want %v", err, user.ErrAlreadyExists)
		}
	})

	t.Run("an unknown ID", func(t *testing.T) {
		if _, err := repo.GetByID(t.Context(), uuid.NewV7()); !errors.Is(err, user.ErrNotFound) {
			t.Fatalf("GetByID() error = %v, want %v", err, user.ErrNotFound)
		}
	})

	t.Run("an unknown wallet", func(t *testing.T) {
		_, err := repo.GetByWalletAddress(t.Context(), "0x00000000000000000000000000000000000000ff")
		if !errors.Is(err, user.ErrNotFound) {
			t.Fatalf("GetByWalletAddress() error = %v, want %v", err, user.ErrNotFound)
		}
	})

	t.Run("updating a user that is gone", func(t *testing.T) {
		err := repo.Update(t.Context(), &user.User{ID: uuid.NewV7(), WalletAddress: "0x00000000000000000000000000000000000000fe"})
		if !errors.Is(err, user.ErrNotFound) {
			t.Fatalf("Update() error = %v, want %v", err, user.ErrNotFound)
		}
	})
}

func TestUserRepository_Update(t *testing.T) {
	pool := newDatabase(t)
	repo := NewUserRepository(pool)
	u := newUser(t, pool)

	before := u.UpdatedAt

	u.IsActive = false
	if err := repo.Update(t.Context(), u); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	got, err := repo.GetByID(t.Context(), u.ID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if got.IsActive {
		t.Error("the user is still active after being disabled")
	}
	// Only that it moved: created_at is the application's clock and the
	// trigger's updated_at the database's, so the two cannot be ordered.
	if got.UpdatedAt.Equal(before) {
		t.Errorf("UpdatedAt = %v, want the update to move it", got.UpdatedAt)
	}
}

func TestUserRepository_UpdateLastLogin(t *testing.T) {
	pool := newDatabase(t)
	repo := NewUserRepository(pool)
	u := newUser(t, pool)

	if err := repo.UpdateLastLogin(t.Context(), u.ID); err != nil {
		t.Fatalf("UpdateLastLogin() error = %v", err)
	}

	got, err := repo.GetByID(t.Context(), u.ID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if !got.LastLoginAt.Valid || got.LastLoginAt.Time.Before(u.CreatedAt) {
		t.Errorf("LastLoginAt = %+v, want a time after the user was created", got.LastLoginAt)
	}
}

// A repository writes through the transaction of the context, so a use case
// that fails later takes the write back with it.
func TestUserRepository_JoinsTheTransactionOfTheContext(t *testing.T) {
	pool := newDatabase(t)
	repo := NewUserRepository(pool)
	txManager := database.NewTxManager(&database.PostgresDB{Pool: pool})
	failure := errors.New("a later step failed")

	created := &user.User{WalletAddress: "0x00000000000000000000000000000000000000ac", IsActive: true}
	err := txManager.WithTx(t.Context(), func(ctx context.Context) error {
		if err := repo.Create(ctx, created); err != nil {
			return err
		}
		// Inside the transaction the user is there.
		if _, err := repo.GetByID(ctx, created.ID); err != nil {
			t.Errorf("GetByID() inside the transaction error = %v", err)
		}
		return failure
	})

	if !errors.Is(err, failure) {
		t.Fatalf("WithTx() error = %v, want the failure", err)
	}
	if _, err := repo.GetByID(t.Context(), created.ID); !errors.Is(err, user.ErrNotFound) {
		t.Errorf("GetByID() after the rollback error = %v, want %v", err, user.ErrNotFound)
	}
}
