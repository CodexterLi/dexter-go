package grpcutil

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dexter/pkg/core/telemetry/telemetrytest"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

const testToken = "0123456789abcdef0123456789abcdef"

// probe is a health service that records what each call arrived with.
type probe struct {
	healthpb.UnimplementedHealthServer
	traceID string
	panics  bool
}

func (p *probe) Check(ctx context.Context, _ *healthpb.HealthCheckRequest) (*healthpb.HealthCheckResponse, error) {
	if p.panics {
		panic("handler blew up")
	}
	p.traceID = trace.SpanContextFromContext(ctx).TraceID().String()
	return &healthpb.HealthCheckResponse{Status: healthpb.HealthCheckResponse_SERVING}, nil
}

func (p *probe) Watch(_ *healthpb.HealthCheckRequest, stream grpc.ServerStreamingServer[healthpb.HealthCheckResponse]) error {
	p.traceID = trace.SpanContextFromContext(stream.Context()).TraceID().String()
	return stream.Send(&healthpb.HealthCheckResponse{Status: healthpb.HealthCheckResponse_SERVING})
}

// connect starts a server with serverCfg on an in-memory listener and returns
// a client built from clientCfg.
func connect(t *testing.T, service *probe, serverCfg ServerConfig, clientCfg ClientConfig) healthpb.HealthClient {
	t.Helper()

	serverOpts, err := ServerOptions(serverCfg)
	if err != nil {
		t.Fatalf("ServerOptions() error = %v", err)
	}
	server := grpc.NewServer(serverOpts...)
	healthpb.RegisterHealthServer(server, service)
	listener := bufconn.Listen(1 << 16)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	dialOpts, err := DialOptions(clientCfg)
	if err != nil {
		t.Fatalf("DialOptions() error = %v", err)
	}
	dialOpts = append(dialOpts, grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return listener.DialContext(ctx)
	}))
	conn, err := grpc.NewClient("passthrough:///bufnet", dialOpts...)
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return healthpb.NewHealthClient(conn)
}

func check(t *testing.T, client healthpb.HealthClient, ctx context.Context) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := client.Check(ctx, &healthpb.HealthCheckRequest{})
	return err
}

func TestAuthentication(t *testing.T) {
	tests := []struct {
		name        string
		serverToken string
		clientToken string
		wantCode    codes.Code
	}{
		{name: "matching token", serverToken: testToken, clientToken: testToken, wantCode: codes.OK},
		{name: "no token sent", serverToken: testToken, wantCode: codes.Unauthenticated},
		{name: "wrong token", serverToken: testToken, clientToken: strings.Repeat("x", 32), wantCode: codes.Unauthenticated},
		{name: "prefix of the token", serverToken: testToken, clientToken: testToken[:16], wantCode: codes.Unauthenticated},
		{name: "server without a token accepts anyone", wantCode: codes.OK},
		{name: "server without a token ignores a sent one", clientToken: testToken, wantCode: codes.OK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := connect(t, &probe{}, ServerConfig{AuthToken: tt.serverToken}, ClientConfig{AuthToken: tt.clientToken})

			err := check(t, client, t.Context())

			if got := status.Code(err); got != tt.wantCode {
				t.Fatalf("Check() code = %v (%v), want %v", got, err, tt.wantCode)
			}
		})
	}
}

// A token without the Bearer scheme is not a token: the server must not accept
// whatever happens to be in the authorization metadata.
func TestAuthentication_RequiresTheBearerScheme(t *testing.T) {
	client := connect(t, &probe{}, ServerConfig{AuthToken: testToken}, ClientConfig{})
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", testToken)

	if got := status.Code(check(t, client, ctx)); got != codes.Unauthenticated {
		t.Fatalf("Check() code = %v, want %v", got, codes.Unauthenticated)
	}
}

// Streaming calls go through their own interceptor chain; an unauthenticated
// one must not slip past the unary checks.
func TestAuthentication_CoversStreams(t *testing.T) {
	watch := func(t *testing.T, clientToken string) error {
		t.Helper()
		client := connect(t, &probe{}, ServerConfig{AuthToken: testToken}, ClientConfig{AuthToken: clientToken})
		stream, err := client.Watch(t.Context(), &healthpb.HealthCheckRequest{})
		if err != nil {
			return err
		}
		_, err = stream.Recv()
		return err
	}

	if err := watch(t, testToken); err != nil {
		t.Fatalf("Watch() with the token error = %v", err)
	}
	if got := status.Code(watch(t, "")); got != codes.Unauthenticated {
		t.Fatalf("Watch() without the token code = %v, want %v", got, codes.Unauthenticated)
	}
}

