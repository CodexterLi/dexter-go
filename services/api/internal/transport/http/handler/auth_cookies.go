package handler

import (
	"net/http"

	baseconfig "dexter/pkg/core/config"
	sessionApp "dexter/services/api/internal/application/session"
	"dexter/services/api/internal/constants"

	"github.com/gin-gonic/gin"
)

// AuthCookies writes and clears the HTTPOnly authentication cookies. It owns
// the transport-level cookie policy (domain, secure, SameSite) so the
// application layer stays free of HTTP concerns.
type AuthCookies struct {
	cfg *baseconfig.CookieConfig
}

// NewAuthCookies creates an AuthCookies helper from the cookie configuration.
func NewAuthCookies(cfg *baseconfig.CookieConfig) *AuthCookies {
	return &AuthCookies{cfg: cfg}
}

// Set writes the access/refresh token cookies onto the response, using the
// token lifetimes from the pair as cookie Max-Age values.
func (a *AuthCookies) Set(c *gin.Context, tokens *sessionApp.TokenPair) {
	c.SetSameSite(a.sameSiteMode())

	a.setCookie(c, constants.CookieAccessToken, tokens.AccessToken, int(tokens.AccessExpiresIn.Seconds()))
	a.setCookie(c, constants.CookieRefreshToken, tokens.RefreshToken, int(tokens.RefreshExpiresIn.Seconds()))
}

// Clear removes the authentication cookies.
func (a *AuthCookies) Clear(c *gin.Context) {
	a.setCookie(c, constants.CookieAccessToken, "", -1)
	a.setCookie(c, constants.CookieRefreshToken, "", -1)
}

// setCookie writes a single HTTPOnly cookie.
func (a *AuthCookies) setCookie(c *gin.Context, name, value string, maxAge int) {
	c.SetCookie(
		name,
		value,
		maxAge,
		"/",
		a.cfg.Domain,
		a.cfg.Secure,
		true, // HTTPOnly
	)
}

// sameSiteMode maps the configured SameSite string to an http.SameSite mode.
func (a *AuthCookies) sameSiteMode() http.SameSite {
	switch a.cfg.SameSite {
	case "strict":
		return http.SameSiteStrictMode
	case "none":
		return http.SameSiteNoneMode
	default:
		return http.SameSiteLaxMode
	}
}
