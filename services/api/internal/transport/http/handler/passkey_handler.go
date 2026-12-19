package handler

import (
	"dexter/pkg/core/validator"
	"dexter/pkg/http/response"
	passkeyApp "dexter/services/api/internal/application/passkey"
	authDTO "dexter/services/api/internal/transport/http/dto/auth"
	commonDTO "dexter/services/api/internal/transport/http/dto/common"
	passkeyDTO "dexter/services/api/internal/transport/http/dto/passkey"

	"github.com/gin-gonic/gin"
	"github.com/go-webauthn/webauthn/protocol"
)

// PasskeyHandler handles passkey (WebAuthn) registration and sign-in.
//
// Each ceremony takes two requests. The first returns the options the browser
// passes to navigator.credentials.create() or .get(); the second posts back
// the credential the browser got, as its toJSON() output.
type PasskeyHandler struct {
	passkeys *passkeyApp.UseCase
	cookies  *AuthCookies
}

// NewPasskeyHandler creates a PasskeyHandler instance.
func NewPasskeyHandler(passkeys *passkeyApp.UseCase, cookies *AuthCookies) *PasskeyHandler {
	return &PasskeyHandler{passkeys: passkeys, cookies: cookies}
}

// BeginRegistration returns the options for creating a passkey for the current user.
func (h *PasskeyHandler) BeginRegistration(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		return
	}

	options, err := h.passkeys.BeginRegistration(c.Request.Context(), userID)
	if err != nil {
		_ = c.Error(err)
		return
	}
	response.OK(c, options)
}

// FinishRegistration verifies the created credential and stores the passkey.
func (h *PasskeyHandler) FinishRegistration(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		return
	}

	var req passkeyDTO.RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, validator.FormatValidationError(err))
		return
	}
	credential, err := protocol.ParseCredentialCreationResponseBytes(req.Credential)
	if err != nil {
		response.BadRequest(c, "credential is not a WebAuthn registration response")
		return
	}

	created, err := h.passkeys.FinishRegistration(c.Request.Context(), userID, req.Name, credential)
	if err != nil {
		_ = c.Error(err)
		return
	}
	response.Created(c, passkeyDTO.ToResponse(created))
}

// List returns the passkeys of the current user.
func (h *PasskeyHandler) List(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		return
	}

	passkeys, err := h.passkeys.List(c.Request.Context(), userID)
	if err != nil {
		_ = c.Error(err)
		return
	}

	resp := make([]passkeyDTO.Response, 0, len(passkeys))
	for _, p := range passkeys {
		resp = append(resp, passkeyDTO.ToResponse(p))
	}
	response.OK(c, resp)
}

// Delete removes one of the current user's passkeys.
func (h *PasskeyHandler) Delete(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		return
	}

	var param commonDTO.IDParam
	if err := c.ShouldBindUri(&param); err != nil {
		response.BadRequest(c, "invalid passkey id")
		return
	}

	if err := h.passkeys.Delete(c.Request.Context(), userID, param.ID); err != nil {
		_ = c.Error(err)
		return
	}
	response.NoContent(c)
}

// BeginSignIn returns the options for signing in with a passkey.
func (h *PasskeyHandler) BeginSignIn(c *gin.Context) {
	options, err := h.passkeys.BeginSignIn(c.Request.Context())
	if err != nil {
		_ = c.Error(err)
		return
	}
	response.OK(c, options)
}

// FinishSignIn verifies the passkey assertion and logs its user in.
func (h *PasskeyHandler) FinishSignIn(c *gin.Context) {
	var req passkeyDTO.SignInRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, validator.FormatValidationError(err))
		return
	}
	credential, err := protocol.ParseCredentialRequestResponseBytes(req.Credential)
	if err != nil {
		response.BadRequest(c, "credential is not a WebAuthn authentication response")
		return
	}

	u, tokens, err := h.passkeys.FinishSignIn(c.Request.Context(), credential)
	if err != nil {
		_ = c.Error(err)
		return
	}

	// Set HTTPOnly cookies
	h.cookies.Set(c, tokens)

	var loginResp authDTO.LoginResponse
	loginResp.User.ID = u.ID.String()
	loginResp.User.WalletAddress = u.WalletAddress
	response.OK(c, loginResp)
}
