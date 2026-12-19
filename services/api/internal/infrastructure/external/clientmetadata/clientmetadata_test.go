package clientmetadata

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dexter/services/api/internal/domain/oauth"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

const testIssuer = "https://api.example.com"

func TestIsPublic(t *testing.T) {
	public := []string{"8.8.8.8", "1.1.1.1", "93.184.216.34", "2606:4700:4700::1111", "2a00:1450:4001:81b::200e"}
	internal := []string{
		"127.0.0.1", "127.8.8.8", "::1", // this machine
		"10.0.0.1", "172.16.0.1", "172.31.255.255", "192.168.1.1", "fd00::1", // private networks
		"169.254.169.254", "fe80::1", // link-local, the cloud metadata service included
		"100.64.0.1",               // carrier-grade NAT
		"0.0.0.0", "0.1.2.3", "::", // unspecified
		"224.0.0.1", "ff02::1", // multicast
		"255.255.255.255", "240.0.0.1",
		"192.0.2.1", "198.51.100.1", "203.0.113.1", "2001:db8::1", "198.18.0.1", // documentation and benchmarking
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", // IPv4 written as IPv6
		"64:ff9b::7f00:1", "2002:7f00:1::1", // IPv4 embedded in NAT64 and 6to4
		"2001::1",
	}

	for _, address := range public {
		if !isPublic(netip.MustParseAddr(address)) {
			t.Errorf("isPublic(%s) = false, want true", address)
		}
	}
	for _, address := range internal {
		if isPublic(netip.MustParseAddr(address)) {
			t.Errorf("isPublic(%s) = true, want false", address)
		}
	}
	if isPublic(netip.Addr{}) {
		t.Errorf("isPublic(zero address) = true, want false")
	}
}

func TestRefuseNonPublic(t *testing.T) {
	for address, wantErr := range map[string]bool{
		"8.8.8.8:443":           false,
		"127.0.0.1:443":         true,
		"[::1]:443":             true,
		"169.254.169.254:80":    true,
		"[::ffff:10.0.0.1]:443": true,
		"not-an-address":        true,
	} {
		if err := refuseNonPublic("tcp", address, nil); (err != nil) != wantErr {
			t.Errorf("refuseNonPublic(%q) error = %v, wantErr %v", address, err, wantErr)
		}
	}
}

// documentServer serves one metadata document over TLS and counts the fetches.
type documentServer struct {
	*httptest.Server
	fetches atomic.Int32
	// respond writes the response; by default a valid document of this server's client ID.
	respond func(w http.ResponseWriter, r *http.Request)
}

func newDocumentServer(t *testing.T) *documentServer {
	t.Helper()
	server := &documentServer{}
	server.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.fetches.Add(1)
		if server.respond != nil {
			server.respond(w, r)
			return
		}
		write(w, server.document(""))
	}))
	t.Cleanup(server.Close)
	return server
}

func (s *documentServer) clientID() string {
	return s.URL + "/oauth/client.json"
}

// document returns a valid document of this server's client, with extra
// properties spliced in.
func (s *documentServer) document(extra string) string {
	return fmt.Sprintf(`{"client_id": %q, "client_name": "Example agent",
		"redirect_uris": ["http://127.0.0.1/callback", "https://agent.example.com/cb"]%s}`, s.clientID(), extra)
}

// newTestResolver returns a resolver that fetches through the test server's
// own HTTP client, which trusts its certificate and may reach this machine.
func newTestResolver(t *testing.T, server *documentServer, registered ...oauth.Client) (*Resolver, *miniredis.Miniredis) {
	t.Helper()
	store := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: store.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	var fetcher *Fetcher
	if server != nil {
		fetcher = newFetcher(server.Client())
	}
	resolver, err := NewResolver(registered, fetcher, client, testIssuer)
	if err != nil {
		t.Fatalf("NewResolver() error = %v", err)
	}
	return resolver, store
}

