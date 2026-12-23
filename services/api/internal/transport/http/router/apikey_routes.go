package router

import (
	"github.com/gin-gonic/gin"
)

// setupApiKeyRoutes sets up API key management routes.
func setupApiKeyRoutes(rg *gin.RouterGroup, deps *Dependencies) {
	apiKeys := rg.Group("/api-keys")
	apiKeys.Use(deps.AuthMiddleware)
	{
		apiKeys.POST("", deps.Handlers.ApiKey.Create)
		apiKeys.GET("", deps.Handlers.ApiKey.List)
		apiKeys.PUT("/:id/revoke", deps.Handlers.ApiKey.Revoke)
		apiKeys.DELETE("/:id", deps.Handlers.ApiKey.Delete)
	}
}
