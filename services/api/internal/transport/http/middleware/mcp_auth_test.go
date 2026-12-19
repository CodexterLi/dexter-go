package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"uuid"

	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/http/response"
	"dexter/services/api/internal/constants"
	"dexter/services/api/internal/domain/user"

	"github.com/gin-gonic/gin"
)

const testResourceMetadata = "https://api.example.com/.well-known/oauth-protected-resource/mcp"

// mcpAuthResult is what a request through MCPAuth came to.
type mcpAuthResult struct {
	status    int
	challenge string
	reason    string
	userID    any  // the user the handler saw, when it ran
	apiKey    bool // whether the API key authentication was asked
	gotToken  string
}

// serveMCPAuth sends req through ErrorHandler + MCPAuth. The bearer
// authenticator answers with user or err; the API key authentication, when
// on, lets the request in as apiKeyUser.
func serveMCPAuth(t *testing.T, req *http.Request, bearerUser *user.User, bearerErr error, withBearer, withAPIKey bool) mcpAuthResult {
	t.Helper()
	gin.SetMode(gin.TestMode)

	var result mcpAuthResult
	var bearer BearerAuthenticator
	if withBearer {
		bearer = func(_ context.Context, token string) (*user.User, error) {
			result.gotToken = token
			return bearerUser, bearerErr
		}
	}
	var apiKeyAuth gin.HandlerFunc
	if withAPIKey {
		apiKeyAuth = func(c *gin.Context) {
			result.apiKey = true
			response.Unauthorized(c, "invalid api credentials")
			c.Abort()
		}
	}

	r := gin.New()
	r.Use(ErrorHandler(), MCPAuth(bearer, apiKeyAuth, testResourceMetadata))
	r.POST("/mcp", func(c *gin.Context) {
		result.userID, _ = c.Get(constants.ContextKeyUserID)
		response.NoContent(c)
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	result.status, result.challenge = rec.Code, rec.Header().Get("WWW-Authenticate")
	if rec.Body.Len() > 0 {
		var body response.ErrorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode body %q: %v", rec.Body.String(), err)
		}
		result.reason = body.Error.Reason()
	}
	return result
}

func mcpRequest(headers map[string]string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	return req
}

func TestMCPAuth_AcceptsAGrantedToken(t *testing.T) {
	granted := &user.User{ID: uuid.NewV7(), IsActive: true}

	got := serveMCPAuth(t, mcpRequest(map[string]string{"Authorization": "Bearer the-token"}), granted, nil, true, true)

	if got.status != http.StatusNoContent || got.userID != granted.ID || got.gotToken != "the-token" || got.challenge != "" {
		t.Errorf("result = %+v, want the request let in as the user", got)
	}
}

func TestMCPAuth_TellsAClientWithoutATokenWhereToGetOne(t *testing.T) {
	const want = `Bearer resource_metadata="` + testResourceMetadata + `", scope="mcp"`

	for name, headers := range map[string]map[string]string{
		"nothing":                           nil,
		"another scheme":                    {"Authorization": "Basic dXNlcjpwYXNz"},
		"an empty token":                    {"Authorization": "Bearer "},
		"only the browser's session cookie": {"Cookie": constants.CookieAccessToken + "=a-session-token"},
	} {
		t.Run(name, func(t *testing.T) {
			got := serveMCPAuth(t, mcpRequest(headers), &user.User{ID: uuid.NewV7()}, nil, true, true)

			// No error parameter: the client did nothing wrong yet, it just has no token.
			if got.status != http.StatusUnauthorized || got.challenge != want || got.reason != "UNAUTHENTICATED" {
				t.Errorf("result = %+v, want 401 with challenge %q", got, want)
			}
			if got.userID != nil || got.gotToken != "" {
				t.Errorf("the request got further than the door: %+v", got)
			}
		})
	}
}

func TestMCPAuth_RejectsABadToken(t *testing.T) {
	const want = `Bearer error="invalid_token", resource_metadata="` + testResourceMetadata + `", scope="mcp"`

	for name, err := range map[string]error{
		"rejected token": apperrors.ErrInvalidToken,
		"user gone":      user.ErrNotFound,
		"user disabled":  apperrors.ErrUserInactive,
	} {
		t.Run(name, func(t *testing.T) {
			got := serveMCPAuth(t, mcpRequest(map[string]string{"Authorization": "Bearer the-token"}), nil, err, true, true)

			if got.status != http.StatusUnauthorized || got.challenge != want || got.userID != nil {
				t.Errorf("result = %+v, want 401 with challenge %q", got, want)
			}
		})
	}
}

// An outage must not be answered as bad credentials: clients would throw away
// tokens that are in fact good.
func TestMCPAuth_OutageIsAServerError(t *testing.T) {
	got := serveMCPAuth(t, mcpRequest(map[string]string{"Authorization": "Bearer the-token"}),
		nil, errors.New("failed to load session: redis: connection refused"), true, true)

	if got.status != http.StatusInternalServerError || got.challenge != "" || got.reason != "INTERNAL_ERROR" {
		t.Errorf("result = %+v, want 500 without a challenge", got)
	}
}

// A request that names an API key is judged on the key alone, even with a
// valid token next to it.
func TestMCPAuth_APIKeyIsJudgedAlone(t *testing.T) {
	granted := &user.User{ID: uuid.NewV7(), IsActive: true}

	got := serveMCPAuth(t, mcpRequest(map[string]string{"X-Api-Key": "key", "Authorization": "Bearer the-token"}), granted, nil, true, true)

	if !got.apiKey || got.status != http.StatusUnauthorized || got.userID != nil || got.gotToken != "" {
		t.Errorf("result = %+v, want the API key's verdict and the token never looked at", got)
	}
}

func TestMCPAuth_WithOneKindOfCredentialSwitchedOff(t *testing.T) {
	t.Run("no OAuth: API keys only, and no challenge to follow", func(t *testing.T) {
		got := serveMCPAuth(t, mcpRequest(map[string]string{"Authorization": "Bearer the-token"}), nil, nil, false, true)
		if got.status != http.StatusUnauthorized || got.challenge != "" || got.apiKey {
			t.Errorf("result = %+v, want a plain 401", got)
		}
	})

	t.Run("no API keys: the header means nothing", func(t *testing.T) {
		granted := &user.User{ID: uuid.NewV7(), IsActive: true}
		got := serveMCPAuth(t, mcpRequest(map[string]string{"X-Api-Key": "key", "Authorization": "Bearer the-token"}), granted, nil, true, false)
		if got.status != http.StatusNoContent || got.userID != granted.ID {
			t.Errorf("result = %+v, want the token to decide", got)
		}
	})
}