// write and writef send a response body; a failed write shows up as a failed fetch.
func write(w http.ResponseWriter, body string) {
	_, _ = w.Write([]byte(body))
}

func writef(w http.ResponseWriter, format string, args ...any) {
	write(w, fmt.Sprintf(format, args...))
}

func wantInvalidClient(t *testing.T, err error) {
	t.Helper()
	refusal, ok := errors.AsType[*oauth.Error](err)
	if !ok || refusal.Code != oauth.CodeInvalidClient {
		t.Fatalf("error = %v, want invalid_client", err)
	}
}

func TestResolver_RegisteredClient(t *testing.T) {
	registered := oauth.Client{ID: "my-agent", Name: "My agent", RedirectURIs: []string{"http://127.0.0.1/callback"}}
	resolver, _ := newTestResolver(t, nil, registered)

	client, err := resolver.Resolve(t.Context(), "my-agent")
	if err != nil || client.Name != "My agent" {
		t.Fatalf("Resolve() = %+v, %v, want the registered client", client, err)
	}

	// Without metadata documents, nobody else exists.
	for _, id := range []string{"unknown", "https://agent.example.com/client.json", ""} {
		_, err := resolver.Resolve(t.Context(), id)
		wantInvalidClient(t, err)
	}
}

// A client the configuration lists by its metadata document URL is used as
// configured: nothing is fetched, and only the redirect URIs written here count.
func TestResolver_RegisteredClientMayBeNamedByItsDocumentURL(t *testing.T) {
	server := newDocumentServer(t)
	pinned := oauth.Client{ID: server.clientID(), Name: "Pinned agent", RedirectURIs: []string{"http://127.0.0.1/pinned"}}
	resolver, _ := newTestResolver(t, server, pinned)

	client, err := resolver.Resolve(t.Context(), server.clientID())
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if !client.Registered || client.Name != "Pinned agent" || len(client.RedirectURIs) != 1 {
		t.Errorf("client = %+v, want the configured one", client)
	}
	if server.fetches.Load() != 0 {
		t.Errorf("fetches = %d, want none for a configured client", server.fetches.Load())
	}
}

func TestNewResolver_RejectsBadConfiguration(t *testing.T) {
	good := oauth.Client{ID: "my-agent", Name: "My agent", RedirectURIs: []string{"http://127.0.0.1/callback"}}
	for name, clients := range map[string][]oauth.Client{
		"listed twice":             {good, good},
		"no name":                  {{ID: "my-agent", RedirectURIs: good.RedirectURIs}},
		"redirect over plain http": {{ID: "my-agent", Name: "My agent", RedirectURIs: []string{"http://agent.example.com/cb"}}},
	} {
		if _, err := NewResolver(clients, nil, nil, testIssuer); err == nil {
			t.Errorf("NewResolver() with a client %s = nil error", name)
		}
	}
}

func TestResolver_MetadataDocument(t *testing.T) {
	server := newDocumentServer(t)
	resolver, _ := newTestResolver(t, server)

	client, err := resolver.Resolve(t.Context(), server.clientID())
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if client.ID != server.clientID() || client.Name != "Example agent" || len(client.RedirectURIs) != 2 || client.Registered {
		t.Errorf("client = %+v, want what the document says", client)
	}
}

func TestResolver_MetadataDocument_SendsNothingButTheRequest(t *testing.T) {
	server := newDocumentServer(t)
	var got *http.Request
	server.respond = func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(r.Context())
		write(w, server.document(""))
	}
	resolver, _ := newTestResolver(t, server)

	if _, err := resolver.Resolve(t.Context(), server.clientID()); err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got.Method != http.MethodGet || got.Header.Get("Accept") != "application/json" {
		t.Errorf("fetch = %s with Accept %q, want GET application/json", got.Method, got.Header.Get("Accept"))
	}
	for _, header := range []string{"Cookie", "Authorization"} {
		if got.Header.Get(header) != "" {
			t.Errorf("fetch carries a %s header", header)
		}
	}
}

