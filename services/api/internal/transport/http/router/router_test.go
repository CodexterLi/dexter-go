package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	baseconfig "dexter/pkg/core/config"
	"dexter/pkg/http/httputil"
	"dexter/services/api/internal/config"
	"dexter/services/api/internal/constants"
	"dexter/services/api/internal/transport/http/handler"
	mcptransport "dexter/services/api/internal/transport/mcp"

	"github.com/gin-gonic/gin"
)

// TestSetup_CORSPreflight is a regression test: OPTIONS requests match no
// route, so CORS must run as global middleware to answer the preflight.
func TestSetup_CORSPreflight(t *testing.T) {
	cfg := &config.Config{}
	cfg.Server.Mode = gin.TestMode
	cfg.CORS = baseconfig.CORSConfig{
		AllowedOrigins: []string{"http://localhost:3000"},
		AllowedMethods: []string{"GET", "POST"},
		AllowedHeaders: []string{"Content-Type"},
	}
	r := Setup(&Dependencies{Config: cfg, Handlers: &Handlers{}})

	req := httptest.NewRequest(http.MethodOptions, "/api/v1/users/me", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:3000" {
		t.Fatalf("Access-Control-Allow-Origin = %q, want %q", got, "http://localhost:3000")
	}
}

// TestSetup_RequestID checks that the request ID is part of the global chain:
// responses that never reach a route handler (404, CORS preflight) carry it
// too, and cross-origin scripts are allowed to read it. Browsers hide response
// headers CORS does not expose, so Retry-After has to be listed as well, or a
// cross-origin frontend cannot tell how long a 429 asks it to wait.
func TestSetup_RequestID(t *testing.T) {
	cfg := &config.Config{}
	cfg.Server.Mode = gin.TestMode
	cfg.CORS = baseconfig.CORSConfig{AllowedOrigins: []string{"http://localhost:5173"}}
	r := Setup(&Dependencies{Config: cfg, Handlers: &Handlers{}})

	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
	}{
		{"unknown route", http.MethodGet, "/no-such-route", http.StatusNotFound},
		{"CORS preflight", http.MethodOptions, "/api/v1/users/me", http.StatusNoContent},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			req.Header.Set("Origin", "http://localhost:5173")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", w.Code, tt.wantStatus)
			}
			if w.Header().Get(httputil.HeaderRequestID) == "" {
				t.Error("response has no X-Request-ID header")
			}
			exposed := strings.Split(w.Header().Get("Access-Control-Expose-Headers"), ", ")
			for _, header := range []string{httputil.HeaderRequestID, "Retry-After"} {
				if !slices.Contains(exposed, header) {
					t.Errorf("Access-Control-Expose-Headers = %q, want it to list %s", exposed, header)
				}
			}
		})
	}
}

// TestSetup_CrossOriginWrite checks that CSRF protection is part of the global
// chain: browser writes from origins outside cors.allowed_origins are rejected
// before routing, while trusted origins and non-browser clients pass through.
func TestSetup_CrossOriginWrite(t *testing.T) {
	cfg := &config.Config{}
	cfg.Server.Mode = gin.TestMode
	cfg.CORS = baseconfig.CORSConfig{AllowedOrigins: []string{"http://localhost:3000"}}
	r := Setup(&Dependencies{Config: cfg, Handlers: &Handlers{}})

	tests := []struct {
		name         string
		origin       string
		secFetchSite string
		wantStatus   int
	}{
		{
			name:         "untrusted origin is rejected",
			origin:       "https://evil.example.net",
			secFetchSite: "cross-site",
			wantStatus:   http.StatusForbidden,
		},
		{
			name:         "trusted origin reaches routing",
			origin:       "http://localhost:3000",
			secFetchSite: "cross-site",
			wantStatus:   http.StatusNotFound,
		},
		{
			name:       "non-browser client reaches routing",
			wantStatus: http.StatusNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// An unknown path keeps the test independent of any handler: passing
			// the middleware chain ends in the 404 route.
			req := httptest.NewRequest(http.MethodPost, "/api/v1/does-not-exist", nil)
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			if tt.secFetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tt.secFetchSite)
			}
			w := httptest.NewRecorder()

			r.ServeHTTP(w, req)

			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", w.Code, tt.wantStatus, w.Body.String())
			}
		})
	}
}

// TestSetup_InvalidCORSOrigin checks that a malformed origin fails fast at
// startup instead of silently disabling CSRF protection for that origin.
func TestSetup_InvalidCORSOrigin(t *testing.T) {
	cfg := &config.Config{}
	cfg.Server.Mode = gin.TestMode
	cfg.CORS = baseconfig.CORSConfig{AllowedOrigins: []string{"localhost:3000"}}

	defer func() {
		if recovered := recover(); recovered == nil {
			t.Fatal("Setup() did not panic on an origin without a scheme")
		}
	}()

	Setup(&Dependencies{Config: cfg, Handlers: &Handlers{}})
}

