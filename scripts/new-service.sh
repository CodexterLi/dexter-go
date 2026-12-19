#!/bin/bash

# Usage: ./scripts/new-service.sh <service-name>
# Example: make new-service order-service
#
# Creates the skeleton of a service: the layers, a hand-written assembly
# (internal/bootstrap/assemble.go), configuration, the middleware chain
# (request ID, panic recovery, request log, error responses), a health check
# and a router test. It starts without a database, a cache or sign-in: those
# are added when the service needs them.
#
# With NEW_SERVICE_DIR set, the skeleton is written there and the workspace is
# left alone.
# scaffold-only:begin
# scripts/standalone_service.py uses that to build a service that carries its
# own copy of the shared packages, for a repository of its own.
# scaffold-only:end

set -e

# Colored output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m'

# Check arguments
if [ -z "$1" ]; then
    echo -e "${RED}❌ Please specify a service name${NC}"
    echo -e "Usage: make new-service <service-name>"
    echo -e "Example: make new-service order-service"
    exit 1
fi

SERVICE_NAME=$1
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(dirname "$SCRIPT_DIR")"
SERVICE_DIR="${NEW_SERVICE_DIR:-$ROOT_DIR/services/$SERVICE_NAME}"

# Short service name (strips the -service suffix; used for the database name, etc.)
SERVICE_SHORT_NAME="${SERVICE_NAME%-service}"

echo -e "${GREEN}🚀 Creating new microservice: ${SERVICE_NAME}${NC}"

# Check whether the directory already exists
if [ -d "$SERVICE_DIR" ] && [ -n "$(ls -A "$SERVICE_DIR")" ]; then
    echo -e "${RED}❌ Error: directory ${SERVICE_DIR} already exists${NC}"
    exit 1
fi

# write <path> writes standard input to a file of the service, with the
# service's name in place of __SERVICE__. The Go sources below are quoted
# here-documents, so they read as the files they become.
write() {
    mkdir -p "$(dirname "$SERVICE_DIR/$1")"
    sed "s|__SERVICE__|$SERVICE_NAME|g" > "$SERVICE_DIR/$1"
}

# Create the directory structure
echo -e "${YELLOW}📁 Creating directory structure...${NC}"
mkdir -p "$SERVICE_DIR"/{cmd/server,config}
mkdir -p "$SERVICE_DIR"/internal/{bootstrap,config,constants}
mkdir -p "$SERVICE_DIR"/internal/application
mkdir -p "$SERVICE_DIR"/internal/domain
mkdir -p "$SERVICE_DIR"/internal/infrastructure/{external,persistence/{postgres,sqlc/{db,queries}},queue}
mkdir -p "$SERVICE_DIR"/internal/transport/{grpc,http/{handler,middleware,router}}

# Create go.mod
echo -e "${YELLOW}📝 Creating go.mod...${NC}"
cat > "$SERVICE_DIR/go.mod" << EOF
module dexter/services/$SERVICE_NAME

go 1.27.4

require (
	dexter/pkg v0.0.0
	github.com/gin-gonic/gin v1.12.0
	github.com/spf13/viper v1.21.0
	go.uber.org/zap v1.28.0
)

replace dexter/pkg => ../../pkg
EOF

# Create .air.toml (at the service root, consistent with existing services)
cat > "$SERVICE_DIR/.air.toml" << EOF
# Air hot-reload configuration - $SERVICE_NAME
# Docs: https://github.com/air-verse/air

root = "."
tmp_dir = "tmp"

[build]
# Build command
cmd = "go build -o ./tmp/$SERVICE_NAME ./cmd/server"
# Binary path
bin = "./tmp/$SERVICE_NAME"
# Run arguments
args_bin = ["-config", "config/config.yaml"]
# File extensions to watch
include_ext = ["go", "yaml", "yml"]
# Directories to exclude
exclude_dir = ["tmp", "vendor", "docs"]
# Files to exclude
exclude_file = []
# Restart delay (milliseconds)
delay = 1000

[log]
# Show timestamps in logs
time = false

[color]
# Custom colors
main = "magenta"
watcher = "cyan"
build = "yellow"
runner = "green"

[misc]
# Clean up the tmp directory on exit
clean_on_exit = true
EOF