func TestResolver_MetadataDocument_Rejected(t *testing.T) {
	tests := []struct {
		name    string
		respond func(server *documentServer) func(http.ResponseWriter, *http.Request)
	}{
		{"client_id of another URL", body(func(s *documentServer) string {
			return strings.Replace(s.document(""), "/oauth/client.json", "/oauth/other.json", 1)
		})},
		{"no client_id", body(func(*documentServer) string {
			return `{"client_name": "Example agent", "redirect_uris": ["http://127.0.0.1/callback"]}`
		})},
		{"no name", body(func(s *documentServer) string {
			return fmt.Sprintf(`{"client_id": %q, "redirect_uris": ["http://127.0.0.1/callback"]}`, s.clientID())
		})},
		{"no redirect URIs", body(func(s *documentServer) string {
			return fmt.Sprintf(`{"client_id": %q, "client_name": "Example agent"}`, s.clientID())
		})},
		{"only unusable redirect URIs", body(func(s *documentServer) string {
			return fmt.Sprintf(`{"client_id": %q, "client_name": "Example agent", "redirect_uris": ["http://evil.example.net/cb", "javascript:alert(1)"]}`, s.clientID())
		})},
		{"a client secret", body(func(s *documentServer) string { return s.document(`, "client_secret": "s3cret"`) })},
		{"a confidential client", body(func(s *documentServer) string {
			return s.document(`, "token_endpoint_auth_method": "client_secret_basic"`)
		})},
		{"auth methods without none", body(func(s *documentServer) string {
			return s.document(`, "token_endpoint_auth_methods_supported": ["private_key_jwt"]`)
		})},
		{"grant types without the code flow", body(func(s *documentServer) string {
			return s.document(`, "grant_types": ["client_credentials"]`)
		})},
		{"response types without code", body(func(s *documentServer) string { return s.document(`, "response_types": ["token"]`) })},
		{"not JSON", body(func(*documentServer) string { return "<html>hello</html>" })},
		{"a JSON array", body(func(*documentServer) string { return `["client_id"]` })},
		{"larger than the limit", body(func(s *documentServer) string {
			return s.document(`, "padding": "` + strings.Repeat("x", maxDocumentBytes) + `"`)
		})},
		{"not found", status(http.StatusNotFound)},
		{"a redirect", func(s *documentServer) func(http.ResponseWriter, *http.Request) {
			return func(w http.ResponseWriter, r *http.Request) {
				// Even to a URL that would serve a valid document.
				if r.URL.Path == "/moved.json" {
					write(w, s.document(""))
					return
				}
				http.Redirect(w, r, "/moved.json", http.StatusFound)
			}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newDocumentServer(t)
			server.respond = tt.respond(server)
			resolver, store := newTestResolver(t, server)

			_, err := resolver.Resolve(t.Context(), server.clientID())

			wantInvalidClient(t, err)
			if len(store.Keys()) != 0 {
				t.Errorf("a rejected document was cached")
			}
			if tt.name == "a redirect" && server.fetches.Load() != 1 {
				t.Errorf("fetches = %d, want 1: the redirect must not be followed", server.fetches.Load())
			}
		})
	}
}

func body(document func(*documentServer) string) func(*documentServer) func(http.ResponseWriter, *http.Request) {
	return func(s *documentServer) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) { write(w, document(s)) }
	}
}

func status(code int) func(*documentServer) func(http.ResponseWriter, *http.Request) {
	return func(*documentServer) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
	}
}

