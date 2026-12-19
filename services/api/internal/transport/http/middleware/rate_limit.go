package middleware

import (
	"context"
	"math"
	"strconv"
	"time"

	"dexter/pkg/core/logger"
	"dexter/pkg/http/response"
	"dexter/services/api/internal/config"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// headerRetryAfter tells a limited client how many seconds to wait.
const headerRetryAfter = "Retry-After"

// DefaultRateLimitTimeout bounds one limiter call when rate_limit.timeout is not set.
const DefaultRateLimitTimeout = 200 * time.Millisecond

// RateLimiter counts requests. The bootstrap layer injects the implementation,
// so this package stays free of infrastructure imports.
type RateLimiter interface {
	// Allow counts one request for key and reports whether it is within limit
	// requests per window. retryAfter is how long until the window ends; it is
	// meaningful when the request is refused. Allow must return once ctx is
	// done: the middleware relies on it to bound the call.
	Allow(ctx context.Context, key string, limit int, window time.Duration) (allowed bool, retryAfter time.Duration, err error)
}

// RateLimit limits requests per client IP. name separates the counters of
// different rules, so the stricter limit of the sign-in endpoints does not eat
// into the general one.
//
// The client IP is Gin's ClientIP: behind a reverse proxy server.trusted_proxies
// must list the proxy, or every client shares the proxy's address and its one
// counter. When the limiter itself fails the request is let through: an
// unreachable Redis must not take the API down with it. timeout bounds the
// limiter call for the same reason (zero or less means DefaultRateLimitTimeout):
// a Redis that hangs instead of refusing would otherwise hold every request
// until the socket timeout.
func RateLimit(limiter RateLimiter, name string, rule config.RateLimitRule, timeout time.Duration) gin.HandlerFunc {
	if limiter == nil || rule.Requests <= 0 || rule.Window <= 0 {
		return func(c *gin.Context) { c.Next() }
	}
	if timeout <= 0 {
		timeout = DefaultRateLimitTimeout
	}

	return func(c *gin.Context) {
		key := name + ":" + c.ClientIP()
		ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
		allowed, retryAfter, err := limiter.Allow(ctx, key, rule.Requests, rule.Window)
		cancel()
		if err != nil {
			logger.Ctx(c.Request.Context()).Warn("Rate limiter unavailable; request allowed",
				zap.String("rule", name), zap.Error(err))
			c.Next()
			return
		}
		if !allowed {
			seconds := int(math.Ceil(retryAfter.Seconds()))
			c.Header(headerRetryAfter, strconv.Itoa(max(seconds, 1)))
			response.TooManyRequests(c, "too many requests, retry later")
			c.Abort()
			return
		}
		c.Next()
	}
}
