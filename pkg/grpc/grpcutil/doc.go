// Package grpcutil holds what every gRPC server and client of the project
// shares: how one service proves itself to another, how the connection is
// encrypted, and how the trace of a request crosses the call.
//
//   - Authentication is a shared token the caller sends as
//     "authorization: Bearer <token>" metadata. A server without a token
//     accepts every caller, which is only acceptable in development.
//   - TLS is optional and independent of the token. Without it the token
//     travels in clear text, so plain connections belong on a private network
//     only. With a CA configured on the server, callers must also present a
//     certificate (mutual TLS).
//   - Every call is a span on both sides (OpenTelemetry). The W3C trace
//     context travels in the "traceparent" metadata key, so the server's span
//     continues the caller's trace. Call metadata is not recorded: the token
//     never reaches the telemetry.
//   - A panicking handler answers codes.Internal instead of taking the
//     process down.
package grpcutil
