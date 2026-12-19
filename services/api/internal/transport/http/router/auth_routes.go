package router

import (
	"github.com/gin-gonic/gin"
)

// setupAuthRoutes sets up authentication-related routes.
func setupAuthRoutes(rg *gin.RouterGroup, deps *Dependencies) {
	auth := rg.Group("/auth")
	{
		// The endpoints anyone can call to obtain tokens get the stricter limit.
		limited := rateLimit(deps, "auth", deps.Config.RateLimit.Auth)

		// Public routes - wallet login
		wallet := auth.Group("/wallet")
		{
			wallet.POST("/nonce", limited, deps.Handlers.Auth.GetWalletNonce) // Get signing nonce
			wallet.POST("/login", limited, deps.Handlers.Auth.WalletLogin)    // Wallet login
		}

		// Other public routes
		auth.POST("/logout", deps.Handlers.Auth.Logout)
		auth.POST("/refresh", limited, deps.Handlers.Auth.RefreshToken)

		// Routes that require authentication
		authProtected := auth.Group("")
		authProtected.Use(deps.AuthMiddleware)
		{
			authProtected.GET("/me", deps.Handlers.User.GetMe)              // Reuses UserHandler
			authProtected.POST("/logout-all", deps.Handlers.Auth.LogoutAll) // End every session of the user
		}
	}
}
