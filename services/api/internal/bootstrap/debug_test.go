package bootstrap

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewDebugServer_Disabled(t *testing.T) {
	if srv := newDebugServer(""); srv != nil {
		t.Fatalf("newDebugServer(\"\") = %v, want nil", srv)
	}
}

func TestNewDebugServer_ServesProfiles(t *testing.T) {
	srv := newDebugServer("127.0.0.1:6060")
	if srv == nil {
		t.Fatal("newDebugServer() = nil, want server")
	}

	tests := []struct {
		name       string
		path       string
		wantStatus int
	}{
		{name: "index", path: "/debug/pprof/", wantStatus: http.StatusOK},
		{name: "goroutine leak profile", path: "/debug/pprof/goroutineleak?debug=1", wantStatus: http.StatusOK},
		{name: "goroutine profile", path: "/debug/pprof/goroutine?debug=1", wantStatus: http.StatusOK},
		{name: "unknown profile", path: "/debug/pprof/does-not-exist", wantStatus: http.StatusNotFound},
		{name: "outside the debug prefix", path: "/api/v1/users/me", wantStatus: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)

			srv.Handler.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("GET %s status = %d, want %d", tt.path, rec.Code, tt.wantStatus)
			}
		})
	}
}
