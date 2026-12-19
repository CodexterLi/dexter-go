// Package oauth holds the wire shapes of the OAuth 2.1 endpoints. Their field
// names are fixed by the RFCs they implement, not by this API's conventions.
package oauth

// AuthorizeQuery are the query parameters of an authorization request
// (RFC 6749 section 4.1.1, RFC 7636, RFC 8707). Nothing is required here:
// what is missing decides how the request is refused.
type AuthorizeQuery struct {
	ResponseType        string `form:"response_type"`
	ClientID            string `form:"client_id"`
	RedirectURI         string `form:"redirect_uri"`
	CodeChallenge       string `form:"code_challenge"`
	CodeChallengeMethod string `form:"code_challenge_method"`
	State               string `form:"state"`
	Scope               string `form:"scope"`
	Resource            string `form:"resource"`
}

// Decisions a consent form can post.
const (
	DecisionApprove = "approve"
	DecisionDeny    = "deny"
)

// DecisionForm is what the consent page posts.
type DecisionForm struct {
	RequestID string `form:"request_id"`
	Decision  string `form:"decision"`
}

// TokenForm is the form-encoded body of a token request (RFC 6749 sections
// 4.1.3 and 6).
type TokenForm struct {
	GrantType    string `form:"grant_type"`
	ClientID     string `form:"client_id"`
	Code         string `form:"code"`
	CodeVerifier string `form:"code_verifier"`
	RedirectURI  string `form:"redirect_uri"`
	Resource     string `form:"resource"`
	RefreshToken string `form:"refresh_token"`
}
