package handler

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
	apikeyApp "dexter/services/api/internal/application/apikey"
	"dexter/services/api/internal/constants"
	"dexter/services/api/internal/domain/apikey"
	"dexter/services/api/internal/transport/http/middleware"

	"github.com/gin-gonic/gin"
)

// stubAPIKeyService answers Revoke and Delete with a fixed error.
type stubAPIKeyService struct {
	apikeyApp.Service
	err error
}

func (s stubAPIKeyService) Revoke(context.Context, uuid.UUID, uuid.UUID) error { return s.err }

func (s stubAPIKeyService) Delete(context.Context, uuid.UUID, uuid.UUID) error { return s.err }

func newAPIKeyTestRouter(t *testing.T, serviceErr error) *gin.Engine {
	t.Helper()

	h := NewApiKeyHandler(stubAPIKeyService{err: serviceErr})
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) { c.Set(constants.ContextKeyUserID, uuid.NewV7()) })
	r.PUT("/api-keys/:id/revoke", h.Revoke)
	r.DELETE("/api-keys/:id", h.Delete)
	return r
}

// TestApiKeyHandler_RevokeAndDelete_ErrorMapping is a regression test: every
// service error used to be answered with 404 "api key not found", so a database
// outage looked like a missing key. Only the not-found sentinel may map to 404.
func TestApiKeyHandler_RevokeAndDelete_ErrorMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const keyID = "0198f2b4-7c1a-7d3e-9a51-3f2b6c8d9e10"
	operations := []struct {
		name   string
		method string
		path   string
	}{
		{"revoke", http.MethodPut, "/api-keys/" + keyID + "/revoke"},
		{"delete", http.MethodDelete, "/api-keys/" + keyID},
	}
	tests := []struct {
		name        string
		serviceErr  error
		wantStatus  int
		wantReason  string
		wantMessage string
	}{
		{
			name:       "success",
			wantStatus: http.StatusNoContent,
		},
		{
			name:        "unknown key",
			serviceErr:  fmt.Errorf("revoke api key: %w", apikey.ErrNotFound),
			wantStatus:  http.StatusNotFound,
			wantReason:  apperrors.ErrNotFound.Reason,
			wantMessage: "api key not found",
		},
		{
			name:        "storage failure",
			serviceErr:  errors.New("dial tcp 10.0.0.5:5432: connection refused"),
			wantStatus:  http.StatusInternalServerError,
			wantReason:  apperrors.ErrInternalServer.Reason,
			wantMessage: "internal server error",
		},
	}

	for _, op := range operations {
		for _, tt := range tests {
			t.Run(op.name+"/"+tt.name, func(t *testing.T) {
				r := newAPIKeyTestRouter(t, tt.serviceErr)

				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, httptest.NewRequest(op.method, op.path, nil))

				if rec.Code != tt.wantStatus {
					t.Fatalf("status = %d, want %d (body %s)", rec.Code, tt.wantStatus, rec.Body.String())
				}
				if tt.wantStatus == http.StatusNoContent {
					if rec.Body.Len() != 0 {
						t.Errorf("body = %q, want empty", rec.Body.String())
					}
					return
				}

				var body response.ErrorResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("decode body %q: %v", rec.Body.String(), err)
				}
				if body.Error.Reason() != tt.wantReason || body.Error.Message != tt.wantMessage {
					t.Errorf("error = %+v, want reason %s message %q", body.Error, tt.wantReason, tt.wantMessage)
				}
				if strings.Contains(rec.Body.String(), "connection refused") {
					t.Errorf("response leaked the underlying error: %s", rec.Body.String())
				}
			})
		}
	}
}

func TestApiKeyHandler_Revoke_RejectsMalformedID(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := newAPIKeyTestRouter(t, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api-keys/not-a-uuid/revoke", nil))

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d (body %s)", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

// listingAPIKeyService answers List with a fixed result.
type listingAPIKeyService struct {
	apikeyApp.Service
	keys []*apikey.ApiKey
}

func (s listingAPIKeyService) List(context.Context, uuid.UUID) ([]*apikey.ApiKey, error) {
	return s.keys, nil
}

// TestApiKeyHandler_List_EmptyIsAnArray is a regression test: a user without
// keys used to get the JSON value null (a nil slice), which breaks clients that
// iterate over the documented array.
func TestApiKeyHandler_List_EmptyIsAnArray(t *testing.T) {
	gin.SetMode(gin.TestMode)

	h := NewApiKeyHandler(listingAPIKeyService{})
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set(constants.ContextKeyUserID, uuid.NewV7()) })
	r.GET("/api-keys", h.List)

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api-keys", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
		t.Errorf("body = %s, want []", got)
	}
}
