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
		passkeys.POST("/registration/options", deps.Handlers.Passkey.BeginRegistration) // Options for creating a passkey
		passkeys.POST("", deps.Handlers.Passkey.FinishRegistration)                     // Register the created passkey
		passkeys.GET("", deps.Handlers.Passkey.List)                                    // List
		passkeys.DELETE("/:id", deps.Handlers.Passkey.Delete)                           // Delete
	}

	// Signing in hands out tokens, so it gets the stricter rate limit.
	limited := rateLimit(deps, "auth", deps.Config.RateLimit.Auth)
	signIn := rg.Group("/auth/passkey")
	{
		signIn.POST("/options", limited, deps.Handlers.Passkey.BeginSignIn) // Options for signing in
		signIn.POST("/login", limited, deps.Handlers.Passkey.FinishSignIn)  // Sign in
	}
}
