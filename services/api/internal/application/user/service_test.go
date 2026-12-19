package user

import (
	"fmt"
	"strconv"
	"testing"

	"dexter/pkg/infra/database"
	"dexter/services/api/internal/domain/user"
	"dexter/services/api/internal/testkit"

	"github.com/alicebob/miniredis/v2"
)

// newService returns a user service over an in-memory repository and Redis.
func newService(t *testing.T) (Service, *testkit.UserRepository, *miniredis.Miniredis, *database.RedisClient) {
	t.Helper()

	server := miniredis.RunT(t)
	port, err := strconv.Atoi(server.Port())
	if err != nil {
		t.Fatalf("miniredis port %q: %v", server.Port(), err)
	}
	redis, err := database.NewRedisClient(&database.RedisConfig{
		Host: server.Host(), Port: port, Protocol: 2, DisableIdentity: true,
	})
	if err != nil {
		t.Fatalf("NewRedisClient() error = %v", err)
	}
	t.Cleanup(func() { _ = redis.Close() })

	users := testkit.NewUserRepository()
	return NewService(users, redis), users, server, redis
}

// TestService_RecordLogin_DropsTheCachedUser guards the user cache against
// going stale on sign-in. Nothing used to invalidate it, so for up to
// CacheTTLUser the user endpoints answered with the last-login time of the
// sign-in before.
func TestService_RecordLogin_DropsTheCachedUser(t *testing.T) {
	svc, users, server, redis := newService(t)
	ctx := t.Context()

	u := &user.User{WalletAddress: testkit.NewWalletAddress(), IsActive: true}
	if err := users.Create(ctx, u); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// What a read before the sign-in left behind: a copy without a login time.
	key := fmt.Sprintf(user.CacheKeyUser, u.ID)
	if err := redis.SetJSON(ctx, key, u, user.CacheTTLUser); err != nil {
		t.Fatalf("SetJSON() error = %v", err)
	}

	if err := svc.RecordLogin(ctx, u.ID); err != nil {
		t.Fatalf("RecordLogin() error = %v", err)
	}

	if server.Exists(key) {
		t.Error("the cached user survived RecordLogin, want it dropped so the next read is fresh")
	}
	stored, err := users.GetByID(ctx, u.ID)
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if !stored.LastLoginAt.Valid {
		t.Error("RecordLogin() left the last-login time unset")
	}
}
