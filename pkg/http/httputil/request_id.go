package httputil

import (
	"context"
	"uuid"
)

// HeaderRequestID is the header that carries the request ID, on the request
// (when a gateway or client supplies one) and on every response.
const HeaderRequestID = "X-Request-ID"

// maxRequestIDLength bounds the IDs accepted from an incoming header.
const maxRequestIDLength = 64

type requestIDKey struct{}

// NewRequestID returns a new request ID. It is a UUIDv7, so IDs sort by the
// time the request arrived.
func NewRequestID() string {
	return uuid.NewV7().String()
}

// ValidRequestID reports whether id is safe to adopt from an incoming header:
// 1 to 64 characters of letters, digits, '-', '_' or '.'. Anything else is
// replaced by a generated ID, so untrusted input never reaches the logs.
func ValidRequestID(id string) bool {
	if id == "" || len(id) > maxRequestIDLength {
		return false
	}
	for i := range len(id) {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '-', c == '_', c == '.':
		default:
			return false
		}
	}
	return true
}

// ContextWithRequestID returns a copy of ctx that carries the request ID.
func ContextWithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestIDFromContext returns the request ID stored in ctx, or "" when ctx
// does not belong to an HTTP request.
func RequestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}
