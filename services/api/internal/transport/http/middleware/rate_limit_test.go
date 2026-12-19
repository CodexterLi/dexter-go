package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/http/response"
	"dexter/services/api/internal/config"

	"github.com/gin-gonic/gin"
)

// fakeRateLimiter counts requests per key in memory and never resets.
type fakeRateLimiter struct {
	mu     sync.Mutex
	counts map[string]int
	err    error
}

func (l *fakeRateLimiter) Allow(_ context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return false, 0, l.err
	}
	if l.counts == nil {
		l.counts = map[string]int{}
	}
	l.counts[key]++
	return l.counts[key] <= limit, window / 2, nil
}

func serveRateLimited(limiter RateLimiter, rule config.RateLimitRule, clientIP string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(RateLimit(limiter, "auth", rule, 0))
	r.GET("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = clientIP + ":4711"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestRateLimit_RejectsRequestsOverTheLimit(t *testing.T) {
	limiter := &fakeRateLimiter{}
	rule := config.RateLimitRule{Requests: 2, Window: 90 * time.Second}

	for i := range 2 {
		if w := serveRateLimited(limiter, rule, "203.0.113.7"); w.Code != http.StatusNoContent {
			t.Fatalf("request %d: status = %d, want 204", i+1, w.Code)
		}
	}

	w := serveRateLimited(limiter, rule, "203.0.113.7")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("request over the limit: status = %d, want 429", w.Code)
	}
	var body response.ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", w.Body, err)
	}
	if body.Error.Reason() != apperrors.ErrTooManyRequests.Reason || body.Error.Status != "RESOURCE_EXHAUSTED" {
		t.Errorf("error = %+v, want reason %s and status RESOURCE_EXHAUSTED", body.Error, apperrors.ErrTooManyRequests.Reason)
	}
	if got := w.Header().Get("Retry-After"); got != "45" {
		t.Errorf("Retry-After = %q, want the seconds left in the window (45)", got)
	}

	// The limit is per client: another address is not affected.
	if w := serveRateLimited(limiter, rule, "203.0.113.8"); w.Code != http.StatusNoContent {
		t.Errorf("another client: status = %d, want 204", w.Code)
	}
}

func TestRateLimit_RetryAfterIsAtLeastOneSecond(t *testing.T) {
	limiter := &fakeRateLimiter{}
	rule := config.RateLimitRule{Requests: 1, Window: 100 * time.Millisecond}
	serveRateLimited(limiter, rule, "203.0.113.7")

	w := serveRateLimited(limiter, rule, "203.0.113.7")

	if got := w.Header().Get("Retry-After"); got != "1" {
		t.Errorf("Retry-After = %q, want 1: a client told to wait 0 seconds retries at once", got)
	}
}

// An unreachable limiter must not turn into an outage of the API.
func TestRateLimit_FailsOpen(t *testing.T) {
	limiter := &fakeRateLimiter{err: errors.New("redis: connection refused")}

	w := serveRateLimited(limiter, config.RateLimitRule{Requests: 1, Window: time.Minute}, "203.0.113.7")

	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want the request let through (204)", w.Code)
	}
}

// hangingRateLimiter never answers: it blocks until the caller gives up, like
// a Redis that accepted the connection and then went silent.
type hangingRateLimiter struct{}

func (hangingRateLimiter) Allow(ctx context.Context, _ string, _ int, _ time.Duration) (bool, time.Duration, error) {
	<-ctx.Done()
	return false, 0, ctx.Err()
}

// TestRateLimit_HangingLimiterIsCutOff is a regression test: the limiter was
// called with the request context alone, so when Redis hung instead of
// refusing, every request waited for the socket timeout before failing open.
func TestRateLimit_HangingLimiterIsCutOff(t *testing.T) {
	tests := []struct {
		name    string
		timeout time.Duration
		want    time.Duration
	}{
		{name: "configured timeout", timeout: 50 * time.Millisecond, want: 50 * time.Millisecond},
		{name: "default when unset", timeout: 0, want: DefaultRateLimitTimeout},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				gin.SetMode(gin.TestMode)
				r := gin.New()
				r.Use(RateLimit(hangingRateLimiter{}, "api", config.RateLimitRule{Requests: 1, Window: time.Minute}, tt.timeout))
				r.GET("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })

				start := time.Now()
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))

				if w.Code != http.StatusNoContent {
					t.Fatalf("status = %d, want the request let through (204)", w.Code)
				}
				if waited := time.Since(start); waited != tt.want {
					t.Errorf("the request waited %v for the limiter, want %v", waited, tt.want)
				}
			})
		})
	}
}

func TestRateLimit_DisabledRules(t *testing.T) {
	tests := []struct {
		name    string
		limiter RateLimiter
		rule    config.RateLimitRule
	}{
		{name: "no limiter", limiter: nil, rule: config.RateLimitRule{Requests: 1, Window: time.Minute}},
		{name: "zero requests", limiter: &fakeRateLimiter{}, rule: config.RateLimitRule{Window: time.Minute}},
		{name: "zero window", limiter: &fakeRateLimiter{}, rule: config.RateLimitRule{Requests: 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for i := range 3 {
				if w := serveRateLimited(tt.limiter, tt.rule, "203.0.113.7"); w.Code != http.StatusNoContent {
					t.Fatalf("request %d: status = %d, want 204", i+1, w.Code)
				}
			}
		})
	}
}
