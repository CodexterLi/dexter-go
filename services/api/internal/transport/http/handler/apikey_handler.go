package handler

import (
	"time"

	"dexter/pkg/core/validator"
	"dexter/pkg/http/response"
	apikeyService "dexter/services/api/internal/application/apikey"
	dto "dexter/services/api/internal/transport/http/dto/apikey"
	commonDTO "dexter/services/api/internal/transport/http/dto/common"

	"github.com/gin-gonic/gin"
)

// ApiKeyHandler handles API key management HTTP requests.
type ApiKeyHandler struct {
	akService apikeyService.Service
}

// NewApiKeyHandler creates an ApiKeyHandler instance.
func NewApiKeyHandler(akService apikeyService.Service) *ApiKeyHandler {
	return &ApiKeyHandler{akService: akService}
}

// Create creates an API key.
func (h *ApiKeyHandler) Create(c *gin.Context) {
	var req dto.CreateApiKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, validator.FormatValidationError(err))
		return
	}

	userID, ok := currentUserID(c)
	if !ok {
		return
	}

	var expiresIn *time.Duration
	if req.ExpiresIn != nil {
		d := time.Duration(*req.ExpiresIn) * time.Second
		expiresIn = &d
	}

	ak, secret, err := h.akService.Create(c.Request.Context(), userID, req.Name, expiresIn)
	if err != nil {
		_ = c.Error(err)
		return
	}

	resp := dto.CreateApiKeyResponse{
		ID:        ak.ID.String(),
		Name:      ak.Name,
		Key:       ak.Key,
		Secret:    secret,
		CreatedAt: ak.CreatedAt,
	}
	if ak.ExpiresAt.Valid {
		resp.ExpiresAt = &ak.ExpiresAt.Time
	}

	response.Created(c, resp)
}

// List returns all API keys of the current user.
func (h *ApiKeyHandler) List(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		return
	}

	keys, err := h.akService.List(c.Request.Context(), userID)
	if err != nil {
		_ = c.Error(err)
		return
	}

	// Not a nil slice: a user without keys must get [] rather than null.
	items := make([]dto.ApiKeyResponse, 0, len(keys))
	for _, ak := range keys {
		item := dto.ApiKeyResponse{
			ID:        ak.ID.String(),
			Name:      ak.Name,
			Key:       ak.Key,
			IsActive:  ak.IsActive,
			CreatedAt: ak.CreatedAt,
		}
		if ak.ExpiresAt.Valid {
			item.ExpiresAt = &ak.ExpiresAt.Time
		}
		if ak.LastUsedAt.Valid {
			item.LastUsedAt = &ak.LastUsedAt.Time
		}
		items = append(items, item)
	}

	response.OK(c, items)
}

// Revoke revokes an API key.
func (h *ApiKeyHandler) Revoke(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		return
	}

	var param commonDTO.IDParam
	if err := c.ShouldBindUri(&param); err != nil {
		response.BadRequest(c, "invalid api key id")
		return
	}

	if err := h.akService.Revoke(c.Request.Context(), param.ID, userID); err != nil {
		_ = c.Error(err)
		return
	}

	response.NoContent(c)
}

// Delete deletes an API key.
func (h *ApiKeyHandler) Delete(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		return
	}

	var param commonDTO.IDParam
	if err := c.ShouldBindUri(&param); err != nil {
		response.BadRequest(c, "invalid api key id")
		return
	}

	if err := h.akService.Delete(c.Request.Context(), param.ID, userID); err != nil {
		_ = c.Error(err)
		return
	}

	response.NoContent(c)
}