func TestConfigureTrustedProxy_PlatformAlias(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name     string
		platform string
		want     string
	}{
		{name: "cloudflare", platform: "cloudflare", want: gin.PlatformCloudflare},
		{name: "flyio", platform: "flyio", want: gin.PlatformFlyIO},
		{name: "gae alias", platform: "gae", want: gin.PlatformGoogleAppEngine},
		{name: "custom", platform: "X-Real-IP", want: "X-Real-IP"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := gin.New()
			configureTrustedProxy(r, []string{}, tt.platform)

			if r.TrustedPlatform != tt.want {
				t.Fatalf("TrustedPlatform = %q, want %q", r.TrustedPlatform, tt.want)
			}
		})
	}
}

func TestConfigureTrustedProxy_InvalidCIDR(t *testing.T) {
	gin.SetMode(gin.TestMode)

	defer func() {
		if recovered := recover(); recovered == nil {
			t.Fatalf("expected panic")
		}
	}()

	r := gin.New()
	configureTrustedProxy(r, []string{"invalid-cidr"}, "")
}

// countingLimiter refuses every request after the first `allow` per key. It
// remembers how long the last call was given to answer.
type countingLimiter struct {
	allow   int
	counts  map[string]int
	timeout time.Duration
}

func (l *countingLimiter) Allow(ctx context.Context, key string, _ int, _ time.Duration) (bool, time.Duration, error) {
	l.counts[key]++
	if deadline, ok := ctx.Deadline(); ok {
		l.timeout = time.Until(deadline)
	}
	return l.counts[key] <= l.allow, 30 * time.Second, nil
}

// TestSetup_RateLimits checks where the two rate_limit rules apply: the general
// one on everything under /api/v1, the stricter one only on the endpoints that
// hand out tokens, and neither on the system endpoints.
func TestSetup_RateLimits(t *testing.T) {
	newRouter := func(enabled bool, limiter *countingLimiter) *gin.Engine {
		cfg := &config.Config{}
		cfg.Server.Mode = gin.TestMode
		cfg.RateLimit = config.RateLimitConfig{
			Enabled: enabled,
			Timeout: 75 * time.Millisecond,
			Auth:    config.RateLimitRule{Requests: 1, Window: time.Minute},
			API:     config.RateLimitRule{Requests: 1, Window: time.Minute},
		}
		return Setup(&Dependencies{
			Config:      cfg,
			RateLimiter: limiter,
			Handlers: &Handlers{
				Auth:   handler.NewAuthHandler(nil, nil, handler.NewAuthCookies(&baseconfig.CookieConfig{})),
				Health: handler.NewHealthHandler(nil),
			},
			AuthMiddleware: func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) },
		})
	}
	serve := func(r *gin.Engine, method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	t.Run("each rule keeps its own count", func(t *testing.T) {
		limiter := &countingLimiter{allow: 2, counts: map[string]int{}}
		r := newRouter(true, limiter)

		// A sign-in endpoint counts against both rules, any other API route against the general one only.
		serve(r, http.MethodPost, "/api/v1/auth/wallet/nonce")
		serve(r, http.MethodGet, "/api/v1/auth/me")
		serve(r, http.MethodGet, "/health")

		want := map[string]int{"api:192.0.2.1": 2, "auth:192.0.2.1": 1}
		if !reflect.DeepEqual(limiter.counts, want) {
			t.Errorf("counted requests = %v, want %v", limiter.counts, want)
		}
		// rate_limit.timeout bounds every limiter call.
		if limiter.timeout <= 0 || limiter.timeout > 75*time.Millisecond {
			t.Errorf("the limiter was given %v to answer, want at most rate_limit.timeout (75ms)", limiter.timeout)
		}
	})

	t.Run("a refused request gets the shared 429 body", func(t *testing.T) {
		r := newRouter(true, &countingLimiter{allow: 0, counts: map[string]int{}})

		w := serve(r, http.MethodPost, "/api/v1/auth/wallet/login")

		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("status = %d, want 429; body %s", w.Code, w.Body)
		}
		if got := w.Header().Get("Retry-After"); got != "30" {
			t.Errorf("Retry-After = %q, want 30", got)
		}
		if w.Header().Get(httputil.HeaderRequestID) == "" {
			t.Error("the 429 response carries no request ID")
		}
		// A path that matches no route never enters the group, so it is answered 404 and not counted.
		if w := serve(r, http.MethodGet, "/api/v1/does-not-exist"); w.Code != http.StatusNotFound {
			t.Errorf("unknown route: status = %d, want 404", w.Code)
		}
	})

	t.Run("disabled", func(t *testing.T) {
		limiter := &countingLimiter{allow: 0, counts: map[string]int{}}
		r := newRouter(false, limiter)

		if w := serve(r, http.MethodPost, "/api/v1/auth/wallet/nonce"); w.Code == http.StatusTooManyRequests {
			t.Fatalf("status = 429 although rate_limit.enabled is false")
		}
		if len(limiter.counts) != 0 {
			t.Errorf("limiter was consulted although disabled: %v", limiter.counts)
		}
	})
}

