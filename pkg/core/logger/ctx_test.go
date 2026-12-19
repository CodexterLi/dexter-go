package logger

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestCtx_AddsTheActiveSpan(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	t.Cleanup(Replace(zap.New(core)))

	traceID, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	spanID, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	inSpan := trace.ContextWithSpanContext(context.Background(),
		trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID}))

	Ctx(inSpan).Info("inside a span")
	Ctx(context.Background()).Info("outside any span")

	entries := logs.All()
	inside, outside := entries[0].ContextMap(), entries[1].ContextMap()
	if inside["trace_id"] != traceID.String() || inside["span_id"] != spanID.String() {
		t.Errorf("fields inside a span = %v, want trace_id %s and span_id %s", inside, traceID, spanID)
	}
	if len(outside) != 0 {
		t.Errorf("fields outside any span = %v, want none", outside)
	}
}

// Ctx returns a logger that is called directly, unlike the package-level
// helpers: the caller it reports must be the line that logged.
func TestCtx_ReportsItsCaller(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	t.Cleanup(Replace(zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1))))

	Ctx(context.Background()).Info("direct")
	Info("through the helper")

	for _, entry := range logs.All() {
		if got := entry.Caller.Function; got != "dexter/pkg/core/logger.TestCtx_ReportsItsCaller" {
			t.Errorf("%q reports caller %s, want this test", entry.Message, got)
		}
	}
}
