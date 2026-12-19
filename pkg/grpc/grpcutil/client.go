package grpcutil

import (
	"context"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// DialOptions returns the options a gRPC client connection is created with:
// transport credentials, a client span for every call and interceptors that
// attach the service token.
//
// The span carries the trace to the server in the call metadata
// ("traceparent"). A caller that is not in a trace yet (a background job
// starting a flow) begins one with the call, so the call and whatever it
// triggers downstream can be found under one trace ID.
func DialOptions(cfg ClientConfig) ([]grpc.DialOption, error) {
	creds, err := clientCredentials(cfg.TLS)
	if err != nil {
		return nil, err
	}

	return []grpc.DialOption{
		grpc.WithTransportCredentials(creds),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpc.WithChainUnaryInterceptor(outgoingUnary(cfg.AuthToken)),
		grpc.WithChainStreamInterceptor(outgoingStream(cfg.AuthToken)),
	}, nil
}

// outgoing returns ctx with the service token added to the call metadata.
func outgoing(ctx context.Context, token string) context.Context {
	if token == "" {
		return ctx
	}
	return metadata.AppendToOutgoingContext(ctx, metadataAuthorization, bearerPrefix+token)
}

func outgoingUnary(token string) grpc.UnaryClientInterceptor {
	return func(
		ctx context.Context, method string, req, reply any, conn *grpc.ClientConn,
		invoker grpc.UnaryInvoker, opts ...grpc.CallOption,
	) error {
		return invoker(outgoing(ctx, token), method, req, reply, conn, opts...)
	}
}

func outgoingStream(token string) grpc.StreamClientInterceptor {
	return func(
		ctx context.Context, desc *grpc.StreamDesc, conn *grpc.ClientConn, method string,
		streamer grpc.Streamer, opts ...grpc.CallOption,
	) (grpc.ClientStream, error) {
		return streamer(outgoing(ctx, token), desc, conn, method, opts...)
	}
}
