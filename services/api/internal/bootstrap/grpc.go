package bootstrap

import (
	"fmt"

	"dexter/pkg/core/logger"
	"dexter/pkg/grpc/grpcutil"
	"dexter/services/api/internal/config"
	grpcserver "dexter/services/api/internal/transport/grpc"

	"github.com/gin-gonic/gin"
)

// ProvideGRPCServer provides the gRPC server other services call.
//
// In release mode callers must authenticate: starting without grpc.auth_token,
// or with one too short to be a real secret, is refused, so a deployment can
// never expose the internal API on a placeholder. In development an empty
// token leaves the server open, with a warning.
func ProvideGRPCServer(cfg *config.Config) (*grpcserver.Server, error) {
	if cfg.Server.Mode == gin.ReleaseMode {
		if err := grpcutil.ValidateAuthToken(cfg.GRPC.AuthToken); err != nil {
			return nil, fmt.Errorf("grpc.auth_token: %w (required in release mode; generate one with `openssl rand -hex 32`)", err)
		}
	} else if cfg.GRPC.AuthToken == "" {
		logger.Warn("gRPC server accepts unauthenticated callers; set grpc.auth_token in production")
	}

	opts, err := grpcutil.ServerOptions(cfg.GRPC)
	if err != nil {
		return nil, fmt.Errorf("grpc: %w", err)
	}
	return grpcserver.NewServer(cfg.Server.GRPCPort, opts...), nil
}
