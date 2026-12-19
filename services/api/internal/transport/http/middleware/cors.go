package middleware

import (
	"strings"

	baseconfig "dexter/pkg/core/config"
	"dexter/pkg/http/httputil"

	"github.com/gin-gonic/gin"
)

// exposedHeaders are the response headers cross-origin scripts may read: the
// request ID, to quote in error reports, and how long a rate-limited client
// has to wait. Browsers hide every header not listed here.
const exposedHeaders = httputil.HeaderRequestID + ", " + headerRetryAfter

// CORS is the cross-origin resource sharing middleware.
func CORS(cfg *baseconfig.CORSConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		origin := c.Request.Header.Get("Origin")

		// Check whether the origin is allowed
		allowed := false
		for _, allowedOrigin := range cfg.AllowedOrigins {
			if allowedOrigin == "*" || allowedOrigin == origin {
				allowed = true
				break
			}
		}

		if allowed {
			c.Writer.Header().Set("Access-Control-Allow-Origin", origin)
		}

		if cfg.AllowCredentials {
			c.Writer.Header().Set("Access-Control-Allow-Credentials", "true")
		}

		c.Writer.Header().Set("Access-Control-Allow-Methods", strings.Join(cfg.AllowedMethods, ", "))
		c.Writer.Header().Set("Access-Control-Allow-Headers", strings.Join(cfg.AllowedHeaders, ", "))
		c.Writer.Header().Set("Access-Control-Max-Age", "86400")
		c.Writer.Header().Set("Access-Control-Expose-Headers", exposedHeaders)

		// Handle preflight requests
		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}

		c.Next()
	}
}
