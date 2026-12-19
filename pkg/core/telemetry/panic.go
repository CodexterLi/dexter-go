package telemetry

import (
	"context"
	"fmt"
	"runtime/debug"

	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

// RecordPanic marks the span active in ctx as failed by a panic the caller
// recovered. Call it from the deferred function that recovered, so the stack
// is still the panicking one.
//
// The event carries the type of the panic value and the stack, not the value
// itself: a panic message can quote anything, and the log entry of the panic,
// which has the same trace ID, already holds it.
func RecordPanic(ctx context.Context, recovered any) {
	span := trace.SpanFromContext(ctx)
	if !span.IsRecording() {
		return
	}
	span.AddEvent(semconv.ExceptionEventName, trace.WithAttributes(
		semconv.ExceptionType(fmt.Sprintf("%T", recovered)),
		semconv.ExceptionStacktrace(string(debug.Stack())),
	))
	span.SetStatus(codes.Error, "panic")
}
