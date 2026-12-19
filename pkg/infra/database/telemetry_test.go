package database

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"dexter/pkg/core/telemetry/telemetrytest"

	"github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// newTestRedisClient connects the production client to an in-process Redis.
func newTestRedisClient(t *testing.T) (*miniredis.Miniredis, *RedisClient) {
	t.Helper()
	mr := miniredis.RunT(t)
	port, err := strconv.Atoi(mr.Port())
	if err != nil {
		t.Fatalf("miniredis port %q: %v", mr.Port(), err)
	}
	client, err := NewRedisClient(&RedisConfig{Host: mr.Host(), Port: port, Protocol: 2, DisableIdentity: true})
	if err != nil {
		t.Fatalf("NewRedisClient() error = %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return mr, client
}

// assertNoSecret fails when any attribute of the span contains secret.
func assertNoSecret(t *testing.T, span tracetest.SpanStub, secret string) {
	t.Helper()
	if strings.Contains(span.Name, secret) {
		t.Errorf("span name %q exports %q", span.Name, secret)
	}
	for _, attr := range span.Attributes {
		if strings.Contains(attr.Value.String(), secret) {
			t.Errorf("span %q attribute %s exports %q: %s", span.Name, attr.Key, secret, attr.Value.String())
		}
	}
}

// A Redis command inside a trace is a client span named after the command.
// Its arguments are keys and values (sessions, tokens), so none of them may
// be on the span; commands outside a trace (the startup ping) leave no span.
func TestNewRedisClient_CommandSpansCarryNoArguments(t *testing.T) {
	spans, _ := telemetrytest.Record(t)
	_, client := newTestRedisClient(t)

	ctx, request := otel.Tracer("database_test").Start(t.Context(), "request")
	if err := client.Set(ctx, "auth:session:hunter2", "hunter2", time.Minute); err != nil {
		t.Fatalf("Set() error = %v", err)
	}
	request.End()

	got := spans.GetSpans()
	if len(got) != 2 || got[0].Name != "set" || got[0].SpanKind != trace.SpanKindClient {
		t.Fatalf("spans = %+v, want the client span \"set\" and its parent only", got)
	}
	if got[0].Parent.SpanID() != request.SpanContext().SpanID() {
		t.Errorf("the command span is not a child of the span it ran in")
	}
	assertNoSecret(t, got[0], "hunter2")
}

// The request path bounds its Redis calls with the context (the rate limiter
// does, with rate_limit.timeout). That only works because the client is built
// with ContextTimeoutEnabled: without it go-redis ignores the deadline and a
// Redis that stopped answering holds the caller for the 30s read timeout.
func TestNewRedisClient_HonorsContextDeadline(t *testing.T) {
	mr, client := newTestRedisClient(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	// From now on the server accepts commands and never answers.
	mr.Server().SetPreHook(func(*server.Peer, string, ...string) bool {
		<-release
		return false
	})

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := client.Get(ctx, "key")

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Get() error = %v, want the context deadline", err)
	}
	if waited := time.Since(start); waited > 5*time.Second {
		t.Errorf("Get() returned after %v, want it cut off by the 50ms deadline", waited)
	}
}

// A statement inside a trace is a client span carrying the statement text and
// never its arguments; statements outside a trace leave no span. The tracer is
// driven directly: it needs no connection, and tests have no PostgreSQL.
func TestNewQueryTracer_StatementSpansCarryNoArguments(t *testing.T) {
	spans, _ := telemetrytest.Record(t)
	tracer := newQueryTracer(&pgx.ConnConfig{Config: pgconn.Config{
		Host: "db.internal", Port: 5432, Database: "dexter", User: "hunter2-user", Password: "hunter2",
	}})
	query := pgx.TraceQueryStartData{
		SQL:  "SELECT id FROM users WHERE wallet_address = $1",
		Args: []any{"hunter2-wallet"},
	}

	// Outside a trace: nothing is recorded.
	tracer.TraceQueryEnd(tracer.TraceQueryStart(t.Context(), nil, query), nil, pgx.TraceQueryEndData{})

	ctx, request := otel.Tracer("database_test").Start(t.Context(), "request")
	tracer.TraceQueryEnd(tracer.TraceQueryStart(ctx, nil, query), nil, pgx.TraceQueryEndData{})
	request.End()

	got := spans.GetSpans()
	if len(got) != 2 || got[0].Name != "SELECT" || got[0].SpanKind != trace.SpanKindClient {
		t.Fatalf("spans = %+v, want the client span \"SELECT\" and its parent only", got)
	}
	attrs := map[string]string{}
	for _, attr := range got[0].Attributes {
		attrs[string(attr.Key)] = attr.Value.String()
	}
	if attrs["db.query.text"] != query.SQL || attrs["server.address"] != "db.internal" || attrs["db.namespace"] != "dexter" {
		t.Errorf("attributes = %v, want the statement text, the host and the database", attrs)
	}
	assertNoSecret(t, got[0], "hunter2")
}
