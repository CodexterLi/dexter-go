// Package redisstore holds the Redis-backed stores of the api service.
package redisstore

import (
	"context"
	"fmt"
	"time"
	"uuid"

	authDomain "dexter/services/api/internal/domain/auth"

	"github.com/redis/go-redis/v9"
)

// Fields of the session hash.
const (
	sessionFieldUserID        = "user_id"
	sessionFieldRefreshID     = "refresh_id"
	sessionFieldPrevRefreshID = "prev_refresh_id"
	sessionFieldRotatedAt     = "rotated_at"
)

// Outcomes of rotateSessionScript.
const (
	rotateGone    = 0
	rotateOK      = 1
	rotateReplay  = -1
	rotateResults = 2 // elements in the script's reply
)

// rotateSessionScript swaps the refresh ID of a session atomically, so two
// concurrent refreshes can never both rotate.
//
//	KEYS[1] session hash        KEYS[2] the user's session index
//	ARGV[1] presented refresh ID    ARGV[2] next refresh ID    ARGV[3] now (ms)
//	ARGV[4] ttl (ms)                ARGV[5] reuse grace (ms)   ARGV[6] session ID
//
// It returns {1, refresh ID to issue}, {0, ""} when the session is gone, or
// {-1, ""} after deleting a session whose old refresh token came back.
var rotateSessionScript = redis.NewScript(`
local s = redis.call('HMGET', KEYS[1], 'refresh_id', 'prev_refresh_id', 'rotated_at')
if not s[1] then
  return {0, ''}
end
if s[1] == ARGV[1] then
  redis.call('HSET', KEYS[1], 'refresh_id', ARGV[2], 'prev_refresh_id', ARGV[1], 'rotated_at', ARGV[3])
  redis.call('PEXPIRE', KEYS[1], ARGV[4])
  redis.call('ZADD', KEYS[2], tonumber(ARGV[3]) + tonumber(ARGV[4]), ARGV[6])
  redis.call('PEXPIRE', KEYS[2], ARGV[4])
  return {1, ARGV[2]}
end
if s[2] == ARGV[1] and s[3] and tonumber(ARGV[3]) - tonumber(s[3]) <= tonumber(ARGV[5]) then
  return {1, s[1]}
end
redis.call('DEL', KEYS[1])
redis.call('ZREM', KEYS[2], ARGV[6])
return {-1, ''}
`)

// deleteUserSessionsScript deletes every session listed in a user's index and
// the index itself in one step, so a session created meanwhile is either
// deleted too or survives with its index entry.
//
//	KEYS[1] the user's session index    ARGV[1] session key prefix
var deleteUserSessionsScript = redis.NewScript(`
local ids = redis.call('ZRANGE', KEYS[1], 0, -1)
for _, id in ipairs(ids) do
  redis.call('DEL', ARGV[1] .. id)
end
redis.call('DEL', KEYS[1])
return #ids
`)

// sessionStore is the Redis implementation of authDomain.SessionStore.
//
// A session is a hash that expires with the refresh token lifetime. Each user
// also has a sorted set of their session IDs scored by expiry time, which is
// what lets every session of one user be revoked at once.
type sessionStore struct {
	client *redis.Client
}

// NewSessionStore creates a Redis-backed session store.
func NewSessionStore(client *redis.Client) authDomain.SessionStore {
	return &sessionStore{client: client}
}

func sessionKey(id uuid.UUID) string {
	return fmt.Sprintf(authDomain.CacheKeySession, id)
}

func userSessionsKey(userID uuid.UUID) string {
	return fmt.Sprintf(authDomain.CacheKeyUserSessions, userID)
}

// Create implements authDomain.SessionStore.
func (s *sessionStore) Create(ctx context.Context, session *authDomain.Session, ttl time.Duration) error {
	now := time.Now()
	key, index := sessionKey(session.ID), userSessionsKey(session.UserID)

	pipe := s.client.TxPipeline()
	pipe.HSet(ctx, key, sessionFieldUserID, session.UserID.String(), sessionFieldRefreshID, session.RefreshID)
	pipe.PExpire(ctx, key, ttl)
	pipe.ZAdd(ctx, index, redis.Z{Score: float64(now.Add(ttl).UnixMilli()), Member: session.ID.String()})
	// Entries of sessions that expired on their own are dropped here, so the index stays small.
	pipe.ZRemRangeByScore(ctx, index, "-inf", fmt.Sprintf("(%d", now.UnixMilli()))
	pipe.PExpire(ctx, index, ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// Get implements authDomain.SessionStore.
func (s *sessionStore) Get(ctx context.Context, id uuid.UUID) (*authDomain.Session, error) {
	values, err := s.client.HMGet(ctx, sessionKey(id), sessionFieldUserID, sessionFieldRefreshID).Result()
	if err != nil {
		return nil, fmt.Errorf("get session: %w", err)
	}
	userText, _ := values[0].(string)
	refreshID, _ := values[1].(string)
	if userText == "" {
		return nil, authDomain.ErrSessionNotFound
	}

	userID, err := uuid.Parse(userText)
	if err != nil {
		return nil, fmt.Errorf("get session: stored user ID: %w", err)
	}
	return &authDomain.Session{ID: id, UserID: userID, RefreshID: refreshID}, nil
}

// Rotate implements authDomain.SessionStore.
func (s *sessionStore) Rotate(
	ctx context.Context, session *authDomain.Session, presented, next string, ttl time.Duration,
) (string, error) {
	reply, err := rotateSessionScript.Run(ctx, s.client,
		[]string{sessionKey(session.ID), userSessionsKey(session.UserID)},
		presented, next, time.Now().UnixMilli(), ttl.Milliseconds(),
		authDomain.RefreshReuseGrace.Milliseconds(), session.ID.String(),
	).Slice()
	if err != nil {
		return "", fmt.Errorf("rotate session: %w", err)
	}
	if len(reply) != rotateResults {
		return "", fmt.Errorf("rotate session: unexpected reply %v", reply)
	}

	outcome, _ := reply[0].(int64)
	current, _ := reply[1].(string)
	switch outcome {
	case rotateOK:
		return current, nil
	case rotateGone:
		return "", authDomain.ErrSessionNotFound
	case rotateReplay:
		return "", authDomain.ErrRefreshTokenReused
	default:
		return "", fmt.Errorf("rotate session: unexpected outcome %v", reply[0])
	}
}

// Delete implements authDomain.SessionStore.
func (s *sessionStore) Delete(ctx context.Context, userID, id uuid.UUID) error {
	pipe := s.client.TxPipeline()
	pipe.Del(ctx, sessionKey(id))
	pipe.ZRem(ctx, userSessionsKey(userID), id.String())
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteByUser implements authDomain.SessionStore.
func (s *sessionStore) DeleteByUser(ctx context.Context, userID uuid.UUID) (int, error) {
	count, err := deleteUserSessionsScript.Run(ctx, s.client,
		[]string{userSessionsKey(userID)}, authDomain.CacheKeySessionPrefix,
	).Int()
	if err != nil {
		return 0, fmt.Errorf("delete sessions of user: %w", err)
	}
	return count, nil
}