# Create config/config.yaml
cat > "$SERVICE_DIR/config/config.yaml" << EOF
# $SERVICE_NAME configuration file
# Every key can be given as an environment variable instead: the key's path in
# upper case with "_" for "." (database.password -> DATABASE_PASSWORD).
server:
  host: "0.0.0.0"
  port: 8080
  grpc_port: 50051
  mode: "debug"  # debug, release, test
  trusted_proxies: []  # X-Forwarded-For / X-Real-IP are untrusted by default; add proxy IPs/CIDRs when deployed behind a reverse proxy
database:
  host: "localhost"
  port: 5432
  user: "postgres"
  password: "postgres"
  dbname: "${SERVICE_SHORT_NAME}_db"
  sslmode: "disable"
  require_auth: ""
  max_conns: 25
  min_conns: 0
  conn_max_lifetime: 300s
redis:
  host: "localhost"
  port: 6379
  username: ""
  password: ""
  db: 0
  pool_size: 10
  min_idle_conns: 5
  protocol: 0
  read_buffer: 0
  write_buffer: 0
  tls_enabled: false
  disable_identity: false
jwt:
  # This service does not issue tokens. To verify the ones the api service issues, set the same
  # issuer and list the api service's public key (make jwt-key prints it; /.well-known/jwks.json serves it).
  issuer: "dexter-go"
  trusted_public_keys: []
cookie:
  domain: "localhost"
  secure: false
  same_site: "lax"  # strict, lax, none
cors:
  allowed_origins:
    - "http://localhost:3000"
  allowed_methods:
    - "GET"
    - "POST"
    - "PUT"
    - "DELETE"
    - "OPTIONS"
  allowed_headers:
    - "Content-Type"
    - "Authorization"
  allow_credentials: true
log:
  level: "debug"
  format: "console"  # json, console
EOF

# Create the Go sources
write internal/config/config.go << 'EOF'
// Package config holds the configuration of the service.
package config

import (
	"fmt"

	baseconfig "dexter/pkg/core/config"
)

// Config holds the service configuration: the base settings every service
// has, plus this service's own.
type Config struct {
	baseconfig.BaseConfig `mapstructure:",squash"`

	// Service-specific settings go here, each with its own section:
	// Example ExampleConfig `mapstructure:"example"`
}

// Load loads the configuration from the given path.
func Load(path string) (*Config, error) {
	return baseconfig.Load[Config](path)
}

// Addr returns the server listen address.
func (c *Config) Addr() string {
	return fmt.Sprintf("%s:%d", c.Server.Host, c.Server.Port)
}
EOF

write internal/bootstrap/server.go << 'EOF'
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/zap"

	"dexter/pkg/core/logger"
	"dexter/services/__SERVICE__/internal/config"
)

// shutdownTimeout is how long the requests in flight get to finish.
const shutdownTimeout = 30 * time.Second

// App is the application: the HTTP server and what it takes to stop it.
type App struct {
	cfg    *config.Config
	server *http.Server
}

// NewApp creates the application around its HTTP handler.
func NewApp(cfg *config.Config, handler http.Handler) *App {
	return &App{
		cfg: cfg,
		server: &http.Server{
			Addr:         cfg.Addr(),
			Handler:      handler,
			ReadTimeout:  15 * time.Second,
			WriteTimeout: 15 * time.Second,
			IdleTimeout:  60 * time.Second,
		},
	}
}

// Run serves until the process is told to stop, then shuts down.
func (a *App) Run() error {
	failed := make(chan error, 1)
	go func() {
		logger.Info("HTTP server starting", zap.String("addr", a.cfg.Addr()))
		if err := a.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			failed <- err
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-failed:
		return fmt.Errorf("http server: %w", err)
	case <-quit:
	}

	logger.Info("Shutting down server")
	return a.Shutdown()
}

// Shutdown stops accepting requests and waits for the ones in flight. What
// the service opens later (a database, a consumer) is closed here, in the
// reverse of the order InitializeApp opened it.
func (a *App) Shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := a.server.Shutdown(ctx); err != nil {
		return fmt.Errorf("server shutdown: %w", err)
	}
	logger.Info("Server exited")
	return nil
}
EOF

write internal/bootstrap/assemble.go << 'EOF'
// Package bootstrap puts the service together and runs it.
package bootstrap

