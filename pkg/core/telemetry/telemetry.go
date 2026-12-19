// Package telemetry sets up OpenTelemetry for one binary: W3C Trace Context
// propagation, a tracer provider and a meter provider.
//
// Setup always installs a real tracer provider, so every span has a valid trace
// ID and span ID for the logs and for the next service, whether or not anything
// is exported. Exporters (OTLP over HTTP) are attached only when Config.Enabled
// is set; they work in the background and never fail or delay the caller.
//
// The providers are installed as the OpenTelemetry globals. Instrumentation
// reaches them through otel.Tracer, otel.Meter and otel.GetTextMapPropagator,
// which is also what the maintained instrumentation libraries use by default.
//
// The package is mechanism only: it loads no configuration and knows no
// service. Each binary calls Setup once before it starts serving and the
// returned ShutdownFunc after it stopped.
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"path"
	"strings"

	"dexter/pkg/core/logger"

	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
)

// OTLP/HTTP paths of the two signals, appended to Config.Endpoint.
const (
	tracesPath  = "v1/traces"
	metricsPath = "v1/metrics"
)

// Config is what Setup needs to know. The caller reads it from its own settings.
type Config struct {
	// Enabled exports traces and metrics to the collector at Endpoint. When
	// false nothing leaves the process, but trace IDs are still generated,
	// propagated and available to the logs.
	Enabled bool
	// Endpoint is the OTLP/HTTP base URL of the collector, such as
	// http://localhost:4318. Required when Enabled.
	Endpoint string
	// ServiceName is the service.name of every span and metric.
	ServiceName string
	// SampleRatio is the share of new traces recorded, from 0 to 1. A trace
	// started by a caller keeps the caller's decision.
	SampleRatio float64
}

// ShutdownFunc flushes what is still buffered and stops the exporters. Call it
// once, after the servers stopped, with a context that bounds the wait.
type ShutdownFunc func(ctx context.Context) error

// Option replaces a part of what Setup builds. Tests use the options to
// capture telemetry in memory instead of sending it to a collector.
type Option func(*options)

type options struct {
	spanProcessor sdktrace.SpanProcessor
	metricReader  sdkmetric.Reader
}

// WithSpanProcessor makes an enabled Setup hand finished spans to processor
// instead of the OTLP exporter.
func WithSpanProcessor(processor sdktrace.SpanProcessor) Option {
	return func(o *options) { o.spanProcessor = processor }
}

// WithMetricReader makes an enabled Setup collect metrics through reader
// instead of the periodic OTLP exporter.
func WithMetricReader(reader sdkmetric.Reader) Option {
	return func(o *options) { o.metricReader = reader }
}

// Setup installs the global propagator (W3C Trace Context), tracer provider
// and meter provider, starts the Go runtime metrics and returns the function
// that shuts everything down.
//
// It fails on a configuration that could not work: no service name, a sample
// ratio outside 0..1, or Enabled with a missing or malformed Endpoint. An
// unreachable collector is not an error: exports are retried in the background
// and failures are logged.
func Setup(ctx context.Context, cfg Config, opts ...Option) (ShutdownFunc, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}

	if cfg.ServiceName == "" {
		return nil, errors.New("telemetry: service name is required")
	}
	if math.IsNaN(cfg.SampleRatio) || cfg.SampleRatio < 0 || cfg.SampleRatio > 1 {
		return nil, fmt.Errorf("telemetry: sample ratio %v is outside 0..1", cfg.SampleRatio)
	}
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(semconv.ServiceName(cfg.ServiceName)))
	if err != nil {
		return nil, fmt.Errorf("telemetry: resource: %w", err)
	}

	traceOpts := []sdktrace.TracerProviderOption{sdktrace.WithResource(res), sdktrace.WithSampler(newSampler(cfg))}
	meterOpts := []sdkmetric.Option{sdkmetric.WithResource(res)}
	if cfg.Enabled {
		processor, reader, err := newExporters(ctx, cfg.Endpoint, o)
		if err != nil {
			return nil, err
		}
		traceOpts = append(traceOpts, sdktrace.WithSpanProcessor(processor))
		meterOpts = append(meterOpts, sdkmetric.WithReader(reader))
	}

	tracerProvider := sdktrace.NewTracerProvider(traceOpts...)
	meterProvider := sdkmetric.NewMeterProvider(meterOpts...)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	otel.SetTracerProvider(tracerProvider)
	otel.SetMeterProvider(meterProvider)
	// Export failures surface here, away from any request.
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		logger.Warn("Telemetry error", zap.Error(err))
	}))
	if err := runtime.Start(runtime.WithMeterProvider(meterProvider)); err != nil {
		return nil, fmt.Errorf("telemetry: runtime metrics: %w", err)
	}

	return func(ctx context.Context) error {
		return errors.Join(tracerProvider.Shutdown(ctx), meterProvider.Shutdown(ctx))
	}, nil
}

