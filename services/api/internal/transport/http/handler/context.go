package handler

import (
	"uuid"

	"dexter/pkg/http/response"
	"dexter/services/api/internal/constants"

	"github.com/gin-gonic/gin"
)

// currentUserID returns the authenticated user's ID that the auth middleware
// stored in the Gin context. When the request carries no authenticated user it
// writes a 401 response and reports false, so callers can simply return.
func currentUserID(c *gin.Context) (uuid.UUID, bool) {
	value, _ := c.Get(constants.ContextKeyUserID)
	userID, ok := value.(uuid.UUID)
	if !ok {
		response.Unauthorized(c, "unauthorized")
		return uuid.Nil(), false
	}
	return userID, true
}
