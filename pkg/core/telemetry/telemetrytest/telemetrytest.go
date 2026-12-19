// Package telemetrytest sets up telemetry for a test: everything is recorded
// in memory and nothing touches the network.
package telemetrytest

import (
	"context"
	"testing"

	"dexter/pkg/core/telemetry"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// Record runs telemetry.Setup with export switched on and every new trace
// recorded. It returns where finished spans arrive and the reader to collect
// metrics from. The setup is undone when the test ends.
//
// Setup installs process-wide providers, so tests using Record must not run in
// parallel, and whatever captures a tracer or meter at construction (the Trace
// middleware, a database client) has to be built after the call.
func Record(t testing.TB) (*tracetest.InMemoryExporter, *sdkmetric.ManualReader) {
	t.Helper()

	spans := tracetest.NewInMemoryExporter()
	metrics := sdkmetric.NewManualReader()
	shutdown, err := telemetry.Setup(t.Context(), telemetry.Config{
		Enabled:     true,
		Endpoint:    "http://collector.invalid:4318", // never contacted: both exporters are replaced
		ServiceName: "test",
		SampleRatio: 1,
	}, telemetry.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(spans)), telemetry.WithMetricReader(metrics))
	if err != nil {
		t.Fatalf("telemetry.Setup() error = %v", err)
	}
	t.Cleanup(func() { _ = shutdown(context.Background()) })
	return spans, metrics
}
