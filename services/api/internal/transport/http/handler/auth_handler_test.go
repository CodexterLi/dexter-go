package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"uuid"

	baseconfig "dexter/pkg/core/config"
	sessionApp "dexter/services/api/internal/application/session"
	"dexter/services/api/internal/constants"
	"dexter/services/api/internal/transport/http/middleware"

	"github.com/gin-gonic/gin"
)

// recordingSessions records what Logout and RevokeAll were asked to
// end, and answers them with a fixed error.
type recordingSessions struct {
	sessionApp.Service
	err error

	accessToken, refreshToken string
	revokedUser               uuid.UUID
	calls                     int
}

func (s *recordingSessions) Logout(_ context.Context, accessToken, refreshToken string) error {
	s.calls++
	s.accessToken, s.refreshToken = accessToken, refreshToken
	return s.err
}

func (s *recordingSessions) RevokeAll(_ context.Context, userID uuid.UUID) error {
	s.calls++
	s.revokedUser = userID
	return s.err
}

func newAuthTestRouter(svc sessionApp.Service, userID uuid.UUID) *gin.Engine {
	gin.SetMode(gin.TestMode)

	h := NewAuthHandler(nil, svc, NewAuthCookies(&baseconfig.CookieConfig{}))
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.POST("/logout", h.Logout)
	r.POST("/logout-all", func(c *gin.Context) {
		if userID != uuid.Nil() {
			c.Set(constants.ContextKeyUserID, userID)
		}
	}, h.LogoutAll)
	return r
}

// clearedCookies returns the names of the cookies a response tells the browser to drop.
func clearedCookies(w *httptest.ResponseRecorder) map[string]bool {
	cleared := map[string]bool{}
	for _, cookie := range w.Result().Cookies() {
		if cookie.MaxAge < 0 && cookie.Value == "" {
			cleared[cookie.Name] = true
		}
	}
	return cleared
}

func assertAuthCookiesCleared(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	cleared := clearedCookies(w)
	for _, name := range []string{constants.CookieAccessToken, constants.CookieRefreshToken} {
		if !cleared[name] {
			t.Errorf("response does not clear the %s cookie", name)
		}
	}
}

// TestAuthHandler_Logout_EndsTheSession is a regression test: logout used to
// only clear the cookies, so a copied token kept working until it expired.
func TestAuthHandler_Logout_EndsTheSession(t *testing.T) {
	tests := []struct {
		name        string
		prepare     func(*http.Request)
		wantAccess  string
		wantRefresh string
	}{
		{
			name: "cookies",
			prepare: func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: constants.CookieAccessToken, Value: "access-cookie"})
				r.AddCookie(&http.Cookie{Name: constants.CookieRefreshToken, Value: "refresh-cookie"})
			},
			wantAccess:  "access-cookie",
			wantRefresh: "refresh-cookie",
		},
		{
			name: "bearer header",
			prepare: func(r *http.Request) {
				r.Header.Set(constants.AuthorizationHeader, constants.BearerPrefix+"access-header")
			},
			wantAccess: "access-header",
		},
		{
			name: "cookie wins over the header",
			prepare: func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: constants.CookieAccessToken, Value: "access-cookie"})
				r.Header.Set(constants.AuthorizationHeader, constants.BearerPrefix+"access-header")
			},
			wantAccess: "access-cookie",
		},
		{name: "no tokens at all", prepare: func(*http.Request) {}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &recordingSessions{}
			req := httptest.NewRequest(http.MethodPost, "/logout", nil)
			tt.prepare(req)
			w := httptest.NewRecorder()

			newAuthTestRouter(svc, uuid.Nil()).ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body %s", w.Code, w.Body)
			}
			if svc.calls != 1 || svc.accessToken != tt.wantAccess || svc.refreshToken != tt.wantRefresh {
				t.Errorf("Logout() called %d times with (%q, %q), want once with (%q, %q)",
					svc.calls, svc.accessToken, svc.refreshToken, tt.wantAccess, tt.wantRefresh)
			}
			assertAuthCookiesCleared(t, w)
		})
	}
}

// A failure to end the session must not be reported as a successful logout,
// but the browser still has to drop its cookies.
func TestAuthHandler_Logout_StoreFailure(t *testing.T) {
	svc := &recordingSessions{err: errors.New("redis: connection refused")}
	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	req.AddCookie(&http.Cookie{Name: constants.CookieRefreshToken, Value: "refresh-cookie"})
	w := httptest.NewRecorder()

	newAuthTestRouter(svc, uuid.Nil()).ServeHTTP(w, req)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500; body %s", w.Code, w.Body)
	}
	assertAuthCookiesCleared(t, w)
}

func TestAuthHandler_LogoutAll(t *testing.T) {
	userID := uuid.NewV7()

	t.Run("revokes the sessions of the current user", func(t *testing.T) {
		svc := &recordingSessions{}
		w := httptest.NewRecorder()

		newAuthTestRouter(svc, userID).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/logout-all", nil))

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body %s", w.Code, w.Body)
		}
		if svc.revokedUser != userID {
			t.Errorf("RevokeAll() user = %s, want %s", svc.revokedUser, userID)
		}
		assertAuthCookiesCleared(t, w)
	})

	t.Run("needs an authenticated user", func(t *testing.T) {
		svc := &recordingSessions{}
		w := httptest.NewRecorder()

		newAuthTestRouter(svc, uuid.Nil()).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/logout-all", nil))

		if w.Code != http.StatusUnauthorized || svc.calls != 0 {
			t.Fatalf("status = %d with %d service calls, want 401 and none", w.Code, svc.calls)
		}
	})

	t.Run("store failure keeps the cookies", func(t *testing.T) {
		svc := &recordingSessions{err: errors.New("redis: connection refused")}
		w := httptest.NewRecorder()

		newAuthTestRouter(svc, userID).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/logout-all", nil))

		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500; body %s", w.Code, w.Body)
		}
		// Nothing was revoked, so this session is still the user's way back in.
		if len(clearedCookies(w)) != 0 {
			t.Errorf("cookies cleared although no session was revoked: %v", clearedCookies(w))
		}
	})
}
