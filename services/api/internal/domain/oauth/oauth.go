// Package oauth holds the rules of the OAuth 2.1 authorization this service
// offers to MCP clients (Model Context Protocol, authorization, revision
// 2026-07-28): who a client is, where it may be sent back to, how it proves it
// started the flow it is finishing, and how a refusal is named.
//
// The service is its own authorization server, for public clients only. There
// is no client registration endpoint: a client is either listed in the
// configuration or identified by a Client ID Metadata Document, a JSON
// document it publishes at the HTTPS URL it uses as its client ID.
package oauth

import "time"

// ScopeMCP is the one scope there is: calling the tools of the MCP endpoint
// on behalf of the user who granted it.
const ScopeMCP = "mcp"

// Lifetimes of what an authorization leaves behind between its requests.
const (
	// RequestTTL is how long the user has to answer the consent page.
	RequestTTL = 10 * time.Minute
	// CodeTTL is how long a client has to exchange an authorization code.
	CodeTTL = time.Minute
)

// Kinds of entries an authorization keeps in the auth ChallengeStore. Both are
// taken when used, so each works once.
const (
	ChallengeRequest = "oauth_request" // an authorization request waiting for the user's decision
	ChallengeCode    = "oauth_code"    // an authorization code waiting to be exchanged
)

// Parameter values of the authorization code flow this server accepts.
const (
	ResponseTypeCode       = "code"
	GrantAuthorizationCode = "authorization_code"
	GrantRefreshToken      = "refresh_token"
	ChallengeMethodS256    = "S256"
	AuthMethodNone         = "none"
)

// Request is an authorization request that passed every check, bound to the
// user who is asked to grant it. It is what the consent page decides on and,
// once approved, what the authorization code stands for.
type Request struct {
	ClientID      string `json:"client_id"`
	ClientName    string `json:"client_name"`
	RedirectURI   string `json:"redirect_uri"`
	CodeChallenge string `json:"code_challenge"`
	Scope         string `json:"scope"`
	Resource      string `json:"resource"`
	State         string `json:"state,omitempty"`
	UserID        string `json:"user_id"`
}