// TestSetup_OAuthRoutes checks where the authorization server of the MCP
// endpoint is mounted and which rate limits its endpoints count against.
func TestSetup_OAuthRoutes(t *testing.T) {
	newRouter := func(oauth *handler.OAuthHandler, limiter *countingLimiter) *gin.Engine {
		cfg := &config.Config{}
		cfg.Server.Mode = gin.TestMode
		cfg.RateLimit = config.RateLimitConfig{
			Enabled: true,
			Auth:    config.RateLimitRule{Requests: 1, Window: time.Minute},
			API:     config.RateLimitRule{Requests: 1, Window: time.Minute},
		}
		return Setup(&Dependencies{Config: cfg, RateLimiter: limiter, Handlers: &Handlers{}, MCP: &MCPEndpoint{
			Auth: func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) }, Handler: http.NotFoundHandler(), OAuth: oauth,
		}})
	}
	serve := func(r *gin.Engine, method, path string) int {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w.Code
	}
	endpoints := []struct{ method, path string }{
		{http.MethodGet, "/.well-known/oauth-protected-resource"},
		{http.MethodGet, "/.well-known/oauth-protected-resource/mcp"},
		{http.MethodGet, "/.well-known/oauth-authorization-server"},
		{http.MethodGet, "/oauth/authorize"},
		{http.MethodPost, "/oauth/authorize"},
		{http.MethodPost, "/oauth/token"},
	}

	t.Run("absent without OAuth", func(t *testing.T) {
		r := newRouter(nil, &countingLimiter{allow: 100, counts: map[string]int{}})
		for _, endpoint := range endpoints {
			if code := serve(r, endpoint.method, endpoint.path); code != http.StatusNotFound {
				t.Errorf("%s %s = %d, want 404 when mcp.oauth is off", endpoint.method, endpoint.path, code)
			}
		}
	})

	t.Run("rate limits", func(t *testing.T) {
		for _, tt := range []struct {
			method, path string
			want         map[string]int
		}{
			// Read by every client before anything else: the general limit.
			{http.MethodGet, "/.well-known/oauth-protected-resource/mcp", map[string]int{"api:192.0.2.1": 1}},
			{http.MethodGet, "/.well-known/oauth-authorization-server", map[string]int{"api:192.0.2.1": 1}},
			// Called by programs on behalf of many users from one address.
			{http.MethodPost, "/oauth/token", map[string]int{"api:192.0.2.1": 1}},
			// May make this server fetch a client's metadata: the strict limit on top.
			{http.MethodGet, "/oauth/authorize", map[string]int{"api:192.0.2.1": 1, "auth:192.0.2.1": 1}},
			{http.MethodPost, "/oauth/authorize", map[string]int{"api:192.0.2.1": 1, "auth:192.0.2.1": 1}},
		} {
			limiter := &countingLimiter{allow: 100, counts: map[string]int{}}
			if code := serve(newRouter(&handler.OAuthHandler{}, limiter), tt.method, tt.path); code == http.StatusNotFound {
				t.Errorf("%s %s is not routed", tt.method, tt.path)
			}
			if !reflect.DeepEqual(limiter.counts, tt.want) {
				t.Errorf("%s %s counted %v, want %v", tt.method, tt.path, limiter.counts, tt.want)
			}
		}
	})
}

// TestSetup_MCPEndpoint checks the plumbing around the MCP endpoint: it exists
// only when configured, sits behind its authentication, and is handed the user
// the request authenticated as.
func TestSetup_MCPEndpoint(t *testing.T) {
	userID := uuid.NewV7()
	newRouter := func(endpoint *MCPEndpoint) *gin.Engine {
		cfg := &config.Config{}
		cfg.Server.Mode = gin.TestMode
		return Setup(&Dependencies{Config: cfg, Handlers: &Handlers{}, MCP: endpoint})
	}
	post := func(r *gin.Engine, apiKey string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
		if apiKey != "" {
			req.Header.Set("X-Api-Key", apiKey)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	t.Run("switched off", func(t *testing.T) {
		if w := post(newRouter(nil), ""); w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 when the endpoint is not configured", w.Code)
		}
	})

	t.Run("the handler is told who authenticated", func(t *testing.T) {
		var (
			seen  uuid.UUID
			found bool
		)
		endpoint := &MCPEndpoint{
			Auth: func(c *gin.Context) { c.Set(constants.ContextKeyUserID, userID) },
			Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				seen, found = mcptransport.UserIDFromContext(r.Context())
			}),
		}

		post(newRouter(endpoint), "")

		if !found || seen != userID {
			t.Fatalf("the MCP handler saw user %s (found %v), want %s", seen, found, userID)
		}
	})

	t.Run("unauthenticated requests never reach the handler", func(t *testing.T) {
		reached := false
		endpoint := &MCPEndpoint{
			Auth:    func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) },
			Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }),
		}

		w := post(newRouter(endpoint), "")

		if w.Code != http.StatusUnauthorized || reached {
			t.Fatalf("status = %d, handler reached = %v, want 401 and not reached", w.Code, reached)
		}
	})
}
