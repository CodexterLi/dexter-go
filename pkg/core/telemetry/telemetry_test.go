package telemetry_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dexter/pkg/core/telemetry"
	"dexter/pkg/core/telemetry/telemetrytest"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

const (
	callerTraceID     = "4bf92f3577b34da6a3ce929d0e0e4736"
	callerTraceparent = "00-" + callerTraceID + "-00f067aa0ba902b7-01"
)

func tracer() trace.Tracer { return otel.Tracer("telemetry_test") }

// A configuration that cannot work must stop the binary at startup, not
// surface later as telemetry that silently goes nowhere.
func TestSetup_RefusesBrokenConfiguration(t *testing.T) {
	valid := telemetry.Config{Enabled: true, Endpoint: "http://localhost:4318", ServiceName: "test", SampleRatio: 1}

	tests := []struct {
		name    string
		change  func(cfg *telemetry.Config)
		wantErr string
	}{
		{"enabled without endpoint", func(cfg *telemetry.Config) { cfg.Endpoint = "  " }, "endpoint is required"},
		{"endpoint without scheme", func(cfg *telemetry.Config) { cfg.Endpoint = "localhost:4318" }, "endpoint must be a URL"},
		{"endpoint with another scheme", func(cfg *telemetry.Config) { cfg.Endpoint = "grpc://collector:4317" }, "endpoint must be a URL"},
		{"endpoint without host", func(cfg *telemetry.Config) { cfg.Endpoint = "http://" }, "endpoint must be a URL"},
		{"endpoint with credentials", func(cfg *telemetry.Config) { cfg.Endpoint = "https://user:hunter2@collector" }, "endpoint must be a URL"},
		{"no service name", func(cfg *telemetry.Config) { cfg.ServiceName = "" }, "service name is required"},
		{"sample ratio above one", func(cfg *telemetry.Config) { cfg.SampleRatio = 1.5 }, "sample ratio"},
		{"negative sample ratio", func(cfg *telemetry.Config) { cfg.SampleRatio = -0.1 }, "sample ratio"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := valid
			tt.change(&cfg)

			_, err := telemetry.Setup(t.Context(), cfg)

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Setup() error = %v, want one mentioning %q", err, tt.wantErr)
			}
			if strings.Contains(err.Error(), "hunter2") {
				t.Errorf("Setup() error quotes the endpoint's credentials: %v", err)
			}
		})
	}
}

// With export switched off nothing is recorded, the endpoint is not even
// looked at, and spans still have valid IDs to log and to pass on.
func TestSetup_DisabledStillIssuesTraceIDs(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	shutdown, err := telemetry.Setup(t.Context(),
		telemetry.Config{Endpoint: "not a url", ServiceName: "test", SampleRatio: 1},
		telemetry.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(exporter)))
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}
	t.Cleanup(func() { _ = shutdown(context.Background()) })

	ctx, span := tracer().Start(t.Context(), "work")
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	span.End()

	sc := span.SpanContext()
	if !sc.IsValid() || sc.IsSampled() {
		t.Errorf("span context valid = %v, sampled = %v; want a valid, unsampled one", sc.IsValid(), sc.IsSampled())
	}
	if want := "00-" + sc.TraceID().String() + "-" + sc.SpanID().String() + "-00"; carrier["traceparent"] != want {
		t.Errorf("propagated traceparent = %q, want %q", carrier["traceparent"], want)
	}
	if got := len(exporter.GetSpans()); got != 0 {
		t.Errorf("%d spans reached the exporter although telemetry is disabled", got)
	}
}

func TestSetup_Sampling(t *testing.T) {
	spans, _ := telemetrytest.Record(t)
	remote := otel.GetTextMapPropagator().Extract(t.Context(), propagation.MapCarrier{"traceparent": callerTraceparent})
	unsampled := otel.GetTextMapPropagator().Extract(t.Context(),
		propagation.MapCarrier{"traceparent": strings.TrimSuffix(callerTraceparent, "01") + "00"})

	// A span where work enters the process starts a trace; so does a span continuing a caller's.
	_, entry := tracer().Start(t.Context(), "entry")
	entry.End()
	_, joined := tracer().Start(remote, "joined", trace.WithSpanKind(trace.SpanKindServer))
	joined.End()
	// A client call outside any trace is not worth a trace of its own, and a
	// caller that decided against recording is obeyed.
	_, orphan := tracer().Start(t.Context(), "orphan client call", trace.WithSpanKind(trace.SpanKindClient))
	orphan.End()
	_, declined := tracer().Start(unsampled, "declined by the caller", trace.WithSpanKind(trace.SpanKindServer))
	declined.End()

	recorded := map[string]string{}
	for _, span := range spans.GetSpans() {
		recorded[span.Name] = span.SpanContext.TraceID().String()
	}
	if len(recorded) != 2 || recorded["entry"] == "" || recorded["joined"] != callerTraceID {
		t.Errorf("recorded spans (name: trace ID) = %v, want entry and joined, the latter in trace %s", recorded, callerTraceID)
	}
	if got := declined.SpanContext().TraceID().String(); got != callerTraceID {
		t.Errorf("an unsampled caller's trace ID = %s, want it kept (%s)", got, callerTraceID)
	}
}

func TestRecordPanic(t *testing.T) {
	spans, _ := telemetrytest.Record(t)
	ctx, span := tracer().Start(t.Context(), "work")

	func() {
		defer func() { telemetry.RecordPanic(ctx, recover()) }()
		panic("boom: dsn=postgres://user:hunter2@db")
	}()
	span.End()

	got := spans.GetSpans()[0]
	if got.Status.Code != codes.Error {
		t.Errorf("span status = %v, want Error", got.Status.Code)
	}
	if len(got.Events) != 1 || got.Events[0].Name != "exception" {
		t.Fatalf("span events = %+v, want one exception event", got.Events)
	}
	attrs := map[string]string{}
	for _, attr := range got.Events[0].Attributes {
		attrs[string(attr.Key)] = attr.Value.AsString()
	}
	if attrs["exception.type"] != "string" || !strings.Contains(attrs["exception.stacktrace"], "TestRecordPanic") {
		t.Errorf("exception attributes = %v, want the panic value's type and the panicking stack", attrs)
	}
	for key, value := range attrs {
		if strings.Contains(value, "hunter2") {
			t.Errorf("%s exports the panic value: %s", key, value)
		}
	}
}

// An unreachable or failing collector costs the caller nothing: ending a span
// only queues it, and the flush at shutdown gives up when its context does.
func TestSetup_FailingCollectorDoesNotBlock(t *testing.T) {
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(collector.Close)
	shutdown, err := telemetry.Setup(t.Context(),
		telemetry.Config{Enabled: true, Endpoint: collector.URL, ServiceName: "test", SampleRatio: 1})
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}

	start := time.Now()
	for range 100 {
		_, span := tracer().Start(t.Context(), "work")
		span.End()
	}
	if spent := time.Since(start); spent > time.Second {
		t.Errorf("ending 100 spans took %v with a failing collector", spent)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	start = time.Now()
	_ = shutdown(ctx) // the error is the collector's; what matters is that it returns
	if spent := time.Since(start); spent > 3*time.Second {
		t.Errorf("shutdown took %v, want it bounded by its context (300ms)", spent)
	}
}
