package bootstrap

import (
	"context"
	"time"

	"dexter/pkg/core/logger"
	"dexter/pkg/core/telemetry"
	"dexter/services/worker/internal/config"

	"go.uber.org/zap"
)

// telemetryServiceName names this service in its telemetry when
// telemetry.service_name is left empty.
const telemetryServiceName = "worker"

// telemetryFlushTimeout bounds how long a shutdown waits for buffered spans
// and metrics to reach the collector.
const telemetryFlushTimeout = 5 * time.Second

// setupTelemetry sets up OpenTelemetry for the worker and returns the function
// that flushes it on shutdown. Trace IDs are generated, propagated and logged
// whatever the configuration; spans and metrics are exported only when
// telemetry.enabled is set, and then a missing or malformed
// telemetry.endpoint is a startup error.
func setupTelemetry(cfg *config.Config) (telemetry.ShutdownFunc, error) {
	serviceName := cfg.Telemetry.ServiceName
	if serviceName == "" {
		serviceName = telemetryServiceName
	}
	sampleRatio := 1.0
	if cfg.Telemetry.SampleRatio != nil {
		sampleRatio = *cfg.Telemetry.SampleRatio
	}

	return telemetry.Setup(context.Background(), telemetry.Config{
		Enabled:     cfg.Telemetry.Enabled,
		Endpoint:    cfg.Telemetry.Endpoint,
		ServiceName: serviceName,
		SampleRatio: sampleRatio,
	})
}

// flushTelemetry sends what is still buffered, waiting at most
// telemetryFlushTimeout: an unreachable collector must not hold up a shutdown.
func flushTelemetry(shutdown telemetry.ShutdownFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), telemetryFlushTimeout)
	defer cancel()

	if err := shutdown(ctx); err != nil {
		logger.Warn("Failed to flush telemetry", zap.Error(err))
	}
}
