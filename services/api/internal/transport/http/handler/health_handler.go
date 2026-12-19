package handler

import (
	"context"
	"net/http"
	"time"

	"dexter/pkg/http/response"

	"github.com/gin-gonic/gin"
)

// healthCheckTimeout bounds each probe so a hung dependency cannot stall the endpoint.
const healthCheckTimeout = 2 * time.Second

// HealthCheck probes one backing dependency (database, cache, ...).
type HealthCheck func(ctx context.Context) error

type healthResponse struct {
	Status string          `json:"status"`
	Checks map[string]bool `json:"checks"`
}

// HealthHandler reports process liveness plus the reachability of backing
// dependencies. The probes are injected by bootstrap, so this package never
// imports infrastructure types.
type HealthHandler struct {
	checks map[string]HealthCheck
}

// NewHealthHandler creates a HealthHandler from named probes.
func NewHealthHandler(checks map[string]HealthCheck) *HealthHandler {
	return &HealthHandler{checks: checks}
}

// Check runs every probe and returns 503 if any of them fails.
func (h *HealthHandler) Check(c *gin.Context) {
	ctx := c.Request.Context()

	resp := healthResponse{Status: "ok", Checks: make(map[string]bool, len(h.checks))}
	status := http.StatusOK
	for name, check := range h.checks {
		checkCtx, cancel := context.WithTimeout(ctx, healthCheckTimeout)
		ok := check(checkCtx) == nil
		cancel()
		resp.Checks[name] = ok
		if !ok {
			resp.Status = "degraded"
			status = http.StatusServiceUnavailable
		}
	}

	response.JSON(c, status, resp)
}
