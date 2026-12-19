package bootstrap

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"dexter/pkg/core/logger"
	"dexter/pkg/core/telemetry"
	"dexter/pkg/grpc/grpcutil"
	"dexter/services/worker/internal/blockchain"
	"dexter/services/worker/internal/client"
	"dexter/services/worker/internal/config"

	"go.uber.org/zap"
)

// App is the worker application.
type App struct {
	config   *config.Config
	listener *blockchain.PaymentListener
	// shutdownTelemetry flushes the spans and metrics still buffered.
	shutdownTelemetry telemetry.ShutdownFunc
	paymentClient     *client.PaymentClient
}

// NewApp creates the application instance.
func NewApp(cfg *config.Config) (*App, error) {
	// Initialize logging
	if err := logger.Init(cfg.Log.Level, cfg.Log.Format); err != nil {
		return nil, err
	}

	// Set up tracing and metrics before anything that is traced is built
	shutdownTelemetry, err := setupTelemetry(cfg)
	if err != nil {
		return nil, fmt.Errorf("telemetry: %w", err)
	}

	// Create the gRPC client
	if cfg.GRPC.AuthToken == "" {
		logger.Warn("gRPC calls carry no service token; set grpc.auth_token to the api service's token in production")
	}
	dialOpts, err := grpcutil.DialOptions(cfg.GRPC.ClientConfig)
	if err != nil {
		return nil, fmt.Errorf("grpc: %w", err)
	}
	paymentClient, err := client.NewPaymentClient(cfg.GRPC.APIServiceAddr, cfg.GRPC.Timeout, dialOpts...)
	if err != nil {
		return nil, err
	}

	// Create the blockchain listener
	listenerCfg := &blockchain.ListenerConfig{
		WSUrl:                  cfg.Blockchain.WSUrl,
		PaymentContractAddress: cfg.Blockchain.PaymentContractAddress,
		FromBlock:              cfg.Blockchain.FromBlock,
		HealthCheckInterval:    cfg.Blockchain.HealthCheckInterval,
	}

	listener, err := blockchain.NewPaymentListener(listenerCfg)
	if err != nil {
		return nil, err
	}

	// Create the event handler and attach it to the listener
	handler := NewPaymentEventHandler(paymentClient)
	listener.SetEventHandler(handler)

	return &App{
		config:            cfg,
		listener:          listener,
		shutdownTelemetry: shutdownTelemetry,
		paymentClient:     paymentClient,
	}, nil
}

// Run starts the listener and blocks until an interrupt signal arrives.
func (a *App) Run() error {
	logger.Info("Starting worker...")

	// Start the listener
	go func() {
		if err := a.listener.Start(context.Background()); err != nil {
			logger.Fatal("Failed to start worker", zap.Error(err))
		}
	}()

	logger.Info("Worker is running")

	// Wait for an interrupt signal
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("Shutting down worker...")

	return a.Shutdown()
}

// Shutdown gracefully shuts down the application.
func (a *App) Shutdown() error {
	// Stop the listener
	a.listener.Stop()
	logger.Info("Worker stopped")

	// Close the gRPC client
	if err := a.paymentClient.Close(); err != nil {
		logger.Error("Failed to close payment client", zap.Error(err))
	}

	// Send the spans and metrics still buffered
	flushTelemetry(a.shutdownTelemetry)

	// Flush buffered log entries
	_ = logger.Sync()

	logger.Info("Worker exited gracefully")
	return nil
}
