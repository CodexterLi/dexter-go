package handler

import (
	pkgjwt "dexter/pkg/auth/jwt"
	"dexter/pkg/http/response"

	"github.com/gin-gonic/gin"
)

// jwksCacheControl lets verifiers and proxies cache the key set briefly, so a
// rotated key becomes visible within minutes.
const jwksCacheControl = "public, max-age=300"

// JWKSHandler publishes the public keys tokens are verified with, so other
// services can check a token without sharing a secret or calling back.
type JWKSHandler struct {
	verifier *pkgjwt.Verifier
}

// NewJWKSHandler creates a JWKSHandler instance.
func NewJWKSHandler(verifier *pkgjwt.Verifier) *JWKSHandler {
	return &JWKSHandler{verifier: verifier}
}

// Get returns the JWK Set. It only ever contains public keys.
func (h *JWKSHandler) Get(c *gin.Context) {
	c.Header("Cache-Control", jwksCacheControl)
	response.OK(c, h.verifier.JWKS())
}
