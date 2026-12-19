package middleware

import (
	"errors"
	"strings"

	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/http/response"
	"dexter/services/api/internal/constants"
	"dexter/services/api/internal/domain/user"

	"github.com/gin-gonic/gin"
)

// Auth is the authentication middleware.
// It extracts the access token from the cookie or Authorization header and
// delegates validation plus active-user loading to authenticate: the browser
// session service of application/session.
func Auth(authenticate BearerAuthenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Get the access token from the cookie
		accessToken, err := c.Cookie(constants.CookieAccessToken)

		// If not in the cookie, fall back to the Authorization header
		if err != nil || accessToken == "" {
			authHeader := c.GetHeader(constants.AuthorizationHeader)
			if authHeader == "" {
				response.Unauthorized(c, "missing authentication token")
				c.Abort()
				return
			}

			// Check the Bearer prefix
			if !strings.HasPrefix(authHeader, constants.BearerPrefix) {
				response.Unauthorized(c, "invalid authorization header format")
				c.Abort()
				return
			}

			accessToken = strings.TrimPrefix(authHeader, constants.BearerPrefix)
		}

		// Validate the token and load the active user via the application layer
		userEntity, err := authenticate(c.Request.Context(), accessToken)
		if err != nil {
			if message, ok := authFailureMessage(err); ok {
				response.Unauthorized(c, message)
			} else {
				// Not about the caller's credentials (for example the database is
				// unreachable): leave it to ErrorHandler as a 500. Answering 401 would
				// make clients drop a valid session during an outage.
				_ = c.Error(err)
			}
			c.Abort()
			return
		}

		// Store user info in the context (the wallet address is sufficient)
		c.Set(constants.ContextKeyWalletAddress, userEntity.WalletAddress)
		c.Set(constants.ContextKeyUserID, userEntity.ID)

		c.Next()
	}
}

// authFailureMessage maps authentication failures to client-facing messages.
// It reports false for errors that are not about the caller's credentials,
// which must not be answered with a 401.
func authFailureMessage(err error) (string, bool) {
	if errors.Is(err, apperrors.ErrUserInactive) {
		return "user is inactive", true
	}
	if errors.Is(err, user.ErrNotFound) {
		return "user not found", true
	}
	// Any other unauthenticated application error is a rejected token.
	if appErr, ok := errors.AsType[*apperrors.Error](err); ok && appErr.Status == apperrors.StatusUnauthenticated {
		return "invalid or expired token", true
	}
	return "", false
}

// RequireSuperuser is a middleware that requires superuser permission.
func RequireSuperuser() gin.HandlerFunc {
	return func(c *gin.Context) {
		isSuperuser, exists := c.Get(constants.ContextKeyIsSuperuser)
		if !exists || !isSuperuser.(bool) {
			response.Forbidden(c, "superuser permission required")
			c.Abort()
			return
		}
		c.Next()
	}
}
