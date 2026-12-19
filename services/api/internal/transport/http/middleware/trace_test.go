package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/core/logger"
	"dexter/pkg/core/telemetry"
	"dexter/pkg/core/telemetry/telemetrytest"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const (
	callerTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	callerSpanID  = "00f067aa0ba902b7"
)

// newTracedRouter builds what the server serves: the head of the production
// chain (request ID, trace, recovery, access log, error handling) in front of a
// few routes, inside TraceHandler. It must be called after telemetry is set
// up: the handler takes its meter and propagator then.
func newTracedRouter() http.Handler {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(RequestID(), Trace(), Recovery(), Logger(), ErrorHandler())
	r.GET("/users/:id", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	r.GET("/health", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.GET("/panic", func(*gin.Context) { panic("boom: token=hunter2") })
	r.GET("/failing", func(c *gin.Context) { _ = c.Error(errors.New("database unreachable: dsn=hunter2")) })
	r.GET("/rejected", func(c *gin.Context) {
		_ = c.Error(apperrors.ErrInvalidToken.WithMessage("refresh token hunter2 was used twice"))
	})
	return TraceHandler("test-server:8080", r)
}

// observeLogs captures what is logged during the test.
func observeLogs(t *testing.T) *observer.ObservedLogs {
	t.Helper()
	core, logs := observer.New(zapcore.DebugLevel)
	t.Cleanup(logger.Replace(zap.New(core)))
	return logs
}

func serve(r http.Handler, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func attributesOf(span tracetest.SpanStub) map[string]string {
	attrs := make(map[string]string, len(span.Attributes))
	for _, attr := range span.Attributes {
		attrs[string(attr.Key)] = attr.Value.String()
	}
	return attrs
}

func TestTrace_OneServerSpanPerRequest(t *testing.T) {
	spans, metrics := telemetrytest.Record(t)
	logs := observeLogs(t)
	r := newTracedRouter()

	w := serve(r, "/users/42?code=hunter2", map[string]string{
		"Authorization": "Bearer hunter2", "Cookie": "access_token=hunter2", "X-Api-Key": "hunter2",
	})

	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", w.Code)
	}
	got := spans.GetSpans()
	if len(got) != 1 {
		t.Fatalf("%d spans recorded, want 1: %+v", len(got), got)
	}
	span := got[0]
	if span.Name != "GET /users/:id" || span.SpanKind != trace.SpanKindServer {
		t.Errorf("span = %q (%v), want the server span %q", span.Name, span.SpanKind, "GET /users/:id")
	}
	if span.Status.Code == codes.Error {
		t.Errorf("a successful request is marked as failed: %+v", span.Status)
	}
	attrs := attributesOf(span)
	want := map[string]string{
		"http.request.method": "GET", "http.route": "/users/:id", "url.path": "/users/42",
		"http.response.status_code": "204", "server.address": "test-server", "server.port": "8080",
	}
	for key, value := range want {
		if attrs[key] != value {
			t.Errorf("attribute %s = %q, want %q", key, attrs[key], value)
		}
	}
	// Nothing a client sends as a credential may leave the process: no header
	// values and no query string (OAuth codes travel there).
	for key, value := range attrs {
		if strings.Contains(value, "hunter2") {
			t.Errorf("attribute %s exports a secret: %s", key, value)
		}
	}

	// The access log names the span, so a log line leads to its trace.
	entry := logs.FilterMessage("HTTP").All()
	if len(entry) != 1 {
		t.Fatalf("%d access log entries, want 1", len(entry))
	}
	fields := entry[0].ContextMap()
	if fields["trace_id"] != span.SpanContext.TraceID().String() || fields["span_id"] != span.SpanContext.SpanID().String() {
		t.Errorf("access log trace_id = %v, span_id = %v; want those of the span (%s, %s)",
			fields["trace_id"], fields["span_id"], span.SpanContext.TraceID(), span.SpanContext.SpanID())
	}

	if routes := durationRoutes(t, metrics); len(routes) != 1 || routes[0] != "/users/:id" {
		t.Errorf("http.server.request.duration routes = %v, want one measurement for /users/:id", routes)
	}
}

// durationRoutes returns the route label of every request duration measured so far.
func durationRoutes(t *testing.T, metrics *sdkmetric.ManualReader) []string {
	t.Helper()
	var collected metricdata.ResourceMetrics
	if err := metrics.Collect(t.Context(), &collected); err != nil {
		t.Fatalf("collect metrics: %v", err)
	}
	var routes []string
	for _, scope := range collected.ScopeMetrics {
		for _, metric := range scope.Metrics {
			histogram, ok := metric.Data.(metricdata.Histogram[float64])
			if metric.Name != "http.server.request.duration" || !ok {
				continue
			}
			for _, point := range histogram.DataPoints {
				route, _ := point.Attributes.Value("http.route")
				routes = append(routes, route.AsString())
			}
		}
	}
	return routes
}

// TestTraceHandler_BehindAServeMux is a regression test. The server mounts the
// engine on a ServeMux, which stamps every request with the pattern it
// matched ("/"); every span was then named "GET /" and every measurement
// labelled with the route "/", whatever Gin had matched.
func TestTraceHandler_BehindAServeMux(t *testing.T) {
	spans, metrics := telemetrytest.Record(t)
	mux := http.NewServeMux()
	mux.Handle("/", newTracedRouter())

	serve(mux, "/users/42", nil)
	serve(mux, "/no-such-route", nil)

	got := spans.GetSpans()
	if len(got) != 2 {
		t.Fatalf("%d spans recorded, want 2: %+v", len(got), got)
	}
	if got[0].Name != "GET /users/:id" || attributesOf(got[0])["http.route"] != "/users/:id" {
		t.Errorf("matched request: span %q with route %q, want %q", got[0].Name, attributesOf(got[0])["http.route"], "GET /users/:id")
	}
	// No route matched, so there is no template to name it by: the raw path
	// would make one span name per URL a scanner tries.
	if _, hasRoute := attributesOf(got[1])["http.route"]; got[1].Name != "GET" || hasRoute {
		t.Errorf("unmatched request: span %q, attributes %v; want the method alone and no route", got[1].Name, attributesOf(got[1]))
	}
	routes := durationRoutes(t, metrics)
	if len(routes) != 2 || !slices.Contains(routes, "/users/:id") || slices.Contains(routes, "/") {
		t.Errorf("http.server.request.duration routes = %v, want /users/:id and one without a route", routes)
	}
}

func TestTrace_JoinsTheCallersTrace(t *testing.T) {
	tests := []struct {
		name        string
		traceparent string
		joined      bool
	}{
		{name: "well-formed traceparent", traceparent: "00-" + callerTraceID + "-" + callerSpanID + "-01", joined: true},
		{name: "no traceparent", traceparent: ""},
		{name: "malformed traceparent", traceparent: "00-" + callerTraceID + "-zz-01"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spans, _ := telemetrytest.Record(t)
			logs := observeLogs(t)
			r := newTracedRouter()

			serve(r, "/users/42", map[string]string{"traceparent": tt.traceparent})

			span := spans.GetSpans()[0]
			traceID := span.SpanContext.TraceID().String()
			if tt.joined != (traceID == callerTraceID) {
				t.Errorf("trace ID = %s, joined the caller's trace = %v, want %v", traceID, traceID == callerTraceID, tt.joined)
			}
			if tt.joined && span.Parent.SpanID().String() != callerSpanID {
				t.Errorf("parent span = %s, want the caller's span %s", span.Parent.SpanID(), callerSpanID)
			}
			if !span.SpanContext.IsValid() || span.SpanContext.SpanID().String() == callerSpanID {
				t.Errorf("span context = %+v, want a valid one with a span ID of its own", span.SpanContext)
			}
			if logged := logs.FilterMessage("HTTP").All()[0].ContextMap()["trace_id"]; logged != traceID {
				t.Errorf("access log trace_id = %v, want %s", logged, traceID)
			}
		})
	}
}

// With export switched off no span is recorded, but the request still gets a
// valid trace ID in its log, joined from the caller when there is one.
func TestTrace_DisabledStillLogsATraceID(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	shutdown, err := telemetry.Setup(t.Context(), telemetry.Config{ServiceName: "test", SampleRatio: 1},
		telemetry.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(exporter)))
	if err != nil {
		t.Fatalf("telemetry.Setup() error = %v", err)
	}
	t.Cleanup(func() { _ = shutdown(context.Background()) })
	logs := observeLogs(t)
	r := newTracedRouter()

	serve(r, "/users/42", nil)
	serve(r, "/users/42", map[string]string{"traceparent": "00-" + callerTraceID + "-" + callerSpanID + "-00"})

	if got := len(exporter.GetSpans()); got != 0 {
		t.Errorf("%d spans exported although telemetry is disabled", got)
	}
	entries := logs.FilterMessage("HTTP").All()
	if len(entries) != 2 {
		t.Fatalf("%d access log entries, want 2", len(entries))
	}
	started, _ := entries[0].ContextMap()["trace_id"].(string)
	if id, err := trace.TraceIDFromHex(started); err != nil || !id.IsValid() {
		t.Errorf("trace_id of a request without traceparent = %q, want a valid trace ID", started)
	}
	if joined := entries[1].ContextMap()["trace_id"]; joined != callerTraceID {
		t.Errorf("trace_id of a request with traceparent = %v, want the caller's %s", joined, callerTraceID)
	}
}

