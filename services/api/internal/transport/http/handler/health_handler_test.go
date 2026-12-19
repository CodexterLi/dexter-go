package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gin-gonic/gin"
)

func checkHealth(t *testing.T, checks map[string]HealthCheck) (int, healthResponse, string) {
	t.Helper()

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/health", nil)

	NewHealthHandler(checks).Check(c)

	var body healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	return rec.Code, body, rec.Body.String()
}

func TestHealthHandler_Check(t *testing.T) {
	gin.SetMode(gin.TestMode)

	healthy := func(context.Context) error { return nil }
	down := func(context.Context) error { return errors.New("dial tcp 10.0.0.5:5432: connection refused") }

	tests := []struct {
		name       string
		checks     map[string]HealthCheck
		wantStatus int
		wantBody   healthResponse
	}{
		{
			name:       "every probe passes",
			checks:     map[string]HealthCheck{"db": healthy, "redis": healthy},
			wantStatus: http.StatusOK,
			wantBody:   healthResponse{Status: "ok", Checks: map[string]bool{"db": true, "redis": true}},
		},
		{
			name:       "one probe fails",
			checks:     map[string]HealthCheck{"db": healthy, "redis": down},
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   healthResponse{Status: "degraded", Checks: map[string]bool{"db": true, "redis": false}},
		},
		{
			name:       "no probes registered",
			checks:     map[string]HealthCheck{},
			wantStatus: http.StatusOK,
			wantBody:   healthResponse{Status: "ok", Checks: map[string]bool{}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, body, raw := checkHealth(t, tt.checks)

			if status != tt.wantStatus {
				t.Errorf("status = %d, want %d", status, tt.wantStatus)
			}
			if !reflect.DeepEqual(body, tt.wantBody) {
				t.Errorf("body = %+v, want %+v", body, tt.wantBody)
			}
			if strings.Contains(raw, "connection refused") {
				t.Errorf("response leaked the probe error: %s", raw)
			}
		})
	}
}

// TestHealthHandler_Check_BoundsHungProbe runs on synctest's fake clock: a probe
// that never answers must be cut off at healthCheckTimeout instead of stalling
// the endpoint (and with it the load balancer's health check).
func TestHealthHandler_Check_BoundsHungProbe(t *testing.T) {
	gin.SetMode(gin.TestMode)

	synctest.Test(t, func(t *testing.T) {
		hung := func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}

		start := time.Now()
		status, body, _ := checkHealth(t, map[string]HealthCheck{"db": hung})

		if elapsed := time.Since(start); elapsed != healthCheckTimeout {
			t.Errorf("Check() took %v, want exactly the %v probe timeout", elapsed, healthCheckTimeout)
		}
		if status != http.StatusServiceUnavailable || body.Status != "degraded" || body.Checks["db"] {
			t.Errorf("status = %d, body = %+v, want 503 degraded with db=false", status, body)
		}
	})
}
