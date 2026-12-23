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
	if err := logger.Init(cfg.Log.Level, cfg.Log.Format); err != nil {
		logger.Fatal("Failed to initialize logger", zap.Error(err))
	}

	// Suppress Gin's startup route-dump output.
	gin.DefaultWriter = io.Discard

	addr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)
	mux := http.NewServeMux()
	if deps.WebSocketHandler != nil {
		// WebSocket bypasses Gin so upgrades run directly on net/http.
		mux.HandleFunc("/ws", deps.WebSocketHandler.HandleConnection)
	}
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
	go a.deps.WebSocketHub.Run(a.wsContext)
	go a.startNotifyConsumer()

	go func() {
		if err := a.grpcServer.Start(); err != nil {
			logger.Fatal(fmt.Sprintf("failed to start gRPC server: %v", err))
		}
	}()

	go func() {
		if err := a.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatal(fmt.Sprintf("failed to start server: %v", err))
		}
	}()

	if a.debugServer != nil {
		go a.serveDebug()
	}

	printBanner(a.server.Addr, a.config.Server.GRPCPort, a.config.Server.Mode)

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
	if err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("Notification consumer error", zap.Error(err))
	}
}

// Shutdown gracefully shuts down the HTTP API service.
func (a *App) Shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	logger.Info("Stopping WebSocket Hub...")
	a.wsCancel()
	logger.Info("WebSocket Hub stopped")

	a.grpcServer.Stop()

	if a.debugServer != nil {
		if err := a.debugServer.Shutdown(ctx); err != nil {
			logger.Error("Failed to stop debug server", zap.Error(err))
		}
	}

	if err := a.server.Shutdown(ctx); err != nil {
		logger.Error("Server forced to shutdown", zap.Error(err))
		return err
	}
	logger.Info("HTTP Server stopped")

	// Flush telemetry after no request is running so final spans are exported.
	flushTelemetry(a.shutdownTelemetry)

	if err := a.redis.Close(); err != nil {
		logger.Error("Failed to close Redis", zap.Error(err))
	}

	a.db.Close()
	logger.Info("Database closed")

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
