package bootstrap

import (
	"context"
	"net"
	"strconv"
	"time"

	"dexter/pkg/core/logger"
	"dexter/pkg/core/telemetry"
	"dexter/services/api/internal/config"

	"go.uber.org/zap"
)

// telemetryServiceName names this service in its telemetry when
// telemetry.service_name is left empty.
const telemetryServiceName = "api"

// telemetryFlushTimeout bounds how long a shutdown waits for buffered spans
// and metrics to reach the collector.
const telemetryFlushTimeout = 5 * time.Second

// ProvideTelemetry sets up OpenTelemetry for the service and provides the
// function that flushes it on shutdown. Trace IDs are generated, propagated
// and logged whatever the configuration; spans and metrics are exported only
// when telemetry.enabled is set, and then a missing or malformed
// telemetry.endpoint is a startup error.
func ProvideTelemetry(cfg *config.Config) (telemetry.ShutdownFunc, error) {
	sampleRatio := 1.0
	if cfg.Telemetry.SampleRatio != nil {
		sampleRatio = *cfg.Telemetry.SampleRatio
	}

	if cfg.Telemetry.ServiceName == "" {
		cfg.Telemetry.ServiceName = telemetryServiceName
	}

	return telemetry.Setup(context.Background(), telemetry.Config{
		Enabled:     cfg.Telemetry.Enabled,
		Endpoint:    cfg.Telemetry.Endpoint,
		ServiceName: cfg.Telemetry.ServiceName,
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

// telemetryServerName is how the HTTP server is named on its spans and
// metrics: the telemetry service name and the port it listens on. A fixed
// name keeps clients from multiplying the metric series through the Host header.
func telemetryServerName(cfg *config.Config) string {
	return net.JoinHostPort(cfg.Telemetry.ServiceName, strconv.Itoa(cfg.Server.Port))
}
