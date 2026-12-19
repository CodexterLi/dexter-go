package middleware

import (
	"context"
	"strings"

	"dexter/pkg/http/response"
	sessionApp "dexter/services/api/internal/application/session"
	"dexter/services/api/internal/constants"
	"dexter/services/api/internal/domain/oauth"
	"dexter/services/api/internal/domain/user"

	"github.com/gin-gonic/gin"
)

// headerAPIKey is the header that marks a request as authenticating with an API key.
const headerAPIKey = "X-Api-Key"

// headerChallenge carries the challenge of a 401 (RFC 9110 section 11.6.1).
const headerChallenge = "WWW-Authenticate"

// BearerAuthenticator returns the active user an access token belongs to: the
// user of a browser session, or the one an OAuth client acts for.
type BearerAuthenticator func(ctx context.Context, accessToken string) (*user.User, error)

// MCPAuth authenticates a request to the MCP endpoint. An agent brings one of
// two credentials: an API key (X-Api-Key / X-Api-Secret), or an OAuth access
// token a user granted it for this endpoint. The session cookie of a browser
// is deliberately not one of them: nobody granted it to an agent.
//
// A request that names an API key is judged on that key alone. It does not
// fall back to a token, so a wrong key is an error rather than a silent switch
// to another identity.
//
// bearer or apiKeyAuth may be nil when that kind of credential is switched
// off. resourceMetadataURL is where a client without a token learns how to
// get one (RFC 9728); it is sent with every refusal of a bearer token.
func MCPAuth(bearer BearerAuthenticator, apiKeyAuth gin.HandlerFunc, resourceMetadataURL string) gin.HandlerFunc {
	challenge := `Bearer resource_metadata="` + resourceMetadataURL + `", scope="` + oauth.ScopeMCP + `"`

	return func(c *gin.Context) {
		if apiKeyAuth != nil && c.GetHeader(headerAPIKey) != "" {
			apiKeyAuth(c)
			return
		}
		if bearer == nil {
			response.Unauthorized(c, "missing X-Api-Key or X-Api-Secret")
			c.Abort()
			return
		}

		token, found := strings.CutPrefix(c.GetHeader(constants.AuthorizationHeader), constants.BearerPrefix)
		if !found || token == "" {
			// No credentials at all: say where to get some, and nothing else.
			c.Header(headerChallenge, challenge)
			response.Unauthorized(c, "missing access token")
			c.Abort()
			return
		}

		userEntity, err := bearer(c.Request.Context(), token)
		if err != nil {
			if sessionApp.IsCredentialError(err) {
				c.Header(headerChallenge, `Bearer error="invalid_token", `+strings.TrimPrefix(challenge, "Bearer "))
				response.Unauthorized(c, "invalid or expired access token")
			} else {
				// Not about the caller's credentials: leave it to ErrorHandler as
				// a 500, so an outage does not make clients throw their tokens away.
				_ = c.Error(err)
			}
			c.Abort()
			return
		}

		c.Set(constants.ContextKeyUserID, userEntity.ID)
		c.Set(constants.ContextKeyWalletAddress, userEntity.WalletAddress)
		c.Next()
	}
}
