package bootstrap

import (
	"strings"
	"testing"

	"dexter/pkg/grpc/grpcutil"
	"dexter/services/api/internal/config"

	"github.com/gin-gonic/gin"
)

func grpcConfig(mode, token string) *config.Config {
	cfg := &config.Config{}
	cfg.Server.Mode = mode
	cfg.GRPC.AuthToken = token
	return cfg
}

// TestProvideGRPCServer_ReleaseRequiresAToken keeps a deployment from exposing
// the internal gRPC API unauthenticated or behind the template's placeholder.
func TestProvideGRPCServer_ReleaseRequiresAToken(t *testing.T) {
	tests := []struct {
		name    string
		mode    string
		token   string
		wantErr string
	}{
		{name: "release without a token", mode: gin.ReleaseMode, wantErr: "grpc.auth_token"},
		{name: "release with the placeholder", mode: gin.ReleaseMode, token: "change-me", wantErr: "grpc.auth_token"},
		{name: "release with a real token", mode: gin.ReleaseMode, token: strings.Repeat("k", grpcutil.MinAuthTokenLength)},
		{name: "debug without a token", mode: gin.DebugMode},
		{name: "debug with a short token", mode: gin.DebugMode, token: "dev"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, err := ProvideGRPCServer(grpcConfig(tt.mode, tt.token))

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("ProvideGRPCServer() error = %v, want one naming %s", err, tt.wantErr)
				}
				return
			}
			if err != nil || server == nil {
				t.Fatalf("ProvideGRPCServer() = %v, %v, want a server", server, err)
			}
		})
	}
}

func TestProvideGRPCServer_RejectsBrokenTLS(t *testing.T) {
	cfg := grpcConfig(gin.DebugMode, "")
	cfg.GRPC.TLS = grpcutil.TLSConfig{Enabled: true}

	if _, err := ProvideGRPCServer(cfg); err == nil || !strings.Contains(err.Error(), "tls") {
		t.Fatalf("ProvideGRPCServer() error = %v, want a TLS configuration error", err)
	}
}
