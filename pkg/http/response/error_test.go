package response

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apperrors "dexter/pkg/core/errors"

	"github.com/gin-gonic/gin"
)

// decode returns the error body a handler wrote.
func decode(t *testing.T, rec *httptest.ResponseRecorder) ErrorDetail {
	t.Helper()
	var body ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body, err)
	}
	return body.Error
}

func TestError(t *testing.T) {
	gin.SetMode(gin.TestMode)

	wrapped := fmt.Errorf("load profile: %w", apperrors.ErrUserNotFound)

	tests := []struct {
		name        string
		err         error
		wantCode    int
		wantStatus  string
		wantReason  string
		wantMessage string
	}{
		{
			name:     "application error",
			err:      apperrors.ErrUserNotFound,
			wantCode: http.StatusNotFound, wantStatus: "NOT_FOUND", wantReason: "USER_NOT_FOUND", wantMessage: "user not found",
		},
		{
			name:     "wrapped application error keeps its identity",
			err:      wrapped,
			wantCode: http.StatusNotFound, wantStatus: "NOT_FOUND", wantReason: "USER_NOT_FOUND", wantMessage: "user not found",
		},
		{
			name:     "doubly wrapped application error keeps its identity",
			err:      fmt.Errorf("handle request: %w", wrapped),
			wantCode: http.StatusNotFound, wantStatus: "NOT_FOUND", wantReason: "USER_NOT_FOUND", wantMessage: "user not found",
		},
		{
			name:     "a more specific message keeps the reason",
			err:      apperrors.ErrInvalidCredentials.WithMessage("signature does not match the wallet"),
			wantCode: http.StatusUnauthorized, wantStatus: "UNAUTHENTICATED", wantReason: "INVALID_CREDENTIALS",
			wantMessage: "signature does not match the wallet",
		},
		{
			name:     "non-application error degrades to a generic internal error",
			err:      errors.New("dial tcp 10.0.0.5:5432: connection refused"),
			wantCode: http.StatusInternalServerError, wantStatus: "INTERNAL", wantReason: "INTERNAL_ERROR",
			wantMessage: "internal server error",
		},
		{
			name:     "nil error",
			err:      nil,
			wantCode: http.StatusInternalServerError, wantStatus: "INTERNAL", wantReason: "INTERNAL_ERROR",
			wantMessage: "internal server error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)

			Error(c, tt.err)

			// The status line and the body's code are the same number.
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			body := decode(t, rec)
			if body.Code != tt.wantCode || body.Status != tt.wantStatus || body.Message != tt.wantMessage {
				t.Errorf("body = %+v, want code %d, status %s, message %q", body, tt.wantCode, tt.wantStatus, tt.wantMessage)
			}
			want := []ErrorInfo{{Type: ErrorInfoType, Reason: tt.wantReason, Domain: apperrors.Domain}}
			if len(body.Details) != 1 || body.Details[0] != want[0] {
				t.Errorf("details = %+v, want %+v", body.Details, want)
			}
			// The cause of an unexpected error never reaches the client.
			if strings.Contains(rec.Body.String(), "10.0.0.5") {
				t.Errorf("body leaks the underlying error: %s", rec.Body)
			}
		})
	}
}

// TestErrorBody_WireFormat pins the JSON the clients parse: the member names
// of Google's error model, and details that are always an array.
func TestErrorBody_WireFormat(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)

	Error(c, apperrors.ErrUserInactive)

	want := `{"error":{"code":403,"message":"user is inactive","status":"PERMISSION_DENIED",` +
		`"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"USER_INACTIVE","domain":"dexter"}]}}`
	if got := rec.Body.String(); got != want {
		t.Errorf("body =\n%s\nwant\n%s", got, want)
	}
}

func TestHelpers(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name       string
		send       func(*gin.Context, string)
		wantCode   int
		wantStatus string
		wantReason string
	}{
		{"BadRequest", BadRequest, http.StatusBadRequest, "INVALID_ARGUMENT", "INVALID_REQUEST"},
		{"Unauthorized", Unauthorized, http.StatusUnauthorized, "UNAUTHENTICATED", "UNAUTHENTICATED"},
		{"Forbidden", Forbidden, http.StatusForbidden, "PERMISSION_DENIED", "PERMISSION_DENIED"},
		{"NotFound", NotFound, http.StatusNotFound, "NOT_FOUND", "NOT_FOUND"},
		{"Conflict", Conflict, http.StatusConflict, "ALREADY_EXISTS", "ALREADY_EXISTS"},
		{"TooManyRequests", TooManyRequests, http.StatusTooManyRequests, "RESOURCE_EXHAUSTED", "RATE_LIMIT_EXCEEDED"},
		{"InternalServerError", InternalServerError, http.StatusInternalServerError, "INTERNAL", "INTERNAL_ERROR"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)

			tt.send(c, "what went wrong")

			body := decode(t, rec)
			if rec.Code != tt.wantCode || body.Code != tt.wantCode || body.Status != tt.wantStatus {
				t.Errorf("status line %d, body %+v, want %d / %s", rec.Code, body, tt.wantCode, tt.wantStatus)
			}
			if body.Message != "what went wrong" {
				t.Errorf("message = %q, want the given message", body.Message)
			}
			if len(body.Details) != 1 || body.Details[0].Reason != tt.wantReason {
				t.Errorf("details = %+v, want reason %s", body.Details, tt.wantReason)
			}
			// A helper must not write its message into the shared sentinel.
			if sentinel := decodeSentinel(t, tt.send); sentinel != "again" {
				t.Errorf("second call answered %q, want its own message", sentinel)
			}
		})
	}
}

// decodeSentinel calls a helper once more and returns the message it answers.
func decodeSentinel(t *testing.T, send func(*gin.Context, string)) string {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	send(c, "again")
	return decode(t, rec).Message
}
