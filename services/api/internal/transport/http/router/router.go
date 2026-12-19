package router

import (
	"fmt"
	"net/http"
	"strings"
	"uuid"

	pkgjwt "dexter/pkg/auth/jwt"
	"dexter/pkg/core/validator"
	"dexter/pkg/http/response"
	"dexter/services/api/internal/config"
	"dexter/services/api/internal/constants"
	"dexter/services/api/internal/transport/http/handler"
	"dexter/services/api/internal/transport/http/middleware"
	mcptransport "dexter/services/api/internal/transport/mcp"

	"github.com/gin-gonic/gin"
)

type rootResponse struct {
	Message string `json:"message"`
	Version string `json:"version"`
}

// Setup configures and returns the main router.
func Setup(deps *Dependencies) *gin.Engine {
	// Set the Gin mode
	gin.SetMode(deps.Config.Server.Mode)

	// Validation errors name fields as the client sent them (json / form / uri tags).
	validator.Init()

	// Create the router (without any default middleware)
	r := gin.New()
	configureTrustedProxy(r, deps.Config.Server.TrustedProxies, deps.Config.Server.TrustedPlatform)

	// Register the middleware chain globally so it also covers NoRoute: CORS
	// preflight (OPTIONS) requests match no route and must still be answered.
	r.Use(getMiddlewares(deps)...)

	// Health check and root path
	r.GET("/health", deps.Handlers.Health.Check)
	r.GET("/", rootHandler)

	// Public keys for verifying the tokens this service issues
	r.GET(pkgjwt.JWKSPath, deps.Handlers.JWKS.Get)

	// WebSocket stats endpoint
	r.GET("/ws/stats", deps.WebSocketHandler.GetStats)

	// Note: the WebSocket connection endpoint (/ws) is handled at the HTTP server
	// level in bootstrap/server.go, because the WebSocket upgrade must bypass
	// Gin's response handling

	// API route group; the general rate limit covers all of it.
	apiV1 := r.Group("/api/v1")
	apiV1.Use(rateLimit(deps, "api", deps.Config.RateLimit.API))
	{
		setupAuthRoutes(apiV1, deps)
		setupUserRoutes(apiV1, deps)
		setupApiKeyRoutes(apiV1, deps)
		setupPasskeyRoutes(apiV1, deps)
		// +scaffold:routes (make new-domain adds the routes of a new domain above this line)
	}

	// Model Context Protocol endpoint for AI agents, counted against the
	// general rate limit like the API.
	if deps.MCP != nil {
		general := rateLimit(deps, "api", deps.Config.RateLimit.API)
		r.POST(mcptransport.Path, general, deps.MCP.Auth, serveMCP(deps.MCP.Handler))
		if deps.MCP.OAuth != nil {
			setupOAuthRoutes(r, deps, general)
		}
	}

	// 404 handling
	r.NoRoute(notFoundHandler)

	return r
}

func configureTrustedProxy(r *gin.Engine, trustedProxies []string, trustedPlatform string) {
	if err := r.SetTrustedProxies(trustedProxies); err != nil {
		panic(fmt.Errorf("invalid trusted proxy config: %w", err))
	}

	switch strings.ToLower(strings.TrimSpace(trustedPlatform)) {
	case "":
		return
	case "cloudflare":
		r.TrustedPlatform = gin.PlatformCloudflare
	case "flyio":
		r.TrustedPlatform = gin.PlatformFlyIO
	case "google_app_engine", "google-app-engine", "gae":
		r.TrustedPlatform = gin.PlatformGoogleAppEngine
	default:
		r.TrustedPlatform = trustedPlatform
	}
}

// getMiddlewares returns the middleware chain.
func getMiddlewares(deps *Dependencies) []gin.HandlerFunc {
	// The CORS allow-list doubles as the set of origins trusted to send
	// state-changing requests cross-origin.
	csrf, err := middleware.CrossOriginProtection(deps.Config.CORS.AllowedOrigins)
	if err != nil {
		panic(fmt.Errorf("invalid cors.allowed_origins config: %w", err))
	}

	return []gin.HandlerFunc{
		middleware.RequestID(),             // Request ID; first, so every log line and response carries it
		middleware.Trace(),                 // Names the server span after the matched route (see bootstrap/server.go)
		middleware.Recovery(),              // Panic recovery
		middleware.Logger(),                // Request logging
		middleware.ErrorHandler(),          // Unified error responses
		middleware.CORS(&deps.Config.CORS), // CORS
		csrf,                               // CSRF; after CORS so rejections still carry CORS headers
	}
}

// setupOAuthRoutes registers the authorization server agents get their MCP
// tokens from. The paths are fixed by the OAuth RFCs, so they sit at the root.
func setupOAuthRoutes(r *gin.Engine, deps *Dependencies, general gin.HandlerFunc) {
	oauth := deps.MCP.OAuth

	// Where clients learn how to authorize. The second path is the first with
	// the MCP endpoint's path appended, which is where clients look first.
	r.GET(handler.OAuthResourceMetadataPath, general, oauth.ResourceMetadata)
	r.GET(handler.OAuthResourceMetadataPath+mcptransport.Path, general, oauth.ResourceMetadata)
	r.GET(handler.OAuthServerMetadataPath, general, oauth.ServerMetadata)

	// The authorization endpoint may fetch a client's metadata from the
	// Internet and asks a user for a decision: on top of the general limit it
	// gets the strict one of the sign-in endpoints.
	limited := rateLimit(deps, "auth", deps.Config.RateLimit.Auth)
	r.GET(handler.OAuthAuthorizePath, general, limited, oauth.Authorize)
	r.POST(handler.OAuthAuthorizePath, general, limited, oauth.Decide)

	// The token endpoint is called by programs, often many users' worth from
	// one address, and has nothing to guess: codes and tokens are unguessable.
	r.POST(handler.OAuthTokenPath, general, oauth.Token)
}

// serveMCP hands an authenticated request to the MCP handler, telling it which
// user the request acts for.
func serveMCP(handler http.Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := c.MustGet(constants.ContextKeyUserID).(uuid.UUID)
		if !ok {
			response.Unauthorized(c, "unauthorized")
			return
		}
		ctx := mcptransport.WithUserID(c.Request.Context(), userID)
		handler.ServeHTTP(c.Writer, c.Request.WithContext(ctx))
	}
}

// rateLimit returns the middleware of one rate_limit rule, or a no-op when
// rate limiting is switched off.
func rateLimit(deps *Dependencies, name string, rule config.RateLimitRule) gin.HandlerFunc {
	if !deps.Config.RateLimit.Enabled {
		return middleware.RateLimit(nil, name, rule, 0)
	}
	return middleware.RateLimit(deps.RateLimiter, name, rule, deps.Config.RateLimit.Timeout)
}

// rootHandler handles the root path.
func rootHandler(c *gin.Context) {
	response.OK(c, rootResponse{
		Message: "Dexter API",
		Version: "v1",
	})
}

// notFoundHandler handles 404 responses.
func notFoundHandler(c *gin.Context) {
	response.NotFound(c, "route not found")
}
