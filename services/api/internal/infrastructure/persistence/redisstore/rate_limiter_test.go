package redisstore

import (
	"testing"
	"time"
)

func TestRateLimiter_FixedWindow(t *testing.T) {
	server, client := newTestRedis(t)
	limiter := NewRateLimiter(client)
	const (
		limit  = 3
		window = time.Minute
	)

	// 1. Up to the limit, requests pass.
	for i := range limit {
		allowed, _, err := limiter.Allow(t.Context(), "auth:203.0.113.7", limit, window)
		if err != nil || !allowed {
			t.Fatalf("request %d: Allow() = %v, %v, want allowed", i+1, allowed, err)
		}
	}

	// 2. The next one is refused and told when the window ends.
	server.FastForward(20 * time.Second)
	allowed, retryAfter, err := limiter.Allow(t.Context(), "auth:203.0.113.7", limit, window)
	if err != nil || allowed {
		t.Fatalf("request over the limit: Allow() = %v, %v, want refused", allowed, err)
	}
	if retryAfter != 40*time.Second {
		t.Errorf("retryAfter = %v, want the 40s left in the window", retryAfter)
	}

	// 3. Another key has its own counter.
	if allowed, _, err := limiter.Allow(t.Context(), "auth:203.0.113.8", limit, window); err != nil || !allowed {
		t.Errorf("another key: Allow() = %v, %v, want allowed", allowed, err)
	}

	// 4. A new window starts once the first has ended.
	server.FastForward(41 * time.Second)
	if allowed, _, err := limiter.Allow(t.Context(), "auth:203.0.113.7", limit, window); err != nil || !allowed {
		t.Errorf("after the window: Allow() = %v, %v, want allowed", allowed, err)
	}
}

// A counter without an expiry would lock a client out for good.
func TestRateLimiter_RepairsACounterWithoutExpiry(t *testing.T) {
	server, client := newTestRedis(t)
	limiter := NewRateLimiter(client)
	if err := client.Set(t.Context(), "ratelimit:auth:203.0.113.7", 99, 0).Err(); err != nil {
		t.Fatalf("Set() error = %v", err)
	}

	if _, _, err := limiter.Allow(t.Context(), "auth:203.0.113.7", 3, time.Minute); err != nil {
		t.Fatalf("Allow() error = %v", err)
	}

	if ttl := server.TTL("ratelimit:auth:203.0.113.7"); ttl != time.Minute {
		t.Errorf("counter TTL = %v, want it set to the window (1m)", ttl)
	}
}
