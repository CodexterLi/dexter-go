package grpcutil

import (
	"context"
	"crypto/subtle"
	"strings"

	"dexter/pkg/core/logger"
	"dexter/pkg/core/telemetry"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// Metadata keys. gRPC lower-cases metadata keys.
const (
	metadataAuthorization = "authorization"
	bearerPrefix          = "Bearer "
)

// ServerOptions returns the options a gRPC server is created with: transport
// credentials, a server span for every call (it joins the caller's trace or
// starts one, and feeds the RPC metrics) and, for unary and streaming calls
// alike, the interceptor chain panic recovery → authentication.
//
// The span is opened by a stats handler, which runs before the interceptors:
// they, and the handler behind them, see it in the context. Call metadata is
// not recorded on it, so the service token never reaches the telemetry.
func ServerOptions(cfg ServerConfig) ([]grpc.ServerOption, error) {
	creds, err := serverCredentials(cfg.TLS)
	if err != nil {
		return nil, err
	}

	return []grpc.ServerOption{
		grpc.Creds(creds),
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.ChainUnaryInterceptor(recoverUnaryServer, authUnaryServer(cfg.AuthToken)),
		grpc.ChainStreamInterceptor(recoverStreamServer, authStreamServer(cfg.AuthToken)),
	}, nil
}

// logPanic records a recovered panic on the call's span and in the log, with
// the trace it happened in.
func logPanic(ctx context.Context, method string, recovered any) {
	telemetry.RecordPanic(ctx, recovered)
	logger.Ctx(ctx).Error("Panic recovered",
		zap.Any("error", recovered),
		zap.String("method", method),
		zap.Stack("stack"),
	)
}

func recoverUnaryServer(
	ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler,
) (resp any, err error) {
	// recover must be called directly by the deferred function.
	defer func() {
		if recovered := recover(); recovered != nil {
			logPanic(ctx, info.FullMethod, recovered)
			resp, err = nil, status.Error(codes.Internal, "internal error")
		}
	}()
	return handler(ctx, req)
}

func recoverStreamServer(
	srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler,
) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			logPanic(stream.Context(), info.FullMethod, recovered)
			err = status.Error(codes.Internal, "internal error")
		}
	}()
	return handler(srv, stream)
}

// authenticate checks the caller's token. An empty expected token switches
// authentication off.
func authenticate(ctx context.Context, expected string) error {
	if expected == "" {
		return nil
	}

	md, _ := metadata.FromIncomingContext(ctx)
	values := md.Get(metadataAuthorization)
	if len(values) == 0 {
		return status.Error(codes.Unauthenticated, "missing service token")
	}
	token, ok := strings.CutPrefix(values[0], bearerPrefix)
	// Constant time, so the comparison does not reveal how much of a guess was right.
	if !ok || subtle.ConstantTimeCompare([]byte(token), []byte(expected)) != 1 {
		return status.Error(codes.Unauthenticated, "invalid service token")
	}
	return nil
}

func authUnaryServer(token string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if err := authenticate(ctx, token); err != nil {
			return nil, err
		}
		return handler(ctx, req)
	}
}

func authStreamServer(token string) grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if err := authenticate(stream.Context(), token); err != nil {
			return err
		}
		return handler(srv, stream)
	}
}
