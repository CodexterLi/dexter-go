package handler

import (
	"dexter/pkg/http/response"
	"dexter/services/api/internal/application/user"
	commonDTO "dexter/services/api/internal/transport/http/dto/common"
	userDTO "dexter/services/api/internal/transport/http/dto/user"

	"github.com/gin-gonic/gin"
)

// UserHandler handles user-related HTTP requests.
type UserHandler struct {
	userService user.Service
}

// NewUserHandler creates a UserHandler instance.
func NewUserHandler(userService user.Service) *UserHandler {
	return &UserHandler{
		userService: userService,
	}
}

// GetMe returns the current user's info.
func (h *UserHandler) GetMe(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		return
	}

	u, err := h.userService.GetByID(c.Request.Context(), userID)
	if err != nil {
		_ = c.Error(err)
		return
	}

	response.OK(c, userDTO.ToResponse(u))
}

// GetByID returns the user with the given ID.
func (h *UserHandler) GetByID(c *gin.Context) {
	var param commonDTO.IDParam
	if err := c.ShouldBindUri(&param); err != nil {
		response.BadRequest(c, "invalid user id")
		return
	}

	u, err := h.userService.GetByID(c.Request.Context(), param.ID)
	if err != nil {
		_ = c.Error(err)
		return
	}

	response.OK(c, userDTO.ToResponse(u))
}
