package router

import (
	"net/http"

	"dexter/services/api/internal/config"
	"dexter/services/api/internal/transport/http/handler"
	"dexter/services/api/internal/transport/http/middleware"
	ws "dexter/services/api/internal/transport/websocket"

	"github.com/gin-gonic/gin"
)

// Handlers holds the HTTP handler dependencies used for route registration.
type Handlers struct {
	Health  *handler.HealthHandler
	Auth    *handler.AuthHandler
	User    *handler.UserHandler
	ApiKey  *handler.ApiKeyHandler
	Passkey *handler.PasskeyHandler
	JWKS    *handler.JWKSHandler
	// +scaffold:handlers (make new-domain adds the handler of a new domain above this line)
}

// Dependencies holds everything Setup needs to register routes. It is
// declared by the router package and populated by the bootstrap layer, so
// this package stays free of infrastructure imports.
type Dependencies struct {
	Config           *config.Config
	Handlers         *Handlers
	AuthMiddleware   gin.HandlerFunc
	WebSocketHandler *ws.Handler
	// RateLimiter counts requests for the rate_limit rules; nil disables them.
	RateLimiter middleware.RateLimiter
	// MCP is the Model Context Protocol endpoint; nil leaves it switched off.
	MCP *MCPEndpoint
}

// MCPEndpoint is the Model Context Protocol endpoint for AI agents and the
// authentication in front of it.
type MCPEndpoint struct {
	// Auth authenticates a request and stores the user ID in the Gin context.
	Auth gin.HandlerFunc
	// Handler serves the protocol. It expects the request context to carry the
	// user (transport/mcp.WithUserID).
	Handler http.Handler
	// OAuth serves the authorization server agents get their tokens from; nil
	// leaves it switched off, and the endpoint takes API keys only.
	OAuth *handler.OAuthHandler
}
