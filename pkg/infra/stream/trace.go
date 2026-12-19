package stream

import (
	"context"
	"maps"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

// tracerName is the instrumentation scope of the spans started here.
const tracerName = "dexter/pkg/infra/stream"

// withTraceContext returns the fields of a message to publish, plus the trace
// context of ctx in the fields of the W3C Trace Context (traceparent, and
// tracestate when set). Those field names are reserved: a consumer continues
// the publisher's trace from them. Without an active trace values is returned
// as it is.
func withTraceContext(ctx context.Context, values map[string]any) map[string]any {
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	if len(carrier) == 0 {
		return values
	}

	// The caller keeps its map: publishing must not add fields behind its back.
	out := make(map[string]any, len(values)+len(carrier))
	maps.Copy(out, values)
	for field, value := range carrier {
		out[field] = value
	}
	return out
}

// StartConsumerSpan starts the span of handling one consumed message and
// returns the context to handle it with. The span continues the trace of
// whoever published the message when the message carries a traceparent field,
// and starts a new trace otherwise. The caller ends the span once the message
// is handled.
//
//	ctx, span := stream.StartConsumerSpan(ctx, streamKey, msg)
//	defer span.End()
func StartConsumerSpan(ctx context.Context, streamName string, msg redis.XMessage) (context.Context, trace.Span) {
	propagator := otel.GetTextMapPropagator()
	carrier := propagation.MapCarrier{}
	for _, field := range propagator.Fields() {
		if value := GetStringField(msg, field); value != "" {
			carrier[field] = value
		}
	}

	return otel.Tracer(tracerName).Start(
		propagator.Extract(ctx, carrier),
		"process "+streamName,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String(string(semconv.MessagingSystemKey), "redis"),
			semconv.MessagingOperationTypeProcess,
			semconv.MessagingDestinationName(streamName),
			semconv.MessagingMessageID(msg.ID),
		),
	)
}
