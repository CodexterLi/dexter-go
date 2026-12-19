package router

import (
	"github.com/gin-gonic/gin"
)

// setupUserRoutes sets up user-related routes.
func setupUserRoutes(rg *gin.RouterGroup, deps *Dependencies) {
	users := rg.Group("/users")
	users.Use(deps.AuthMiddleware)
	{
		users.GET("/me", deps.Handlers.User.GetMe)
		users.GET("/:id", deps.Handlers.User.GetByID)
	}
}
