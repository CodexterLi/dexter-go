package handler

import (
	"strings"

	"dexter/pkg/core/logger"
	"dexter/pkg/core/validator"
	"dexter/pkg/http/response"
	sessionApp "dexter/services/api/internal/application/session"
	walletApp "dexter/services/api/internal/application/wallet"
	"dexter/services/api/internal/constants"
	authDTO "dexter/services/api/internal/transport/http/dto/auth"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

type messageResponse struct {
	Message string `json:"message"`
}

// AuthHandler handles authentication-related HTTP requests: signing in with
// a wallet, and continuing or ending the session that results.
type AuthHandler struct {
	walletLogin *walletApp.UseCase
	sessions    sessionApp.Service
	cookies     *AuthCookies
}

// NewAuthHandler creates an AuthHandler instance.
func NewAuthHandler(walletLogin *walletApp.UseCase, sessions sessionApp.Service, cookies *AuthCookies) *AuthHandler {
	return &AuthHandler{
		walletLogin: walletLogin,
		sessions:    sessions,
		cookies:     cookies,
	}
}

// GetWalletNonce returns a nonce for wallet signing.
func (h *AuthHandler) GetWalletNonce(c *gin.Context) {
	var req authDTO.WalletNonceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, validator.FormatValidationError(err))
		return
	}

	nonce, message, err := h.walletLogin.GetNonce(c.Request.Context(), req.WalletAddress)
	if err != nil {
		_ = c.Error(err)
		return
	}

	// The client signs message exactly as returned and sends both back to the login endpoint.
	response.OK(c, authDTO.WalletNonceResponse{
		Nonce:   nonce,
		Message: message,
	})
}

// WalletLogin authenticates a user via wallet signature.
func (h *AuthHandler) WalletLogin(c *gin.Context) {
	var req authDTO.WalletLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		logger.Warn("Wallet login validation failed",
			zap.String("error", err.Error()))
		response.BadRequest(c, validator.FormatValidationError(err))
		return
	}

	logger.Info(logger.BuildLogBox("API Request: WalletLogin", map[string]any{
		"wallet_address": req.WalletAddress,
	}))

	u, tokens, err := h.walletLogin.Login(c.Request.Context(), req.WalletAddress, req.Signature, req.Message)
	if err != nil {
		logger.Error(logger.BuildLogBox("API Response: WalletLogin", map[string]any{
			"error":          err,
			"wallet_address": req.WalletAddress,
		}, logger.WithLogBoxStatus(false)))
		_ = c.Error(err)
		return
	}

	// Set HTTPOnly cookies
	h.cookies.Set(c, tokens)

	logger.Info(logger.BuildLogBox("API Response: WalletLogin", map[string]any{
		"user_id":        u.ID,
		"wallet_address": u.WalletAddress,
	}, logger.WithLogBoxStatus(true)))

	// Build the login response
	var loginResp authDTO.LoginResponse
	loginResp.User.ID = u.ID.String()
	loginResp.User.WalletAddress = u.WalletAddress

	response.OK(c, loginResp)
}

// Logout ends the session of the presented tokens and clears the cookies.
// It needs no valid token: a client whose tokens expired can still log out.
func (h *AuthHandler) Logout(c *gin.Context) {
	accessToken, _ := c.Cookie(constants.CookieAccessToken)
	refreshToken, _ := c.Cookie(constants.CookieRefreshToken)
	if accessToken == "" {
		accessToken, _ = strings.CutPrefix(c.GetHeader(constants.AuthorizationHeader), constants.BearerPrefix)
	}

	// The cookies go whatever happens next: the browser must stop presenting them.
	h.cookies.Clear(c)

	if err := h.sessions.Logout(c.Request.Context(), accessToken, refreshToken); err != nil {
		_ = c.Error(err)
		return
	}
	response.OK(c, messageResponse{Message: "logout successful"})
}

// LogoutAll ends every session of the current user, on every device.
func (h *AuthHandler) LogoutAll(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		return
	}

	if err := h.sessions.RevokeAll(c.Request.Context(), userID); err != nil {
		_ = c.Error(err)
		return
	}

	h.cookies.Clear(c)
	response.OK(c, messageResponse{Message: "logged out of all sessions"})
}

// RefreshToken refreshes the auth tokens.
func (h *AuthHandler) RefreshToken(c *gin.Context) {
	refreshToken, err := c.Cookie(constants.CookieRefreshToken)
	if err != nil {
		response.Unauthorized(c, "missing refresh token")
		return
	}

	tokens, err := h.sessions.Refresh(c.Request.Context(), refreshToken)
	if err != nil {
		_ = c.Error(err)
		return
	}

	h.cookies.Set(c, tokens)
	response.OK(c, messageResponse{Message: "tokens refreshed successfully"})
}