func TestTracePropagation(t *testing.T) {
	// inTrace returns a context inside a trace of the caller's, and that trace's ID.
	inTrace := func(t *testing.T) (context.Context, string) {
		t.Helper()
		ctx, span := otel.Tracer("grpcutil_test").Start(t.Context(), "caller")
		t.Cleanup(func() { span.End() })
		return ctx, span.SpanContext().TraceID().String()
	}

	t.Run("the call continues the caller's trace", func(t *testing.T) {
		spans, _ := telemetrytest.Record(t)
		service := &probe{}
		client := connect(t, service, ServerConfig{AuthToken: testToken}, ClientConfig{AuthToken: testToken})
		ctx, traceID := inTrace(t)

		if err := check(t, client, ctx); err != nil {
			t.Fatalf("Check() error = %v", err)
		}

		if service.traceID != traceID {
			t.Errorf("handler trace ID = %q, want the caller's %q", service.traceID, traceID)
		}
		// One span on each side of the call, and neither carries the service token.
		kinds := map[trace.SpanKind]int{}
		for _, span := range spans.GetSpans() {
			kinds[span.SpanKind]++
			for _, attribute := range span.Attributes {
				if strings.Contains(attribute.Value.String(), testToken) {
					t.Errorf("span %q records the service token in %s", span.Name, attribute.Key)
				}
			}
		}
		if kinds[trace.SpanKindClient] != 1 || kinds[trace.SpanKindServer] != 1 {
			t.Errorf("spans by kind = %v, want one client and one server span", kinds)
		}
	})

	t.Run("a caller outside any trace starts one", func(t *testing.T) {
		telemetrytest.Record(t)
		service := &probe{}
		client := connect(t, service, ServerConfig{}, ClientConfig{})

		if err := check(t, client, t.Context()); err != nil {
			t.Fatalf("Check() error = %v", err)
		}

		if len(service.traceID) != 32 || service.traceID == strings.Repeat("0", 32) {
			t.Errorf("handler trace ID = %q, want a new 32-character trace ID", service.traceID)
		}
	})

	t.Run("streams carry the trace too", func(t *testing.T) {
		telemetrytest.Record(t)
		service := &probe{}
		client := connect(t, service, ServerConfig{}, ClientConfig{})
		ctx, traceID := inTrace(t)

		stream, err := client.Watch(ctx, &healthpb.HealthCheckRequest{})
		if err != nil {
			t.Fatalf("Watch() error = %v", err)
		}
		if _, err := stream.Recv(); err != nil {
			t.Fatalf("Recv() error = %v", err)
		}

		if service.traceID != traceID {
			t.Errorf("handler trace ID = %q, want the caller's %q", service.traceID, traceID)
		}
	})
}

// TestPanicRecovery is a regression guard: grpc-go does not recover handler
// panics, so one bad request would end the whole process.
func TestPanicRecovery(t *testing.T) {
	service := &probe{panics: true}
	client := connect(t, service, ServerConfig{}, ClientConfig{})

	err := check(t, client, t.Context())
	if got := status.Code(err); got != codes.Internal {
		t.Fatalf("Check() code = %v (%v), want %v", got, err, codes.Internal)
	}
	if strings.Contains(err.Error(), "blew up") {
		t.Errorf("the panic value leaked to the caller: %v", err)
	}

	// The server is still there for the next call.
	service.panics = false
	if err := check(t, client, t.Context()); err != nil {
		t.Fatalf("Check() after a panic error = %v", err)
	}
}

func TestValidateAuthToken(t *testing.T) {
	tests := []struct {
		token   string
		wantErr bool
	}{
		{token: testToken},
		{token: strings.Repeat("a", 64)},
		{token: "", wantErr: true},
		{token: "change-me", wantErr: true},
		{token: testToken[:31], wantErr: true},
	}
	for _, tt := range tests {
		if err := ValidateAuthToken(tt.token); (err != nil) != tt.wantErr {
			t.Errorf("ValidateAuthToken(%d chars) error = %v, wantErr %v", len(tt.token), err, tt.wantErr)
		}
	}
}

// ---- TLS ----

// testCA issues certificates for the TLS tests.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	file string
}

func newTestCA(t *testing.T, dir, name string) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create CA certificate: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse CA certificate: %v", err)
	}
	file := filepath.Join(dir, name+".pem")
	writePEM(t, file, "CERTIFICATE", der)
	return &testCA{cert: cert, key: key, file: file}
}