import (
	"fmt"

	"dexter/pkg/core/logger"
	"dexter/services/__SERVICE__/internal/config"
	"dexter/services/__SERVICE__/internal/transport/http/handler"
	"dexter/services/__SERVICE__/internal/transport/http/router"
)

// InitializeApp builds the application from its configuration file. It is
// the one place that knows how the service is put together: construct each
// dependency here, in the order it is needed, and pass it on explicitly.
func InitializeApp(configPath string) (*App, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return nil, err
	}
	if err := logger.Init(cfg.Log.Level, cfg.Log.Format); err != nil {
		return nil, fmt.Errorf("logger: %w", err)
	}

	// Every backing dependency the service gets (database, cache) is named
	// here with a probe: GET /health reports each and answers 503 when one
	// fails.
	health := handler.NewHealthHandler(map[string]handler.HealthCheck{})

	engine, err := router.Setup(&router.Dependencies{
		Config: cfg,
		Health: health,
	})
	if err != nil {
		return nil, err
	}
	return NewApp(cfg, engine), nil
}
EOF

write internal/bootstrap/assemble_test.go << 'EOF'
package bootstrap

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// writeConfig writes a configuration file and returns its path.
func writeConfig(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

// The compiler knows every component got its dependencies; this knows that
// what they add up to starts and answers. It builds the application the way
// cmd/server does and sends a request through the real router, without
// listening on a port. Add a request that passes through each component the
// service gains.
func TestInitializeApp_StartsFromItsConfiguration(t *testing.T) {
	app, err := InitializeApp(writeConfig(t, `
server:
  host: "127.0.0.1"
  port: 0
  mode: "test"
log:
  level: "error"
  format: "json"
`))
	if err != nil {
		t.Fatalf("InitializeApp() error = %v", err)
	}

	recorder := httptest.NewRecorder()
	app.server.Handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/health", nil))
	if recorder.Code != http.StatusOK {
		t.Errorf("GET /health = %d %s, want 200", recorder.Code, recorder.Body)
	}

	if err := app.Shutdown(); err != nil {
		t.Errorf("Shutdown() error = %v", err)
	}
}

// A configuration the service cannot work with is reported at startup, not to
// the first request.
func TestInitializeApp_RefusesAConfigurationItCannotUse(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{"no such file", filepath.Join(t.TempDir(), "missing.yaml")},
		{"a trusted proxy that is not an address", writeConfig(t, `
server:
  mode: "test"
  trusted_proxies: ["not-an-address"]
`)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := InitializeApp(tt.path); err == nil {
				t.Fatal("InitializeApp() error = nil, want it to refuse to start")
			}
		})
	}
}
EOF

write internal/transport/http/handler/health_handler.go << 'EOF'
// Package handler holds the HTTP handlers: they parse the request, call the
// application layer and shape the response. Business rules do not live here.
package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"dexter/pkg/http/response"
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
EOF

write internal/transport/http/middleware/request_id.go << 'EOF'
// Package middleware holds the HTTP middleware of the service.
package middleware

import (
	"github.com/gin-gonic/gin"

	"dexter/pkg/http/httputil"
)

// RequestID gives every request an ID: it adopts a well-formed X-Request-ID
// sent by the gateway or client and generates one otherwise. The ID is stored
// in the request context (read it with httputil.RequestIDFromContext) and
// echoed in the X-Request-ID response header, so a client report, the access
// log and application logs can be matched to each other.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader(httputil.HeaderRequestID)
		if !httputil.ValidRequestID(id) {
			id = httputil.NewRequestID()
		}

		c.Request = c.Request.WithContext(httputil.ContextWithRequestID(c.Request.Context(), id))
		c.Header(httputil.HeaderRequestID, id)

		c.Next()
	}
}
EOF

write internal/transport/http/middleware/recovery.go << 'EOF'
package middleware

import (
	"github.com/gin-gonic/gin"

	"dexter/pkg/http/httputil"
	"dexter/pkg/http/response"
)

