package httputil

import (
	"context"
	"time"

	"dexter/pkg/core/logger"

	"go.uber.org/zap"
)

// RequestInfo holds information about an HTTP request.
type RequestInfo struct {
	Method       string
	Path         string
	StatusCode   int
	ClientIP     string
	Latency      time.Duration
	UserAgent    string
	ErrorMessage string
}

// LogRequest logs an HTTP request. ctx is the request context: the entry
// carries its request ID and the trace and span IDs of its active span.
// Framework-agnostic core logic, usable by adapters for Gin/Fiber/Chi, etc.
func LogRequest(ctx context.Context, info *RequestInfo) {
	// Skip logging for health checks
	if shouldSkipLog(info.Path) {
		return
	}

	// Format the latency
	latency := info.Latency.Round(time.Millisecond)

	// Build concise log fields
	fields := []zap.Field{
		zap.String("request_id", RequestIDFromContext(ctx)),
		zap.String("method", info.Method),
		zap.String("path", info.Path),
		zap.Int("status", info.StatusCode),
		zap.String("ip", info.ClientIP),
		zap.String("latency", latency.String()),
	}

	// Include the error message if present
	if info.ErrorMessage != "" {
		fields = append(fields, zap.String("error", info.ErrorMessage))
	}

	// Choose the log level based on the status code
	log := logger.Ctx(ctx)
	if info.StatusCode >= 500 {
		log.Error("HTTP", fields...)
	} else if info.StatusCode >= 400 {
		log.Warn("HTTP", fields...)
	} else {
		log.Info("HTTP", fields...)
	}
}

// shouldSkipLog reports whether logging should be skipped for the given path.
func shouldSkipLog(path string) bool {
	// Health checks and the root path are polled by gateways and probes.
	return path == "/health" || path == "/"
}