// issue writes a certificate and key signed by the CA and returns their paths.
func (ca *testCA) issue(t *testing.T, dir, name string, usage x509.ExtKeyUsage) (certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: name},
		DNSNames:     []string{name},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{usage},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	certFile, keyFile = filepath.Join(dir, name+".crt"), filepath.Join(dir, name+".key")
	writePEM(t, certFile, "CERTIFICATE", der)
	writePEM(t, keyFile, "PRIVATE KEY", keyDER)
	return certFile, keyFile
}

func writePEM(t *testing.T, path, blockType string, der []byte) {
	t.Helper()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestTLS(t *testing.T) {
	dir := t.TempDir()
	ca, otherCA := newTestCA(t, dir, "ca"), newTestCA(t, dir, "other-ca")
	serverCert, serverKey := ca.issue(t, dir, "api", x509.ExtKeyUsageServerAuth)
	clientCert, clientKey := ca.issue(t, dir, "worker", x509.ExtKeyUsageClientAuth)
	strangerCert, strangerKey := otherCA.issue(t, dir, "stranger", x509.ExtKeyUsageClientAuth)

	serverTLS := TLSConfig{Enabled: true, CertFile: serverCert, KeyFile: serverKey}
	mutualTLS := TLSConfig{Enabled: true, CertFile: serverCert, KeyFile: serverKey, CAFile: ca.file}
	trusting := TLSConfig{Enabled: true, CAFile: ca.file, ServerName: "api"}

	withClientCert := func(base TLSConfig, cert, key string) TLSConfig {
		base.CertFile, base.KeyFile = cert, key
		return base
	}

	tests := []struct {
		name   string
		server TLSConfig
		client TLSConfig
		wantOK bool
	}{
		{name: "client trusting the CA", server: serverTLS, client: trusting, wantOK: true},
		{name: "plain client against a TLS server", server: serverTLS, client: TLSConfig{}},
		{name: "client trusting another CA", server: serverTLS, client: TLSConfig{Enabled: true, CAFile: otherCA.file, ServerName: "api"}},
		{name: "client expecting another server name", server: serverTLS, client: TLSConfig{Enabled: true, CAFile: ca.file, ServerName: "db"}},
		{name: "mutual TLS with a client certificate", server: mutualTLS, client: withClientCert(trusting, clientCert, clientKey), wantOK: true},
		{name: "mutual TLS without a client certificate", server: mutualTLS, client: trusting},
		{name: "mutual TLS with a certificate of another CA", server: mutualTLS, client: withClientCert(trusting, strangerCert, strangerKey)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := connect(t, &probe{}, ServerConfig{TLS: tt.server}, ClientConfig{TLS: tt.client})

			err := check(t, client, t.Context())

			if tt.wantOK && err != nil {
				t.Fatalf("Check() error = %v", err)
			}
			if !tt.wantOK && status.Code(err) != codes.Unavailable {
				t.Fatalf("Check() code = %v (%v), want the handshake to fail (%v)", status.Code(err), err, codes.Unavailable)
			}
		})
	}
}

func TestTLS_ConfigErrors(t *testing.T) {
	dir := t.TempDir()
	ca := newTestCA(t, dir, "ca")
	cert, key := ca.issue(t, dir, "api", x509.ExtKeyUsageServerAuth)
	empty := filepath.Join(dir, "empty.pem")
	if err := os.WriteFile(empty, []byte("not a certificate"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	servers := map[string]TLSConfig{
		"no certificate":       {Enabled: true},
		"missing key file":     {Enabled: true, CertFile: cert, KeyFile: filepath.Join(dir, "absent.key")},
		"CA file without cert": {Enabled: true, CertFile: cert, KeyFile: key, CAFile: empty},
	}
	for name, cfg := range servers {
		if _, err := ServerOptions(ServerConfig{TLS: cfg}); err == nil {
			t.Errorf("ServerOptions(%s) returned no error", name)
		}
	}

	clients := map[string]TLSConfig{
		"certificate without key": {Enabled: true, CertFile: cert},
		"missing CA file":         {Enabled: true, CAFile: filepath.Join(dir, "absent.pem")},
	}
	for name, cfg := range clients {
		if _, err := DialOptions(ClientConfig{TLS: cfg}); err == nil {
			t.Errorf("DialOptions(%s) returned no error", name)
		}
	}
}