// Recovery is the HTTP panic recovery middleware: it logs the panic and
// answers with a generic 500 instead of letting the connection drop.
func Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			// recover must be called here, directly in the deferred function;
			// from inside a helper it returns nil and the panic keeps unwinding.
			recovered := recover()
			if recovered == nil {
				return
			}

			httputil.LogPanic(c.Request.Context(), recovered, &httputil.RequestInfo{
				Method: c.Request.Method,
				Path:   c.Request.URL.Path,
			})
			if !c.Writer.Written() {
				response.InternalServerError(c, "internal server error")
			}
			c.Abort()
		}()
		c.Next()
	}
}
EOF

write internal/transport/http/middleware/logger.go << 'EOF'
package middleware

import (
	"time"

	"github.com/gin-gonic/gin"

	"dexter/pkg/http/httputil"
)

// Logger is the HTTP request logging middleware. It never reads the request
// body: passwords and tokens travel there.
func Logger() gin.HandlerFunc {
	return func(c *gin.Context) {
		startTime := time.Now()

		c.Next()

		info := &httputil.RequestInfo{
			Method:     c.Request.Method,
			Path:       c.Request.URL.Path,
			StatusCode: c.Writer.Status(),
			ClientIP:   c.ClientIP(),
			Latency:    time.Since(startTime),
			UserAgent:  c.Request.UserAgent(),
		}
		if len(c.Errors) > 0 {
			info.ErrorMessage = c.Errors.String()
		}
		httputil.LogRequest(c.Request.Context(), info)
	}
}
EOF

write internal/transport/http/middleware/error_handler.go << 'EOF'
package middleware

import (
	"errors"

	"github.com/gin-gonic/gin"

	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/http/response"
)

// ErrorHandler converts errors registered on gin.Context by handlers into
// standard HTTP responses. A handler hands a business or infrastructure
// error over with `_ = c.Error(err)` and returns.
func ErrorHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()

		if c.Writer.Written() || len(c.Errors) == 0 {
			return
		}

		response.Error(c, toAppError(c.Errors.Last().Err))
	}
}

// toAppError translates domain sentinel errors into the application errors
// that carry their reason and HTTP status. Without an entry here a sentinel
// such as order.ErrNotFound reaches the client as a generic 500 instead of a
// 404.
//
// An error that already carries an application error is returned unchanged,
// so the application layer can still pick a more specific one. Register every
// new domain sentinel here; unmapped errors stay a 500 and their text is not
// sent to the client.
func toAppError(err error) error {
	if _, ok := errors.AsType[*apperrors.Error](err); ok {
		return err
	}

	// switch {
	// case errors.Is(err, order.ErrNotFound):
	// 	return apperrors.ErrNotFound.WithMessage("order not found")
	// }
	return err
}
EOF

write internal/transport/http/router/router.go << 'EOF'
// Package router declares the HTTP routes of the service.
package router

import (
	"fmt"

	"github.com/gin-gonic/gin"

	"dexter/pkg/core/validator"
	"dexter/pkg/http/response"
	"dexter/services/__SERVICE__/internal/config"
	"dexter/services/__SERVICE__/internal/transport/http/handler"
	"dexter/services/__SERVICE__/internal/transport/http/middleware"
)

// Dependencies is what the router needs. Bootstrap fills it: the router
// declares routes and knows nothing about how a handler is built.
type Dependencies struct {
	Config *config.Config
	Health *handler.HealthHandler
}

type pingResponse struct {
	Message string `json:"message"`
}

// Setup configures and returns the router.
func Setup(deps *Dependencies) (*gin.Engine, error) {
	gin.SetMode(deps.Config.Server.Mode)

	// Validation errors name fields as the client sent them (json / form / uri tags).
	validator.Init()

	r := gin.New()
	if err := r.SetTrustedProxies(deps.Config.Server.TrustedProxies); err != nil {
		return nil, fmt.Errorf("server.trusted_proxies: %w", err)
	}

	// The chain is registered globally, so it also covers requests that match
	// no route. The order matters: the request ID comes first so that every
	// log line carries it, and ErrorHandler last so that it sees the errors
	// handlers register.
	r.Use(
		middleware.RequestID(),
		middleware.Recovery(),
		middleware.Logger(),
		middleware.ErrorHandler(),
	)

	r.GET("/health", deps.Health.Check)

	v1 := r.Group("/api/v1")
	{
		v1.GET("/ping", func(c *gin.Context) {
			response.OK(c, pingResponse{Message: "pong"})
		})
	}

	return r, nil
}
EOF

