package router

import (
	"github.com/gin-gonic/gin"
)

// setupPasskeyRoutes sets up passkey (WebAuthn) routes: managing one's own
// passkeys needs a session, signing in with one is public.
func setupPasskeyRoutes(rg *gin.RouterGroup, deps *Dependencies) {
	passkeys := rg.Group("/passkeys")
	passkeys.Use(deps.AuthMiddleware)
	{
		passkeys.POST("/registration/options", deps.Handlers.Passkey.BeginRegistration)
		passkeys.POST("", deps.Handlers.Passkey.FinishRegistration)
		passkeys.GET("", deps.Handlers.Passkey.List)
		passkeys.DELETE("/:id", deps.Handlers.Passkey.Delete)
	}

	// Signing in hands out tokens, so it gets the stricter rate limit.
	limited := rateLimit(deps, "auth", deps.Config.RateLimit.Auth)
	signIn := rg.Group("/auth/passkey")
	{
		signIn.POST("/options", limited, deps.Handlers.Passkey.BeginSignIn)
		signIn.POST("/login", limited, deps.Handlers.Passkey.FinishSignIn)
	}
}
