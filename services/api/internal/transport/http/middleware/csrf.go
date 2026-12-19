package middleware

import (
	"fmt"
	"net/http"

	"dexter/pkg/http/response"

	"github.com/gin-gonic/gin"
)

// corsWildcardOrigin is the CORS wildcard entry. It is never treated as a
// trusted origin for state-changing requests.
const corsWildcardOrigin = "*"

// CrossOriginProtection rejects non-safe (state-changing) cross-origin browser
// requests, protecting the cookie-based session against CSRF. It is built on
// net/http.CrossOriginProtection, which classifies requests with the
// Sec-Fetch-Site header and falls back to comparing Origin with Host.
//
// GET, HEAD and OPTIONS are always allowed, and requests carrying neither
// Sec-Fetch-Site nor Origin (servers, CLIs, API-key clients) pass through.
//
// trustedOrigins lists the origins ("scheme://host[:port]") allowed to send
// state-changing requests from another origin; pass the CORS allow-list. The
// CORS wildcard "*" is skipped, because letting every origin send credentialed
// writes would defeat the protection.
func CrossOriginProtection(trustedOrigins []string) (gin.HandlerFunc, error) {
	protection := http.NewCrossOriginProtection()
	for _, origin := range trustedOrigins {
		if origin == corsWildcardOrigin {
			continue
		}
		if err := protection.AddTrustedOrigin(origin); err != nil {
			return nil, fmt.Errorf("invalid trusted origin %q: %w", origin, err)
		}
	}

	return func(c *gin.Context) {
		if err := protection.Check(c.Request); err != nil {
			response.Forbidden(c, "cross-origin request rejected")
			c.Abort()
			return
		}
		c.Next()
	}, nil
}
