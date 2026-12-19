package bootstrap

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dexter/pkg/core/telemetry/telemetrytest"
	"dexter/services/api/internal/config"
	"dexter/services/api/internal/transport/http/handler"
	"dexter/services/api/internal/transport/http/router"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel"
)

// telemetry.enabled with an endpoint that cannot work must stop the binary at
// startup instead of running without the telemetry it was asked for.
func TestProvideTelemetry_RefusesToStartWithoutAnEndpoint(t *testing.T) {
	for _, endpoint := range []string{"", "collector:4318"} {
		cfg := &config.Config{}
		cfg.Telemetry.Enabled = true
		cfg.Telemetry.Endpoint = endpoint
		cfg.Telemetry.ServiceName = "server"

		if _, err := ProvideTelemetry(cfg); err == nil || !strings.Contains(err.Error(), "endpoint") {
			t.Errorf("ProvideTelemetry() with endpoint %q error = %v, want one about the endpoint", endpoint, err)
		}
	}
}

// With telemetry switched off (the default) the endpoint is irrelevant and
// spans still get valid IDs for the logs.
func TestProvideTelemetry_DisabledByDefault(t *testing.T) {
	cfg := &config.Config{}
	cfg.Telemetry.ServiceName = "server"

	shutdown, err := ProvideTelemetry(cfg)
	if err != nil {
		t.Fatalf("ProvideTelemetry() error = %v", err)
	}
	t.Cleanup(func() { _ = shutdown(context.Background()) })

	_, span := otel.Tracer("bootstrap_test").Start(t.Context(), "work")
	span.End()
	if !span.SpanContext().IsValid() {
		t.Error("a span started with telemetry disabled has no valid trace ID")
	}
}

func TestProvideTelemetry_ServiceNameDefaultsToTheService(t *testing.T) {
	for configured, want := range map[string]string{"": "api", "billing-api": "billing-api"} {
		cfg := &config.Config{}
		cfg.Telemetry.ServiceName = configured

		shutdown, err := ProvideTelemetry(cfg)
		if err != nil {
			t.Fatalf("ProvideTelemetry() error = %v", err)
		}
		t.Cleanup(func() { _ = shutdown(context.Background()) })

		if cfg.Telemetry.ServiceName != want {
			t.Errorf("Telemetry.ServiceName = %q, want %q", cfg.Telemetry.ServiceName, want)
		}
	}
}

// The server wraps the Gin engine in the tracing handler and the engine's
// chain names the span after the route: together they give every request one
// server span, named by this server's fixed name rather than the Host header.
func TestNewApp_RequestsRunInAServerSpan(t *testing.T) {
	spans, _ := telemetrytest.Record(t)
	cfg := &config.Config{}
	cfg.Server.Mode = gin.TestMode
	cfg.Server.Port = 8080
	cfg.Telemetry.ServiceName = "api"
	engine := router.Setup(&router.Dependencies{Config: cfg, Handlers: &router.Handlers{}, MCP: &router.MCPEndpoint{
		Auth:    func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) },
		Handler: http.NotFoundHandler(),
		OAuth:   handler.NewOAuthHandler(nil, nil, handler.OAuthConfig{Issuer: "https://api.example.com"}),
	}})
	app := NewApp(cfg, nil, nil, nil, &Dependencies{}, engine)

	// A route other than "/": the server's mux matches everything with the
	// pattern "/", which must not end up as the name of the span.
	req := httptest.NewRequest(http.MethodGet, handler.OAuthServerMetadataPath, nil)
	req.Host = "attacker-chosen.example"
	w := httptest.NewRecorder()
	app.server.Handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	got := spans.GetSpans()
	if len(got) != 1 || got[0].Name != "GET "+handler.OAuthServerMetadataPath {
		t.Fatalf("spans = %+v, want the one server span named after the route", got)
	}
	attrs := map[string]string{}
	for _, attr := range got[0].Attributes {
		attrs[string(attr.Key)] = attr.Value.String()
	}
	if attrs["server.address"] != "api" || attrs["server.port"] != "8080" || attrs["http.route"] != handler.OAuthServerMetadataPath {
		t.Errorf("span attributes = %v, want server.address api, server.port 8080 and the route", attrs)
	}
}
