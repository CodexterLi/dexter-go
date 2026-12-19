package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"dexter/pkg/core/logger"
	"dexter/pkg/core/telemetry"
	"dexter/pkg/infra/database"
	"dexter/services/api/internal/config"
	"dexter/services/api/internal/infrastructure/messaging"
	grpcserver "dexter/services/api/internal/transport/grpc"
	"dexter/services/api/internal/transport/http/middleware"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// App is the main application container.
type App struct {
	config *config.Config
	// shutdownTelemetry flushes the spans and metrics still buffered.
	shutdownTelemetry telemetry.ShutdownFunc
	server            *http.Server
	debugServer       *http.Server // optional pprof listener; nil when disabled
	grpcServer        *grpcserver.Server
	router            *gin.Engine
	db                *database.PostgresDB
	redis             *database.RedisClient
	deps              *Dependencies
	wsContext         context.Context
	wsCancel          context.CancelFunc
}

// NewApp creates an App instance from the components InitializeApp built.
func NewApp(
	cfg *config.Config,
	shutdownTelemetry telemetry.ShutdownFunc,
	db *database.PostgresDB,
	redis *database.RedisClient,
	deps *Dependencies,
	r *gin.Engine,
) *App {
	// Initialize the logger
	if err := logger.Init(cfg.Log.Level, cfg.Log.Format); err != nil {
		logger.Fatal("Failed to initialize logger", zap.Error(err))
	}

	// Disable Gin's default log output (route registration messages)
	gin.DefaultWriter = io.Discard

	addr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)

	// Create the HTTP multiplexer
	mux := http.NewServeMux()

	// WebSocket endpoint (bypasses Gin, handled directly)
	if deps.WebSocketHandler != nil {
		mux.HandleFunc("/ws", deps.WebSocketHandler.HandleConnection)
	}

	// All other requests go through Gin, each inside a server span
	mux.Handle("/", middleware.TraceHandler(telemetryServerName(cfg), r))

	server := &http.Server{
		Addr:           addr,
		Handler:        mux,
		MaxHeaderBytes: 1 << 20,
	}

	wsContext, wsCancel := context.WithCancel(context.Background())

	return &App{
		config:            cfg,
		shutdownTelemetry: shutdownTelemetry,
		server:            server,
		debugServer:       newDebugServer(cfg.Server.PprofAddr),
		grpcServer:        deps.GRPCServer,
		router:            r,
		db:                db,
		redis:             redis,
		deps:              deps,
		wsContext:         wsContext,
		wsCancel:          wsCancel,
	}
}

// Run starts the HTTP API service.
func (a *App) Run() error {
	// Start the WebSocket Hub
	go a.deps.WebSocketHub.Run(a.wsContext)

	// Start the notification consumer
	go a.startNotifyConsumer()

	// Start the gRPC server
	go func() {
		if err := a.grpcServer.Start(); err != nil {
			logger.Fatal(fmt.Sprintf("failed to start gRPC server: %v", err))
		}
	}()

	// Start the HTTP server
	go func() {
		if err := a.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatal(fmt.Sprintf("failed to start server: %v", err))
		}
	}()

	// Start the optional diagnostics server (pprof)
	if a.debugServer != nil {
		go a.serveDebug()
	}

	// Print startup info
	printBanner(a.server.Addr, a.config.Server.GRPCPort, a.config.Server.Mode)

	// Wait for an interrupt signal
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("Shutting down HTTP API Server...")

	return a.Shutdown()
}

// serveDebug runs the diagnostics server. A failure here is logged rather than
// treated as fatal: diagnostics must never take the API down.
func (a *App) serveDebug() {
	logger.Info("Debug server starting", zap.String("address", a.debugServer.Addr))
	if err := a.debugServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("Debug server stopped unexpectedly", zap.Error(err))
	}
}

// startNotifyConsumer starts the notification consumer.
func (a *App) startNotifyConsumer() {
	if a.deps.NotifyConsumer == nil {
		return
	}

	err := a.deps.NotifyConsumer.Start(a.wsContext, func(n *messaging.Message) {
		a.deps.WebSocketHub.SendToChannel(n.Channel, n.Type, n.Data)
	})
	if err != nil && err != context.Canceled {
		logger.Error("Notification consumer error", zap.Error(err))
	}
}

// Shutdown gracefully shuts down the HTTP API service.
func (a *App) Shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Stop the WebSocket Hub
	logger.Info("Stopping WebSocket Hub...")
	a.wsCancel()
	logger.Info("WebSocket Hub stopped")

	// Stop the gRPC server
	a.grpcServer.Stop()

	// Stop the diagnostics server
	if a.debugServer != nil {
		if err := a.debugServer.Shutdown(ctx); err != nil {
			logger.Error("Failed to stop debug server", zap.Error(err))
		}
	}

	// Shut down the HTTP server
	if err := a.server.Shutdown(ctx); err != nil {
		logger.Error("Server forced to shutdown", zap.Error(err))
		return err
	}
	logger.Info("HTTP Server stopped")

	// Send the spans and metrics still buffered, now that no request is running
	flushTelemetry(a.shutdownTelemetry)

	// Close the Redis connection
	if err := a.redis.Close(); err != nil {
		logger.Error("Failed to close Redis", zap.Error(err))
	}

	// Close the database connection
	a.db.Close()
	logger.Info("Database closed")

	// Flush buffered log entries
	_ = logger.Sync()

	logger.Info("HTTP API Server exited gracefully")
	return nil
}

// printBanner prints where the service listens. It names no project, so a
// rename leaves it as it is.
func printBanner(addr string, grpcPort int, mode string) {
	fmt.Println()
	fmt.Printf("  🚀 HTTP Server running at http://%s\n", addr)
	fmt.Printf("  🔌 gRPC Server running at :%d\n", grpcPort)
	fmt.Printf("  📝 Mode: %s\n\n", mode)
}
