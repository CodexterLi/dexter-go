package bootstrap

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"dexter/pkg/infra/database/dbtest"

	"github.com/alicebob/miniredis/v2"
	ethcrypto "github.com/ethereum/go-ethereum/crypto"
)

// migrationsDir is the repository's migrations/, seen from this package.
const migrationsDir = "../../../../migrations"

// The settings a test changes to make a configuration unusable.
type appSettings struct {
	siweDomain  string
	passkeyRPID string
	oauthIssuer string
}

// writeConfig writes the configuration file of an application that talks to a
// database of its own and an in-memory Redis, and returns its path. It skips
// the test when no PostgreSQL is available (see dbtest).
//
// The database password is left out of the file and passed in the environment,
// as a deployment does it.
func writeConfig(t *testing.T, settings appSettings) string {
	t.Helper()

	db := dbtest.New(t, migrationsDir).Config().ConnConfig
	sslMode := "disable"
	if db.TLSConfig != nil {
		sslMode = "require"
	}
	t.Setenv("DATABASE_PASSWORD", db.Password)

	redis := miniredis.RunT(t)
	redisPort, err := strconv.Atoi(redis.Port())
	if err != nil {
		t.Fatalf("miniredis port %q: %v", redis.Port(), err)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	content := fmt.Sprintf(`
server:
  host: "127.0.0.1"
  mode: "test"
database:
  host: %q
  port: %d
  user: %q
  dbname: %q
  sslmode: %q
  max_conns: 4
  conn_max_lifetime: 5m
redis:
  host: %q
  port: %d
  protocol: 2
  disable_identity: true
  pool_size: 4
jwt:
  issuer: "dexter-test"
  private_key_file: %q
  access_token_expire: 30m
  refresh_token_expire: 24h
siwe:
  domain: %q
  uri: "https://app.example.com"
  statement: "Sign in to the test app."
  chain_id: 1
  nonce_ttl: 5m
passkey:
  rp_id: %q
  rp_name: "Test App"
  origins: ["https://app.example.com"]
  challenge_ttl: 5m
mcp:
  enabled: true
  oauth:
    enabled: true
    issuer: %q
    login_url: "https://app.example.com/login"
    clients:
      - client_id: "test-agent"
        name: "Test agent"
        redirect_uris: ["http://127.0.0.1/callback"]
log:
  level: "error"
  format: "json"
`, db.Host, db.Port, db.User, db.Database, sslMode, redis.Host(), redisPort,
		filepath.Join(dir, "jwt.dev.pem"), settings.siweDomain, settings.passkeyRPID, settings.oauthIssuer)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

// usable returns settings the application starts with.
func usable() appSettings {
	return appSettings{siweDomain: "app.example.com", passkeyRPID: "app.example.com", oauthIssuer: "http://127.0.0.1:8080"}
}

// client talks to an assembled application the way a browser does, without a
// network: requests go straight into the handler the HTTP server would serve.
type client struct {
	t       *testing.T
	handler http.Handler
	cookies map[string]*http.Cookie
}

// do sends a request with the cookies collected so far, keeps the cookies the
// response sets, and returns the status and the decoded JSON body.
func (c *client) do(method, path string, body any, headers map[string]string) (int, map[string]any, http.Header) {
	c.t.Helper()

	var payload bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			c.t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &payload)
	req.Header.Set("Content-Type", "application/json")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	for _, cookie := range c.cookies {
		req.AddCookie(cookie)
	}

	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)

	for _, cookie := range rec.Result().Cookies() {
		if cookie.MaxAge < 0 {
			delete(c.cookies, cookie.Name)
		} else {
			c.cookies[cookie.Name] = cookie
		}
	}
	decoded := map[string]any{}
	if strings.HasPrefix(strings.TrimSpace(rec.Body.String()), "{") {
		if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
			c.t.Fatalf("decode %s %s response %q: %v", method, path, rec.Body.String(), err)
		}
	}
	return rec.Code, decoded, rec.Header()
}

// signIn takes a new wallet through the sign-in flow and returns its address.
func (c *client) signIn() string {
	c.t.Helper()

	key, err := ethcrypto.GenerateKey()
	if err != nil {
		c.t.Fatalf("generate wallet key: %v", err)
	}
	address := ethcrypto.PubkeyToAddress(key.PublicKey).Hex()

	status, nonce, _ := c.do(http.MethodPost, "/api/v1/auth/wallet/nonce", map[string]string{"wallet_address": address}, nil)
	message, _ := nonce["message"].(string)
	if status != http.StatusOK || message == "" {
		c.t.Fatalf("nonce = %d %v, want a message to sign", status, nonce)
	}

	// Sign the way a wallet's personal_sign does (EIP-191).
	digest := ethcrypto.Keccak256(fmt.Appendf(nil, "\x19Ethereum Signed Message:\n%d%s", len(message), message))
	signature, err := ethcrypto.Sign(digest, key)
	if err != nil {
		c.t.Fatalf("sign message: %v", err)
	}
	signature[64] += 27

	status, body, _ := c.do(http.MethodPost, "/api/v1/auth/wallet/login", map[string]string{
		"wallet_address": address, "signature": "0x" + hex.EncodeToString(signature), "message": message,
	}, nil)
	if status != http.StatusOK {
		c.t.Fatalf("login = %d %v, want 200", status, body)
	}
	return address
}