func TestTrace_HealthCheckIsNotTraced(t *testing.T) {
	spans, _ := telemetrytest.Record(t)
	r := newTracedRouter()

	if w := serve(r, "/health", nil); w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	if got := spans.GetSpans(); len(got) != 0 {
		t.Errorf("the health check was traced: %+v", got)
	}
}

// A span fails when the server did: a 5xx answer or a panic. An error the
// handler reported that ends in a 4xx is the client's, and its text never goes
// onto the span either way: it can quote internal detail.
func TestTrace_FailuresMarkTheSpan(t *testing.T) {
	tests := []struct {
		name       string
		target     string
		wantStatus int
		wantCode   codes.Code
	}{
		{name: "a 5xx answer", target: "/failing", wantStatus: http.StatusInternalServerError, wantCode: codes.Error},
		{name: "a 4xx answer", target: "/rejected", wantStatus: http.StatusUnauthorized, wantCode: codes.Unset},
		{name: "no such route", target: "/missing", wantStatus: http.StatusNotFound, wantCode: codes.Unset},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spans, _ := telemetrytest.Record(t)
			observeLogs(t)

			w := serve(newTracedRouter(), tt.target, nil)

			span := spans.GetSpans()[0]
			if w.Code != tt.wantStatus || span.Status.Code != tt.wantCode {
				t.Errorf("status = %d, span status = %v; want %d and %v", w.Code, span.Status.Code, tt.wantStatus, tt.wantCode)
			}
			exported := span.Status.Description
			for _, attr := range span.Attributes {
				exported += " " + attr.Value.String()
			}
			if strings.Contains(exported, "hunter2") || len(span.Events) != 0 {
				t.Errorf("the handler's error text reached the span: %q, events %+v", exported, span.Events)
			}
		})
	}

	t.Run("a panic", func(t *testing.T) {
		spans, _ := telemetrytest.Record(t)
		logs := observeLogs(t)

		w := serve(newTracedRouter(), "/panic", nil)

		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", w.Code)
		}
		span := spans.GetSpans()[0]
		if span.Name != "GET /panic" || span.Status.Code != codes.Error {
			t.Errorf("span = %q with status %v, want GET /panic marked Error", span.Name, span.Status.Code)
		}
		if len(span.Events) != 1 || span.Events[0].Name != "exception" {
			t.Fatalf("span events = %+v, want the panic as one exception event", span.Events)
		}
		// The panic value stays in the log; the span points to it by trace ID.
		for _, attr := range span.Events[0].Attributes {
			if strings.Contains(attr.Value.String(), "hunter2") {
				t.Errorf("event attribute %s exports the panic value", attr.Key)
			}
		}
		panicLog := logs.FilterMessage("Panic recovered").All()
		if len(panicLog) != 1 || panicLog[0].ContextMap()["trace_id"] != span.SpanContext.TraceID().String() {
			t.Errorf("panic log entries = %+v, want one carrying trace_id %s", panicLog, span.SpanContext.TraceID())
		}
	})
}
