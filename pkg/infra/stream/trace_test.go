package stream

import (
	"testing"

	"dexter/pkg/core/telemetry/telemetrytest"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

// A message carries the trace of whoever published it, and handling it
// continues that trace: the flow can be followed across the stream.
func TestStream_ConsumerContinuesThePublishersTrace(t *testing.T) {
	spans, _ := telemetrytest.Record(t)
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr(), Protocol: 2, DisableIdentity: true})
	t.Cleanup(func() { _ = rdb.Close() })
	client := NewClient(rdb)

	// Publish from inside a span, with fields of the caller's own.
	ctx, publishing := otel.Tracer("stream_test").Start(t.Context(), "publish")
	values := map[string]any{"type": "greeting"}
	if _, err := client.Publish(ctx, "events", values); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
	publishing.End()
	if len(values) != 1 {
		t.Errorf("Publish() added fields to the caller's map: %v", values)
	}

	messages, err := rdb.XRange(t.Context(), "events", "-", "+").Result()
	if err != nil || len(messages) != 1 {
		t.Fatalf("XRange() = %v, %v; want the one message", messages, err)
	}
	msg := messages[0]
	sc := publishing.SpanContext()
	if want := "00-" + sc.TraceID().String() + "-" + sc.SpanID().String() + "-01"; msg.Values["traceparent"] != want {
		t.Fatalf("message traceparent = %v, want %s", msg.Values["traceparent"], want)
	}

	// The consumer has no span of its own; the message brings the trace.
	_, handling := StartConsumerSpan(t.Context(), "events", msg)
	handling.End()

	process := spans.GetSpans()[1]
	if process.Name != "process events" || process.SpanKind != trace.SpanKindConsumer {
		t.Errorf("span = %q (%v), want the consumer span %q", process.Name, process.SpanKind, "process events")
	}
	if process.SpanContext.TraceID() != sc.TraceID() || process.Parent.SpanID() != sc.SpanID() {
		t.Errorf("consumer span is in trace %s below %s, want trace %s below the publishing span %s",
			process.SpanContext.TraceID(), process.Parent.SpanID(), sc.TraceID(), sc.SpanID())
	}
}

func TestStream_WithoutATrace(t *testing.T) {
	spans, _ := telemetrytest.Record(t)
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr(), Protocol: 2, DisableIdentity: true})
	t.Cleanup(func() { _ = rdb.Close() })

	// Published outside any span: the message carries no trace fields.
	if _, err := NewClient(rdb).Publish(t.Context(), "events", map[string]any{"type": "greeting"}); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
	messages, err := rdb.XRange(t.Context(), "events", "-", "+").Result()
	if err != nil || len(messages) != 1 {
		t.Fatalf("XRange() = %v, %v; want the one message", messages, err)
	}
	if _, ok := messages[0].Values["traceparent"]; ok {
		t.Errorf("message published outside a trace carries traceparent: %v", messages[0].Values)
	}

	// Handling it then starts a trace of its own.
	_, handling := StartConsumerSpan(t.Context(), "events", messages[0])
	handling.End()

	got := spans.GetSpans()
	if len(got) != 1 || got[0].Parent.IsValid() {
		t.Errorf("spans = %+v, want one root span for the handled message", got)
	}
}
