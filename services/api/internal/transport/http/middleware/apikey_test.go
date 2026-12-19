package middleware

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"uuid"

	apikeyService "dexter/services/api/internal/application/apikey"
	"dexter/services/api/internal/constants"
	"dexter/services/api/internal/domain/apikey"
	"dexter/services/api/internal/domain/user"

	"github.com/gin-gonic/gin"
)

// stubAPIKeyAuth answers Authenticate with a fixed user or error.
type stubAPIKeyAuth struct {
	apikeyService.Service
	userID uuid.UUID
	err    error
}

func (s stubAPIKeyAuth) Authenticate(context.Context, string, string) (uuid.UUID, error) {
	return s.userID, s.err
}

// stubUserLookup answers GetByID with a fixed user or error.
type stubUserLookup struct {
	user.Repository
	found *user.User
	err   error
}

func (s stubUserLookup) GetByID(context.Context, uuid.UUID) (*user.User, error) {
	return s.found, s.err
}

func serveWithAPIKey(svc apikeyService.Service, users user.Repository, headers map[string]string) (*httptest.ResponseRecorder, any) {
	gin.SetMode(gin.TestMode)
	var seen any
	r := gin.New()
	r.Use(ErrorHandler())
	r.GET("/", ApiKeyAuth(svc, users), func(c *gin.Context) {
		seen, _ = c.Get(constants.ContextKeyUserID)
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w, seen
}

func TestApiKeyAuth(t *testing.T) {
	owner := &user.User{ID: uuid.NewV7(), WalletAddress: "0xabc", IsActive: true}
	disabled := &user.User{ID: uuid.NewV7(), WalletAddress: "0xdef"}
	credentials := map[string]string{"X-Api-Key": "dk_test", "X-Api-Secret": "secret"}
	outage := errors.New("pgx: connection refused")

	tests := []struct {
		name       string
		headers    map[string]string
		authErr    error
		found      *user.User
		lookupErr  error
		wantStatus int
	}{
		{name: "valid key", headers: credentials, found: owner, wantStatus: http.StatusNoContent},
		{name: "no headers", wantStatus: http.StatusUnauthorized},
		{name: "key without secret", headers: map[string]string{"X-Api-Key": "dk_test"}, wantStatus: http.StatusUnauthorized},
		{
			name: "refused credentials", headers: credentials,
			authErr:    fmt.Errorf("wrong api secret: %w", apikey.ErrInvalidCredentials),
			wantStatus: http.StatusUnauthorized,
		},
		{name: "owner no longer exists", headers: credentials, lookupErr: user.ErrNotFound, wantStatus: http.StatusUnauthorized},
		{name: "owner disabled", headers: credentials, found: disabled, wantStatus: http.StatusUnauthorized},
		// Regression: every failure used to be a 401, so an outage told all
		// clients their keys had stopped working.
		{name: "store down while checking the key", headers: credentials, authErr: outage, wantStatus: http.StatusInternalServerError},
		{name: "store down while loading the owner", headers: credentials, lookupErr: outage, wantStatus: http.StatusInternalServerError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, seen := serveWithAPIKey(
				stubAPIKeyAuth{userID: owner.ID, err: tt.authErr},
				stubUserLookup{found: tt.found, err: tt.lookupErr},
				tt.headers,
			)

			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body %s", w.Code, tt.wantStatus, w.Body)
			}
			if tt.wantStatus == http.StatusNoContent && seen != owner.ID {
				t.Errorf("user in context = %v, want %s", seen, owner.ID)
			}
			if tt.wantStatus != http.StatusNoContent && seen != nil {
				t.Errorf("handler ran for a refused request (user %v)", seen)
			}
		})
	}
}
