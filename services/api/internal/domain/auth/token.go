// Package auth holds pure domain concepts for authentication.
package auth

// TokenType defines the token type constants.
type TokenType string

const (
	// End-user token types
	TokenTypeAccess  TokenType = "access"  // user access token
	TokenTypeRefresh TokenType = "refresh" // user refresh token

	// Admin token types (reserved)
	TokenTypeAdminAccess  TokenType = "admin_access"  // admin access token
	TokenTypeAdminRefresh TokenType = "admin_refresh" // admin refresh token

	// API token types (reserved)
	TokenTypeAPIKey TokenType = "api_key" // API key token

	// Tokens of an OAuth grant to an MCP client. They are a type of their own
	// so that they open the MCP endpoint and nothing else, and so that a
	// browser session token never passes for one.
	TokenTypeMCPAccess  TokenType = "mcp_access"  // access token of an MCP client
	TokenTypeMCPRefresh TokenType = "mcp_refresh" // refresh token of an MCP client
)

// IsValid reports whether the TokenType is a known value.
func (t TokenType) IsValid() bool {
	switch t {
	case TokenTypeAccess, TokenTypeRefresh,
		TokenTypeAdminAccess, TokenTypeAdminRefresh,
		TokenTypeAPIKey,
		TokenTypeMCPAccess, TokenTypeMCPRefresh:
		return true
	default:
		return false
	}
}

// String returns the string representation of the TokenType.
func (t TokenType) String() string {
	return string(t)
}