// TestInitializeApp_ServesASignedInUser assembles the application exactly as
// cmd/server does and takes a user through it: every component the assembly
// builds by hand is reached by a real request, against a real PostgreSQL.
//
// The compiler checks that each component gets its dependencies; this checks
// that the result starts and works, and that it shuts down cleanly.
func TestInitializeApp_ServesASignedInUser(t *testing.T) {
	app, err := InitializeApp(writeConfig(t, usable()))
	if err != nil {
		t.Fatalf("InitializeApp() error = %v", err)
	}
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			_ = app.Shutdown()
		}
	})
	browser := &client{t: t, handler: app.server.Handler, cookies: map[string]*http.Cookie{}}
	anonymous := &client{t: t, handler: app.server.Handler, cookies: map[string]*http.Cookie{}}

	// 1. The health check reaches both stores.
	status, health, _ := anonymous.do(http.MethodGet, "/health", nil, nil)
	checks, _ := health["checks"].(map[string]any)
	if status != http.StatusOK || checks["db"] != true || checks["redis"] != true {
		t.Fatalf("health = %d %v, want 200 with both probes passing", status, health)
	}

	// 2. Protected routes are behind the authentication middleware.
	if status, _, _ := anonymous.do(http.MethodGet, "/api/v1/auth/me", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("GET /auth/me without a session = %d, want 401", status)
	}

	// 3. Signing in: wallet use case, challenge store, session service, user
	// repository, cookies.
	address := browser.signIn()
	status, me, _ := browser.do(http.MethodGet, "/api/v1/auth/me", nil, nil)
	if status != http.StatusOK || me["wallet_address"] != strings.ToLower(address) {
		t.Fatalf("GET /auth/me = %d %v, want the signed-in wallet %s", status, me, strings.ToLower(address))
	}
	if status, body, _ := browser.do(http.MethodPost, "/api/v1/auth/refresh", map[string]string{}, nil); status != http.StatusOK {
		t.Fatalf("refresh = %d %v, want 200", status, body)
	}

	// 4. A domain of its own end to end: API keys, and the MCP endpoint they open.
	status, key, _ := browser.do(http.MethodPost, "/api/v1/api-keys", map[string]string{"name": "ci"}, nil)
	apiKey, _ := key["key"].(string)
	apiSecret, _ := key["secret"].(string)
	if status != http.StatusCreated || apiKey == "" || apiSecret == "" {
		t.Fatalf("create API key = %d %v, want 201 with a key and its secret", status, key)
	}
	initialize := map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
			"clientInfo": map[string]string{"name": "test", "version": "0"},
		},
	}
	accept := map[string]string{"Accept": "application/json, text/event-stream"}
	withKey := map[string]string{"Accept": accept["Accept"], "X-Api-Key": apiKey, "X-Api-Secret": apiSecret}
	if status, body, _ := anonymous.do(http.MethodPost, "/mcp", initialize, withKey); status != http.StatusOK {
		t.Fatalf("MCP with an API key = %d %v, want 200", status, body)
	}
	status, _, headers := anonymous.do(http.MethodPost, "/mcp", initialize, accept)
	if status != http.StatusUnauthorized || !strings.Contains(headers.Get("WWW-Authenticate"), "resource_metadata") {
		t.Fatalf("MCP without credentials = %d, WWW-Authenticate %q, want 401 pointing at the authorization server",
			status, headers.Get("WWW-Authenticate"))
	}

	// 5. Passkeys: use case and repository.
	if status, body, _ := browser.do(http.MethodPost, "/api/v1/passkeys/registration/options", map[string]string{}, nil); status != http.StatusOK {
		t.Fatalf("passkey registration options = %d %v, want 200", status, body)
	}

	// 6. Logging out everywhere ends the session.
	if status, body, _ := browser.do(http.MethodPost, "/api/v1/auth/logout-all", map[string]string{}, nil); status != http.StatusOK {
		t.Fatalf("logout-all = %d %v, want 200", status, body)
	}
	if status, _, _ := browser.do(http.MethodGet, "/api/v1/auth/me", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("GET /auth/me after logout-all = %d, want 401", status)
	}

	// 7. Shutdown releases everything without an error.
	stopped = true
	if err := app.Shutdown(); err != nil {
		t.Fatalf("Shutdown() error = %v", err)
	}
}

// TestInitializeApp_RefusesAnUnusableConfiguration keeps configuration
// mistakes at startup: the application does not come up half-working and fail
// on the first sign-in.
func TestInitializeApp_RefusesAnUnusableConfiguration(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*appSettings)
		wantErr string
	}{
		{"no sign-in message domain", func(s *appSettings) { s.siweDomain = "" }, "siwe"},
		{"a passkey relying party with a scheme", func(s *appSettings) { s.passkeyRPID = "https://app.example.com" }, "passkey"},
		{"an OAuth issuer with a path", func(s *appSettings) { s.oauthIssuer = "http://127.0.0.1:8080/api" }, "mcp.oauth"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			settings := usable()
			tt.mutate(&settings)

			app, err := InitializeApp(writeConfig(t, settings))

			if err == nil {
				_ = app.Shutdown()
				t.Fatalf("InitializeApp() started with %s", tt.name)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("InitializeApp() error = %v, want one naming %s", err, tt.wantErr)
			}
		})
	}
}
