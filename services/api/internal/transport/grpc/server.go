package grpc

import (
	"fmt"
	"net"

	"dexter/pkg/core/logger"
	paymentv1 "dexter/pkg/proto/payment/v1"

	"go.uber.org/zap"
	"google.golang.org/grpc"
)

// Server wraps the gRPC server and its listen address.
type Server struct {
	server  *grpc.Server
	address string
}

// NewServer creates a gRPC server listening on the given port. opts carry the
// transport credentials and interceptors (pkg/grpc/grpcutil.ServerOptions),
// which the bootstrap layer builds from the configuration.
func NewServer(port int, opts ...grpc.ServerOption) *Server {
	server := grpc.NewServer(opts...)

	// Register services
	paymentHandler := NewPaymentHandler()
	paymentv1.RegisterPaymentServiceServer(server, paymentHandler)

	return &Server{
		server:  server,
		address: fmt.Sprintf(":%d", port),
	}
}

// Start starts the gRPC server.
func (s *Server) Start() error {
	lis, err := net.Listen("tcp", s.address)
	if err != nil {
		return fmt.Errorf("failed to listen: %w", err)
	}

	logger.Info("gRPC server starting", zap.String("address", s.address)) //nolint:forbidigo // server lifecycle, no request context

	if err := s.server.Serve(lis); err != nil {
		return fmt.Errorf("failed to serve: %w", err)
	}

	return nil
}

// Stop gracefully stops the gRPC server.
func (s *Server) Stop() {
	logger.Info("Stopping gRPC server...") //nolint:forbidigo // server lifecycle, no request context
	s.server.GracefulStop()
	logger.Info("gRPC server stopped") //nolint:forbidigo // server lifecycle, no request context
}