func TestResolver_MetadataDocument_AcceptedVariants(t *testing.T) {
	for name, extra := range map[string]string{
		"says it is public":            `, "token_endpoint_auth_method": "none"`,
		"lists none among its methods": `, "token_endpoint_auth_methods_supported": ["private_key_jwt", "none"]`,
		"lists its grant types":        `, "grant_types": ["authorization_code", "refresh_token"], "response_types": ["code"]`,
		"unknown properties":           `, "logo_uri": "https://agent.example.com/logo.png", "something_new": {"a": 1}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := newDocumentServer(t)
			server.respond = func(w http.ResponseWriter, _ *http.Request) { write(w, server.document(extra)) }
			resolver, _ := newTestResolver(t, server)

			if _, err := resolver.Resolve(t.Context(), server.clientID()); err != nil {
				t.Errorf("Resolve() error = %v, want the client", err)
			}
		})
	}
}

func TestResolver_MetadataDocument_DropsRedirectURIsItWouldNeverUse(t *testing.T) {
	server := newDocumentServer(t)
	server.respond = func(w http.ResponseWriter, _ *http.Request) {
		writef(w, `{"client_id": %q, "client_name": "Example agent",
			"redirect_uris": ["cursor://callback", "http://127.0.0.1/callback", "http://agent.example.com/cb"]}`, server.clientID())
	}
	resolver, _ := newTestResolver(t, server)

	client, err := resolver.Resolve(t.Context(), server.clientID())
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if len(client.RedirectURIs) != 1 || client.RedirectURIs[0] != "http://127.0.0.1/callback" {
		t.Errorf("redirect URIs = %v, want only the loopback one", client.RedirectURIs)
	}
}

func TestResolver_MetadataDocument_NameIsMadePresentable(t *testing.T) {
	server := newDocumentServer(t)
	server.respond = func(w http.ResponseWriter, _ *http.Request) {
		writef(w, `{"client_id": %q, "client_name": "  Line one\nLine two %s  ", "redirect_uris": ["http://127.0.0.1/callback"]}`,
			server.clientID(), strings.Repeat("x", 200))
	}
	resolver, _ := newTestResolver(t, server)

	client, err := resolver.Resolve(t.Context(), server.clientID())
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if strings.ContainsAny(client.Name, "\n\r") || len([]rune(client.Name)) > maxNameLength+1 || !strings.HasPrefix(client.Name, "Line one Line two") {
		t.Errorf("name = %q, want one bounded line", client.Name)
	}
}

func TestResolver_MetadataDocument_Unavailable(t *testing.T) {
	for name, code := range map[string]int{"server error": http.StatusBadGateway, "rate limited": http.StatusTooManyRequests} {
		t.Run(name, func(t *testing.T) {
			server := newDocumentServer(t)
			server.respond = status(code)(server)
			resolver, store := newTestResolver(t, server)

			_, err := resolver.Resolve(t.Context(), server.clientID())

			// Not the client's fault, and maybe gone in a minute: not invalid_client.
			if !errors.Is(err, oauth.ErrClientUnavailable) {
				t.Fatalf("Resolve() error = %v, want %v", err, oauth.ErrClientUnavailable)
			}
			if len(store.Keys()) != 0 {
				t.Errorf("a failure was cached")
			}
		})
	}

	t.Run("unreachable", func(t *testing.T) {
		server := newDocumentServer(t)
		resolver, _ := newTestResolver(t, server)
		clientID := server.clientID()
		server.Close()

		if _, err := resolver.Resolve(t.Context(), clientID); !errors.Is(err, oauth.ErrClientUnavailable) {
			t.Fatalf("Resolve() error = %v, want %v", err, oauth.ErrClientUnavailable)
		}
	})
}

func TestResolver_MetadataDocument_IsCached(t *testing.T) {
	tests := []struct {
		name         string
		cacheControl string
		want         time.Duration
	}{
		{"no header", "", oauth.CacheTTLClientDocumentDefault},
		{"within the bounds", "public, max-age=7200", 2 * time.Hour},
		{"shorter than the minimum", "max-age=1", oauth.CacheTTLClientDocumentMin},
		{"longer than the maximum", "max-age=31536000", oauth.CacheTTLClientDocumentMax},
		{"caching forbidden", "no-store", oauth.CacheTTLClientDocumentMin},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newDocumentServer(t)
			server.respond = func(w http.ResponseWriter, _ *http.Request) {
				if tt.cacheControl != "" {
					w.Header().Set("Cache-Control", tt.cacheControl)
				}
				write(w, server.document(""))
			}
			resolver, store := newTestResolver(t, server)

			for range 3 {
				if _, err := resolver.Resolve(t.Context(), server.clientID()); err != nil {
					t.Fatalf("Resolve() error = %v", err)
				}
			}
			if server.fetches.Load() != 1 {
				t.Errorf("fetches = %d, want 1", server.fetches.Load())
			}
			if ttl := store.TTL(cacheKey(server.clientID())); ttl != tt.want {
				t.Errorf("cache TTL = %v, want %v", ttl, tt.want)
			}

			// Once it expires the document is fetched again.
			store.FastForward(tt.want + time.Second)
			if _, err := resolver.Resolve(t.Context(), server.clientID()); err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			if server.fetches.Load() != 2 {
				t.Errorf("fetches after expiry = %d, want 2", server.fetches.Load())
			}
		})
	}
}

func TestResolver_MetadataDocument_CacheOutageOnlyCostsAFetch(t *testing.T) {
	server := newDocumentServer(t)
	resolver, store := newTestResolver(t, server)
	store.Close()

	if _, err := resolver.Resolve(t.Context(), server.clientID()); err != nil {
		t.Fatalf("Resolve() error = %v, want the client despite the cache", err)
	}
}

func TestResolver_RefusesClientIDsItMustNotFetch(t *testing.T) {
	server := newDocumentServer(t)
	resolver, _ := newTestResolver(t, server)

	for _, clientID := range []string{
		"http://agent.example.com/client.json",
		"https://agent.example.com",
		"https://agent.example.com/a/../client.json",
		"https://user:pass@agent.example.com/client.json",
		testIssuer + "/oauth/client.json", // this server itself
	} {
		_, err := resolver.Resolve(t.Context(), clientID)
		wantInvalidClient(t, err)
	}
	if server.fetches.Load() != 0 {
		t.Errorf("fetches = %d, want none", server.fetches.Load())
	}
}

// The fetcher as it runs in production must not reach this machine, whatever
// the URL says: the test server listens on the loopback interface.
func TestFetcher_RefusesInternalAddresses(t *testing.T) {
	server := newDocumentServer(t)
	store := miniredis.RunT(t)
	cache := redis.NewClient(&redis.Options{Addr: store.Addr()})
	t.Cleanup(func() { _ = cache.Close() })
	resolver, err := NewResolver(nil, NewFetcher(), cache, testIssuer)
	if err != nil {
		t.Fatalf("NewResolver() error = %v", err)
	}

	_, err = resolver.Resolve(t.Context(), server.clientID())

	wantInvalidClient(t, err)
	if server.fetches.Load() != 0 {
		t.Errorf("the loopback server was reached")
	}

	if _, _, err := NewFetcher().fetch(t.Context(), "https://localhost:1/client.json"); !errors.Is(err, errAddressRefused) {
		t.Errorf("fetch of a name resolving to loopback error = %v, want %v", err, errAddressRefused)
	}
}

func TestMaxAge(t *testing.T) {
	for header, want := range map[string]time.Duration{
		"max-age=60":            time.Minute,
		"public, max-age=3600":  time.Hour,
		"MAX-AGE=60":            time.Minute,
		`max-age="60"`:          time.Minute,
		"":                      0,
		"no-store":              time.Second,
		"no-cache, max-age=600": time.Second,
		"max-age=abc":           0,
		"max-age=-5":            0,
		"s-maxage=60":           0,
	} {
		if got := maxAge(header); got != want {
			t.Errorf("maxAge(%q) = %v, want %v", header, got, want)
		}
	}
}
