package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

const (
	testTrustedOrigin   = "https://app.example.com"
	testUntrustedOrigin = "https://evil.example.net"
)

func TestCrossOriginProtection(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name           string
		trustedOrigins []string
		method         string
		secFetchSite   string
		origin         string
		wantStatus     int
	}{
		{
			name:           "safe method from another site is allowed",
			trustedOrigins: []string{testTrustedOrigin},
			method:         http.MethodGet,
			secFetchSite:   "cross-site",
			origin:         testUntrustedOrigin,
			wantStatus:     http.StatusOK,
		},
		{
			name:           "non-browser client without fetch metadata is allowed",
			trustedOrigins: []string{testTrustedOrigin},
			method:         http.MethodPost,
			wantStatus:     http.StatusOK,
		},
		{
			name:           "same-origin write is allowed",
			trustedOrigins: []string{testTrustedOrigin},
			method:         http.MethodPost,
			secFetchSite:   "same-origin",
			wantStatus:     http.StatusOK,
		},
		{
			name:           "cross-site write from a trusted origin is allowed",
			trustedOrigins: []string{testTrustedOrigin},
			method:         http.MethodPost,
			secFetchSite:   "cross-site",
			origin:         testTrustedOrigin,
			wantStatus:     http.StatusOK,
		},
		{
			name:           "cross-site write from an untrusted origin is rejected",
			trustedOrigins: []string{testTrustedOrigin},
			method:         http.MethodPost,
			secFetchSite:   "cross-site",
			origin:         testUntrustedOrigin,
			wantStatus:     http.StatusForbidden,
		},
		{
			name:           "same-site write from an untrusted sibling origin is rejected",
			trustedOrigins: []string{testTrustedOrigin},
			method:         http.MethodDelete,
			secFetchSite:   "same-site",
			origin:         "https://other.example.com",
			wantStatus:     http.StatusForbidden,
		},
		{
			name:           "origin mismatch without fetch metadata is rejected",
			trustedOrigins: []string{testTrustedOrigin},
			method:         http.MethodPost,
			origin:         testUntrustedOrigin,
			wantStatus:     http.StatusForbidden,
		},
		{
			name:           "cors wildcard does not trust cross-site writes",
			trustedOrigins: []string{"*"},
			method:         http.MethodPost,
			secFetchSite:   "cross-site",
			origin:         testUntrustedOrigin,
			wantStatus:     http.StatusForbidden,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			protection, err := CrossOriginProtection(tt.trustedOrigins)
			if err != nil {
				t.Fatalf("CrossOriginProtection() error = %v", err)
			}

			r := gin.New()
			r.Use(protection)
			r.Any("/resource", func(c *gin.Context) { c.Status(http.StatusOK) })

			req := httptest.NewRequest(tt.method, "https://api.example.com/resource", nil)
			if tt.secFetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tt.secFetchSite)
			}
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			rec := httptest.NewRecorder()

			r.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tt.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestCrossOriginProtection_InvalidOrigin(t *testing.T) {
	tests := []struct {
		name   string
		origin string
	}{
		{name: "missing scheme", origin: "app.example.com"},
		{name: "has path", origin: "https://app.example.com/login"},
		{name: "trailing slash", origin: "https://app.example.com/"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := CrossOriginProtection([]string{tt.origin}); err == nil {
				t.Fatalf("CrossOriginProtection(%q) error = nil, want error", tt.origin)
			}
		})
	}
}
