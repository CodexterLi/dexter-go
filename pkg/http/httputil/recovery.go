package httputil

import (
	"context"

	"dexter/pkg/core/logger"

	"go.uber.org/zap"
)

// LogPanic logs a panic value recovered from an HTTP handler, with the stack of
// the panicking goroutine. ctx is the request context: the entry carries its
// request ID and the trace and span IDs of its active span.
// Framework-agnostic core logic, usable by adapters for Gin/Fiber/Chi, etc.
//
// recover() only stops a panic when the deferred function calls it directly, so
// the adapter recovers and hands the value over:
//
//	defer func() {
//		if recovered := recover(); recovered != nil {
//			httputil.LogPanic(ctx, recovered, &httputil.RequestInfo{...})
//			// write the 500 response
//		}
//	}()
//
// Only the identifying fields of info are logged: the method and path.
func LogPanic(ctx context.Context, recovered any, info *RequestInfo) {
	logger.Ctx(ctx).Error("Panic recovered",
		zap.Any("error", recovered),
		zap.String("request_id", RequestIDFromContext(ctx)),
		zap.String("method", info.Method),
		zap.String("path", info.Path),
		zap.Stack("stack"),
	)
}
