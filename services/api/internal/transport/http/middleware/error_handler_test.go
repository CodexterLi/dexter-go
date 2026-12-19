package middleware

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/http/response"
	"dexter/services/api/internal/domain/apikey"
	"dexter/services/api/internal/domain/passkey"
	"dexter/services/api/internal/domain/user"

	"github.com/gin-gonic/gin"
)

func TestErrorHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name        string
		err         error
		wantStatus  int
		wantReason  string
		wantMessage string
	}{
		{
			name:        "domain not-found sentinel becomes a 404 with the user code",
			err:         user.ErrNotFound,
			wantStatus:  http.StatusNotFound,
			wantReason:  apperrors.ErrUserNotFound.Reason,
			wantMessage: "user not found",
		},
		{
			name:        "wrapped domain sentinel is still recognized",
			err:         fmt.Errorf("failed to get user: %w", user.ErrNotFound),
			wantStatus:  http.StatusNotFound,
			wantReason:  apperrors.ErrUserNotFound.Reason,
			wantMessage: "user not found",
		},
		{
			name:        "domain already-exists sentinel becomes a 409",
			err:         user.ErrAlreadyExists,
			wantStatus:  http.StatusConflict,
			wantReason:  apperrors.ErrUserAlreadyExists.Reason,
			wantMessage: "user already exists",
		},
		{
			name:        "api key not-found sentinel becomes a generic 404 naming the resource",
			err:         fmt.Errorf("revoke api key: %w", apikey.ErrNotFound),
			wantStatus:  http.StatusNotFound,
			wantReason:  apperrors.ErrNotFound.Reason,
			wantMessage: "api key not found",
		},
		{
			name:        "passkey not-found sentinel becomes a generic 404 naming the resource",
			err:         fmt.Errorf("failed to delete passkey: %w", passkey.ErrNotFound),
			wantStatus:  http.StatusNotFound,
			wantReason:  apperrors.ErrNotFound.Reason,
			wantMessage: "passkey not found",
		},
		{
			name:        "application error keeps its own code",
			err:         apperrors.ErrUserInactive,
			wantStatus:  http.StatusForbidden,
			wantReason:  apperrors.ErrUserInactive.Reason,
			wantMessage: "user is inactive",
		},
		{
			name:        "application error wins over a domain sentinel in the same chain",
			err:         fmt.Errorf("%w: %w", apperrors.ErrInvalidToken, user.ErrNotFound),
			wantStatus:  http.StatusUnauthorized,
			wantReason:  apperrors.ErrInvalidToken.Reason,
			wantMessage: "invalid token",
		},
		{
			name:        "unmapped error is a generic 500 that hides its cause",
			err:         errors.New("dial tcp 10.0.0.5:5432: connection refused"),
			wantStatus:  http.StatusInternalServerError,
			wantReason:  apperrors.ErrInternalServer.Reason,
			wantMessage: "internal server error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := gin.New()
			r.Use(ErrorHandler())
			r.GET("/", func(c *gin.Context) { _ = c.Error(tt.err) })

			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

			var body response.ErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode body %q: %v", rec.Body.String(), err)
			}
			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if body.Error.Reason() != tt.wantReason {
				t.Errorf("reason = %q, want %q", body.Error.Reason(), tt.wantReason)
			}
			if body.Error.Message != tt.wantMessage {
				t.Errorf("message = %q, want %q", body.Error.Message, tt.wantMessage)
			}
			if body.Error.Code != tt.wantStatus {
				t.Errorf("body code = %d, want the HTTP status %d", body.Error.Code, tt.wantStatus)
			}
			if strings.Contains(rec.Body.String(), "connection refused") {
				t.Errorf("response leaked the underlying error: %s", rec.Body.String())
			}
		})
	}
}

// TestErrorHandler_KeepsWrittenResponse covers handlers that answer themselves
// and also register an error: the response already on the wire must not be
// overwritten or appended to.
func TestErrorHandler_KeepsWrittenResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(ErrorHandler())
	r.GET("/", func(c *gin.Context) {
		response.BadRequest(c, "invalid user id")
		_ = c.Error(user.ErrNotFound)
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if strings.Count(rec.Body.String(), `"error"`) != 1 {
		t.Errorf("body holds more than one error object: %s", rec.Body.String())
	}
}