write internal/transport/http/router/router_test.go << 'EOF'
package router

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/http/httputil"
	"dexter/services/__SERVICE__/internal/config"
	"dexter/services/__SERVICE__/internal/transport/http/handler"
)

// newEngine sets the router up as bootstrap does, with the given probes.
func newEngine(t *testing.T, checks map[string]handler.HealthCheck) *gin.Engine {
	t.Helper()

	cfg := &config.Config{}
	cfg.Server.Mode = gin.TestMode
	engine, err := Setup(&Dependencies{Config: cfg, Health: handler.NewHealthHandler(checks)})
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}
	return engine
}

func get(engine *gin.Engine, path string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

func TestHealth(t *testing.T) {
	down := func(context.Context) error { return errors.New("connection refused") }
	up := func(context.Context) error { return nil }

	tests := []struct {
		name       string
		checks     map[string]handler.HealthCheck
		wantStatus int
		wantBody   string
	}{
		{"no dependencies", nil, http.StatusOK, `{"status":"ok","checks":{}}`},
		{"every dependency answers", map[string]handler.HealthCheck{"db": up}, http.StatusOK, `{"status":"ok","checks":{"db":true}}`},
		{"a dependency is down", map[string]handler.HealthCheck{"db": down}, http.StatusServiceUnavailable, `{"status":"degraded","checks":{"db":false}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := get(newEngine(t, tt.checks), "/health")

			if got.Code != tt.wantStatus || strings.TrimSpace(got.Body.String()) != tt.wantBody {
				t.Errorf("GET /health = %d %s, want %d %s", got.Code, got.Body, tt.wantStatus, tt.wantBody)
			}
		})
	}
}

// What a handler hands over with c.Error is answered in the shared error
// format. An error that is not an application error is a 500 whose cause
// stays in the log.
func TestErrors_AreAnsweredInTheSharedFormat(t *testing.T) {
	engine := newEngine(t, nil)
	engine.GET("/missing", func(c *gin.Context) { _ = c.Error(apperrors.ErrNotFound) })
	engine.GET("/broken", func(c *gin.Context) { _ = c.Error(errors.New("pgx: password authentication failed")) })
	engine.GET("/panic", func(*gin.Context) { panic("nil map") })

	tests := []struct {
		path       string
		wantCode   int
		wantStatus string
	}{
		{"/missing", http.StatusNotFound, "NOT_FOUND"},
		{"/broken", http.StatusInternalServerError, "INTERNAL"},
		{"/panic", http.StatusInternalServerError, "INTERNAL"},
		{"/no-such-route", http.StatusNotFound, ""},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got := get(engine, tt.path)

			if got.Code != tt.wantCode {
				t.Fatalf("GET %s = %d, want %d", tt.path, got.Code, tt.wantCode)
			}
			// The chain is global: even a request that matches no route gets its ID.
			if got.Header().Get(httputil.HeaderRequestID) == "" {
				t.Errorf("GET %s has no %s header", tt.path, httputil.HeaderRequestID)
			}
			if tt.wantStatus == "" {
				return
			}
			var body struct {
				Error struct {
					Code   int    `json:"code"`
					Status string `json:"status"`
				} `json:"error"`
			}
			if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
				t.Fatalf("GET %s body is not the error format: %v: %s", tt.path, err, got.Body)
			}
			if body.Error.Code != tt.wantCode || body.Error.Status != tt.wantStatus {
				t.Errorf("GET %s error = %+v, want code %d and status %s", tt.path, body.Error, tt.wantCode, tt.wantStatus)
			}
			if strings.Contains(got.Body.String(), "pgx") || strings.Contains(got.Body.String(), "nil map") {
				t.Errorf("GET %s leaks the cause to the client: %s", tt.path, got.Body)
			}
		})
	}
}

func TestSetup_RefusesABadProxyList(t *testing.T) {
	cfg := &config.Config{}
	cfg.Server.Mode = gin.TestMode
	cfg.Server.TrustedProxies = []string{"not-an-address"}

	if _, err := Setup(&Dependencies{Config: cfg, Health: handler.NewHealthHandler(nil)}); err == nil {
		t.Fatal("Setup() accepted a trusted proxy that is not an address")
	}
}
EOF

write cmd/server/main.go << 'EOF'
// Command server runs the service.
package main

import (
	"flag"
	"log"

	"dexter/services/__SERVICE__/internal/bootstrap"
)

func main() {
	configPath := flag.String("config", "config/config.yaml", "config file path")
	flag.Parse()

	app, err := bootstrap.InitializeApp(*configPath)
	if err != nil {
		log.Fatalf("Failed to initialize application: %v", err)
	}
	if err := app.Run(); err != nil {
		log.Fatalf("Application error: %v", err)
	}
}
EOF

# Create Makefile
cat > "$SERVICE_DIR/Makefile" << EOF
.PHONY: build run dev test clean

# Development mode (hot reload)
dev:
	@~/go/bin/air

# Build
build:
	@echo "📦 Building $SERVICE_NAME..."
	@mkdir -p bin
	@go build -o bin/$SERVICE_NAME ./cmd/server/
	@echo "✅ Done: bin/$SERVICE_NAME"

# Run
run:
	@go run ./cmd/server/ -config config/config.yaml

# Run tests
test:
	@go test -v ./...

# Clean
clean:
	@rm -rf bin/ tmp/
EOF

# Create Dockerfile
# Build from the repository root: docker build -f services/$SERVICE_NAME/Dockerfile .
cat > "$SERVICE_DIR/Dockerfile" << EOF
# Build stage
FROM golang:1.27-alpine AS builder

WORKDIR /build

# The image build copies only this service and shared packages; no workspace.
ENV GOWORK=off

# Copy shared packages
COPY pkg ./pkg

# Copy service code
COPY services/$SERVICE_NAME ./services/$SERVICE_NAME

WORKDIR /build/services/$SERVICE_NAME

# Download dependencies
RUN go mod download

# Build
RUN CGO_ENABLED=0 GOOS=linux go build -o $SERVICE_NAME ./cmd/server/

# Runtime stage
FROM alpine:3.24

WORKDIR /app

# Install timezone data
RUN apk --no-cache add ca-certificates tzdata

# Copy the binary from builder
COPY --from=builder /build/services/$SERVICE_NAME/$SERVICE_NAME .

# Create config directory (config files are mounted via docker-compose volumes)
RUN mkdir -p ./config

EXPOSE 8080 50051

CMD ["./$SERVICE_NAME", "-config", "config/config.yaml"]
EOF

# Create empty .gitkeep files to preserve the directory structure
touch "$SERVICE_DIR/internal/application/.gitkeep"
touch "$SERVICE_DIR/internal/domain/.gitkeep"
touch "$SERVICE_DIR/internal/transport/grpc/.gitkeep"
touch "$SERVICE_DIR/internal/infrastructure/persistence/postgres/.gitkeep"
touch "$SERVICE_DIR/internal/infrastructure/external/.gitkeep"
touch "$SERVICE_DIR/internal/infrastructure/queue/.gitkeep"

if [ -n "${NEW_SERVICE_DIR:-}" ]; then
    # Not a service of this workspace: whoever asked for it finishes the module.
    exit 0
fi

# Update go.work (must happen first, otherwise the new module cannot resolve dexter/pkg)
echo -e "${YELLOW}🔧 Updating go.work...${NC}"
cd "$ROOT_DIR"
if [ -f "go.work" ]; then
    go work use "./services/$SERVICE_NAME"
    go work sync 2>/dev/null || true
fi

# Run go mod tidy
echo -e "${YELLOW}📦 Initializing dependencies...${NC}"
cd "$SERVICE_DIR" && go mod tidy 2>/dev/null || true

echo -e "${GREEN}━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━${NC}"
echo -e "${GREEN}✅ Service created successfully!${NC}"
echo -e "${GREEN}━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━${NC}"
echo -e ""
echo -e "📍 Service path: ${SERVICE_DIR}"
echo -e ""
echo -e "🚀 Get started:"
echo -e "   cd services/$SERVICE_NAME"
echo -e "   make dev"
echo -e ""
echo -e "📡 Test the endpoints:"
echo -e "   curl http://localhost:8080/health"
echo -e "   curl http://localhost:8080/api/v1/ping"
echo -e ""
