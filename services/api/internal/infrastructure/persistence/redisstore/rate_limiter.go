package redisstore

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// rateLimitKey is the counter of one rate limit window; argument: the limiter key.
const rateLimitKey = "ratelimit:%s"

// rateLimitReply is the number of elements in countRequestScript's reply.
const rateLimitReply = 2

// countRequestScript counts a request in a fixed window: the first request
// starts the window, and the counter disappears when it ends. Incrementing and
// setting the expiry in one step means a counter can never be left without one.
//
//	KEYS[1] counter    ARGV[1] window (ms)
//
// It returns {count, ms until the window ends}.
var countRequestScript = redis.NewScript(`
local count = redis.call('INCR', KEYS[1])
local ttl = redis.call('PTTL', KEYS[1])
if count == 1 or ttl < 0 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
  ttl = tonumber(ARGV[1])
end
return {count, ttl}
`)

// RateLimiter is a fixed-window request counter in Redis, shared by every
// replica of the service. A fixed window allows up to twice the limit across
// a window boundary; that is acceptable for keeping floods and password
// guessing out, which is all it is for.
type RateLimiter struct {
	client *redis.Client
}

// NewRateLimiter creates a Redis-backed rate limiter.
func NewRateLimiter(client *redis.Client) *RateLimiter {
	return &RateLimiter{client: client}
}

// Allow counts one request for key and reports whether it is within limit
// requests per window, and how long until the window ends.
func (l *RateLimiter) Allow(
	ctx context.Context, key string, limit int, window time.Duration,
) (allowed bool, retryAfter time.Duration, err error) {
	reply, err := countRequestScript.Run(ctx, l.client,
		[]string{fmt.Sprintf(rateLimitKey, key)}, window.Milliseconds(),
	).Int64Slice()
	if err != nil {
		return false, 0, fmt.Errorf("count request: %w", err)
	}
	if len(reply) != rateLimitReply {
		return false, 0, fmt.Errorf("count request: unexpected reply %v", reply)
	}
	return reply[0] <= int64(limit), time.Duration(reply[1]) * time.Millisecond, nil
}
