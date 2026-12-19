package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"uuid"

	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/http/response"
	"dexter/services/api/internal/constants"
	"dexter/services/api/internal/domain/user"

	"github.com/gin-gonic/gin"
)

const testAccessToken = "access-token"

// stubAuthService answers Authenticate with a fixed result and records the token it was given.
type stubAuthService struct {
	user     *user.User
	err      error
	gotToken string
}

func (s *stubAuthService) Authenticate(_ context.Context, accessToken string) (*user.User, error) {
	s.gotToken = accessToken
	return s.user, s.err
}

// serveAuthenticated sends req through ErrorHandler + Auth and reports the
// response, the decoded error body and the user ID the handler saw (if it ran).
func serveAuthenticated(t *testing.T, svc *stubAuthService, req *http.Request) (*httptest.ResponseRecorder, response.ErrorDetail, any) {
	t.Helper()

	var seenUserID any
	r := gin.New()
	r.Use(ErrorHandler(), Auth(svc.Authenticate))
	r.GET("/", func(c *gin.Context) {
		seenUserID, _ = c.Get(constants.ContextKeyUserID)
		response.NoContent(c)
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	var body response.ErrorResponse
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode body %q: %v", rec.Body.String(), err)
		}
	}
	return rec, body.Error, seenUserID
}

func bearerRequest(token string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(constants.AuthorizationHeader, constants.BearerPrefix+token)
	return req
}

func TestAuth_RejectsFailedAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name        string
		err         error
		wantStatus  int
		wantReason  string
		wantMessage string
	}{
		{
			name:        "rejected token",
			err:         apperrors.ErrInvalidToken,
			wantStatus:  http.StatusUnauthorized,
			wantReason:  apperrors.ErrUnauthorized.Reason,
			wantMessage: "invalid or expired token",
		},
		{
			name:        "token of a deleted user",
			err:         fmt.Errorf("failed to get user: %w", user.ErrNotFound),
			wantStatus:  http.StatusUnauthorized,
			wantReason:  apperrors.ErrUnauthorized.Reason,
			wantMessage: "user not found",
		},
		{
			name:        "token of a disabled user",
			err:         apperrors.ErrUserInactive,
			wantStatus:  http.StatusUnauthorized,
			wantReason:  apperrors.ErrUnauthorized.Reason,
			wantMessage: "user is inactive",
		},
		{
			// Regression test: every error used to become a 401, so clients logged
			// users out whenever the database was briefly unreachable.
			name:        "storage failure is a 500, not an expired session",
			err:         fmt.Errorf("failed to get user: %w", errors.New("dial tcp 10.0.0.5:5432: connection refused")),
			wantStatus:  http.StatusInternalServerError,
			wantReason:  apperrors.ErrInternalServer.Reason,
			wantMessage: "internal server error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, body, seenUserID := serveAuthenticated(t, &stubAuthService{err: tt.err}, bearerRequest(testAccessToken))

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if body.Reason() != tt.wantReason || body.Message != tt.wantMessage {
				t.Errorf("error = %+v, want reason %s message %q", body, tt.wantReason, tt.wantMessage)
			}
			if seenUserID != nil {
				t.Errorf("handler ran for an unauthenticated request (user id %v)", seenUserID)
			}
			if strings.Contains(rec.Body.String(), "connection refused") {
				t.Errorf("response leaked the underlying error: %s", rec.Body.String())
			}
		})
	}
}

func TestAuth_RejectsMissingOrMalformedCredentials(t *testing.T) {
	gin.SetMode(gin.TestMode)

	basic := httptest.NewRequest(http.MethodGet, "/", nil)
	basic.Header.Set(constants.AuthorizationHeader, "Basic dXNlcjpwYXNz")

	tests := []struct {
		name        string
		req         *http.Request
		wantMessage string
	}{
		{"no credentials", httptest.NewRequest(http.MethodGet, "/", nil), "missing authentication token"},
		{"non-bearer authorization header", basic, "invalid authorization header format"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &stubAuthService{}
			rec, body, _ := serveAuthenticated(t, svc, tt.req)

			if rec.Code != http.StatusUnauthorized || body.Message != tt.wantMessage {
				t.Errorf("status = %d, error = %+v, want 401 %q", rec.Code, body, tt.wantMessage)
			}
			if svc.gotToken != "" {
				t.Errorf("Authenticate was called with %q, want no call", svc.gotToken)
			}
		})
	}
}

func TestAuth_AcceptsTokenFromCookieOrHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cookie := httptest.NewRequest(http.MethodGet, "/", nil)
	cookie.AddCookie(&http.Cookie{Name: constants.CookieAccessToken, Value: testAccessToken})

	tests := []struct {
		name string
		req  *http.Request
	}{
		{"cookie", cookie},
		{"bearer header", bearerRequest(testAccessToken)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := &user.User{ID: uuid.NewV7(), WalletAddress: "0xabc", IsActive: true}
			svc := &stubAuthService{user: want}

			rec, _, seenUserID := serveAuthenticated(t, svc, tt.req)

			if rec.Code != http.StatusNoContent {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, http.StatusNoContent, rec.Body.String())
			}
			if svc.gotToken != testAccessToken {
				t.Errorf("Authenticate got token %q, want %q", svc.gotToken, testAccessToken)
			}
			if seenUserID != want.ID {
				t.Errorf("handler saw user id %v, want %v", seenUserID, want.ID)
			}
		})
	}
}
