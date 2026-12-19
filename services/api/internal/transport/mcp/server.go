// Package mcp exposes application capabilities to AI agents as Model Context
// Protocol tools.
//
// It is an inbound adapter like transport/http: a tool parses its arguments,
// calls an application service on behalf of the authenticated user and shapes
// the result. It holds no business rules, and it never trusts an argument for
// who the caller is: the user comes from the authenticated request.
//
// The endpoint speaks MCP's streamable HTTP transport in stateless mode: every
// POST is a complete exchange answered with JSON, so any replica can serve any
// request and there is no session to keep.
package mcp

import (
	"context"
	"net/http"
	"uuid"

	apikeyApp "dexter/services/api/internal/application/apikey"
	userApp "dexter/services/api/internal/application/user"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Path is where the MCP endpoint is served.
const Path = "/mcp"

// serverName and serverVersion identify this server to MCP clients. Bump the
// version when a tool is added, removed or changes its shape.
const (
	serverName    = "dexter-api"
	serverVersion = "1.0.0"
)

// Services are the application capabilities the tools call. To expose a new
// capability, add its service here and a tool in tools.go.
type Services struct {
	Users   userApp.Service
	APIKeys apikeyApp.Service
}

type userIDKey struct{}

// WithUserID returns a context naming the authenticated user a request acts
// for. The HTTP layer sets it after authenticating the request.
func WithUserID(ctx context.Context, userID uuid.UUID) context.Context {
	return context.WithValue(ctx, userIDKey{}, userID)
}

// UserIDFromContext returns the user a request acts for, as set by WithUserID.
func UserIDFromContext(ctx context.Context) (uuid.UUID, bool) {
	userID, ok := ctx.Value(userIDKey{}).(uuid.UUID)
	return userID, ok
}

// NewHandler returns the HTTP handler of the MCP endpoint. Requests must
// already be authenticated: one whose context carries no user (WithUserID) is
// refused.
func NewHandler(services Services) http.Handler {
	return sdk.NewStreamableHTTPHandler(func(r *http.Request) *sdk.Server {
		userID, ok := UserIDFromContext(r.Context())
		if !ok {
			return nil
		}
		// A server per request, bound to its user: a tool can only ever act for
		// the caller, whatever the request context turns into further down.
		return newServer(services, userID)
	}, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}

// newServer builds the server one authenticated user talks to.
func newServer(services Services, userID uuid.UUID) *sdk.Server {
	server := sdk.NewServer(&sdk.Implementation{Name: serverName, Version: serverVersion}, nil)
	registerTools(server, services, userID)
	return server
}