// newExporters returns where finished spans and collected metrics go: the
// replacements given as options, or OTLP/HTTP exporters for the collector at
// endpoint. Creating an exporter does not connect to the collector.
func newExporters(ctx context.Context, endpoint string, o options) (sdktrace.SpanProcessor, sdkmetric.Reader, error) {
	base, err := parseEndpoint(endpoint)
	if err != nil {
		return nil, nil, err
	}

	processor, reader := o.spanProcessor, o.metricReader
	if processor == nil {
		traceOpts := []otlptracehttp.Option{
			otlptracehttp.WithEndpoint(base.Host),
			otlptracehttp.WithURLPath(path.Join("/", base.Path, tracesPath)),
		}
		if base.Scheme == "http" {
			traceOpts = append(traceOpts, otlptracehttp.WithInsecure())
		}
		exporter, err := otlptracehttp.New(ctx, traceOpts...)
		if err != nil {
			return nil, nil, fmt.Errorf("telemetry: trace exporter: %w", err)
		}
		processor = sdktrace.NewBatchSpanProcessor(exporter)
	}
	if reader == nil {
		metricOpts := []otlpmetrichttp.Option{
			otlpmetrichttp.WithEndpoint(base.Host),
			otlpmetrichttp.WithURLPath(path.Join("/", base.Path, metricsPath)),
		}
		if base.Scheme == "http" {
			metricOpts = append(metricOpts, otlpmetrichttp.WithInsecure())
		}
		exporter, err := otlpmetrichttp.New(ctx, metricOpts...)
		if err != nil {
			return nil, nil, fmt.Errorf("telemetry: metric exporter: %w", err)
		}
		reader = sdkmetric.NewPeriodicReader(exporter)
	}
	return processor, reader, nil
}

// parseEndpoint validates the base URL of the collector: http or https, a
// host, optionally a path prefix, nothing else. The value is not echoed in the
// error, in case someone put credentials into it.
func parseEndpoint(endpoint string) (*url.URL, error) {
	if strings.TrimSpace(endpoint) == "" {
		return nil, errors.New("telemetry: endpoint is required when telemetry is enabled")
	}
	base, err := url.Parse(strings.TrimSpace(endpoint))
	switch {
	case err != nil,
		base.Scheme != "http" && base.Scheme != "https",
		base.Host == "",
		base.User != nil, base.RawQuery != "", base.Fragment != "":
		return nil, errors.New("telemetry: endpoint must be a URL of the form http(s)://host[:port][/path]")
	}
	return base, nil
}

// newSampler decides which traces are recorded. A span with a parent follows
// the parent, so one trace is recorded as a whole or not at all and a caller's
// decision is kept. New traces are recorded at the configured ratio when
// exporting, and not at all otherwise: their IDs are still valid and are
// still propagated, marked as not sampled.
func newSampler(cfg Config) sdktrace.Sampler {
	root := sdktrace.NeverSample()
	if cfg.Enabled {
		root = sdktrace.TraceIDRatioBased(cfg.SampleRatio)
	}
	return sdktrace.ParentBased(entrySampler{root})
}

// entrySampler samples the spans that have no parent. A trace starts where
// work enters the process: a request, a consumed message, a job run. A client
// span without a parent is a call nobody asked for (a pool health check, a
// consumer polling for messages), so it is dropped instead of becoming a
// one-span trace.
type entrySampler struct {
	sdktrace.Sampler
}

// ShouldSample implements sdktrace.Sampler.
func (s entrySampler) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	if p.Kind == trace.SpanKindClient {
		return sdktrace.SamplingResult{Decision: sdktrace.Drop}
	}
	return s.Sampler.ShouldSample(p)
}
