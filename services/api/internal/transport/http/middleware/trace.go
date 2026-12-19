package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

// healthPath is polled by gateways and probes every few seconds; tracing it
// would bury the real requests.
const healthPath = "/health"

// TraceHandler wraps the server's HTTP handler (the Gin engine) so that every
// request runs inside one server span (OpenTelemetry). The span joins the
// trace named by a well-formed traceparent header (W3C Trace Context) and
// starts a new one otherwise. A response status of 500 or above marks it as
// failed; a 4xx does not, whatever error the handler reported. The same
// wrapper records the HTTP server metrics, http.server.request.duration among
// them.
//
// The span is in the request context: logger.Ctx(ctx) adds its trace_id and
// span_id to log entries, and instrumented clients (PostgreSQL, Redis) hang
// their spans below it. It records the method, path, status and client
// address; never headers, the query string, a body or an error text.
//
// server names this server on the spans and metrics ("name" or "name:port").
// It is a fixed value on purpose: the Host header of the request would let any
// client multiply the metric series.
//
// The wrapper sees requests before Gin has matched a route, so the Trace
// middleware belongs in the engine's chain to name the span after it.
func TraceHandler(server string, next http.Handler) http.Handler {
	traced := otelhttp.NewHandler(next, "",
		otelhttp.WithServerName(server),
		otelhttp.WithFilter(func(r *http.Request) bool { return r.URL.Path != healthPath }),
	)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A ServeMux in front of this handler stamps the request with the
		// pattern it matched, "/" for everything that reaches Gin, and otelhttp
		// names the span and labels the metrics after that pattern when it
		// finds one. The route is Gin's to name (see Trace), so the request
		// goes on without it. WithContext makes the copy; the mux keeps its own.
		if r.Pattern != "" {
			r = r.WithContext(r.Context())
			r.Pattern = ""
		}
		traced.ServeHTTP(w, r)
	})
}

// Trace completes the span TraceHandler started with what only Gin knows: the
// route template, which names the span ("GET /api/v1/users/:id") and labels
// the request metrics, and the client address as Gin resolves it through the
// trusted proxies. Without TraceHandler around the engine it does nothing.
func Trace() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		span := trace.SpanFromContext(ctx)
		span.SetAttributes(semconv.ClientAddress(c.ClientIP()))
		if route := c.FullPath(); route != "" {
			span.SetName(c.Request.Method + " " + route)
			span.SetAttributes(semconv.HTTPRoute(route))
			labeler, _ := otelhttp.LabelerFromContext(ctx)
			labeler.Add(semconv.HTTPRoute(route))
		}

		c.Next()
	}
}
