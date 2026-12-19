package handler

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
	"uuid"

	pkgjwt "dexter/pkg/auth/jwt"
	baseconfig "dexter/pkg/core/config"
	"dexter/pkg/http/response"
	oauthApp "dexter/services/api/internal/application/oauth"
	sessionApp "dexter/services/api/internal/application/session"
	"dexter/services/api/internal/constants"
	"dexter/services/api/internal/domain/oauth"
	"dexter/services/api/internal/domain/user"
	"dexter/services/api/internal/infrastructure/external/clientmetadata"
	"dexter/services/api/internal/infrastructure/persistence/redisstore"
	oauthDTO "dexter/services/api/internal/transport/http/dto/oauth"
	"dexter/services/api/internal/transport/http/middleware"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

const (
	oauthTestIssuer   = "https://api.example.com"
	oauthTestResource = "https://api.example.com/mcp"
	oauthTestLogin    = "https://app.example.com/login"
	oauthTestClient   = "test-agent"
	oauthTestRedirect = "http://127.0.0.1:43210/callback"
	oauthTestVerifier = "a-code-verifier-of-at-least-forty-three-characters"
	oauthTokenIssuer  = "dexter-test"
)

// oneUser is a user repository that knows a single user.
type oneUser struct {
	user.Repository
	user *user.User
}

func (r oneUser) GetByID(_ context.Context, id uuid.UUID) (*user.User, error) {
	if r.user == nil || r.user.ID != id {
		return nil, user.ErrNotFound
	}
	found := *r.user
	return &found, nil
}

// oauthTestServer is the authorization server and an MCP endpoint behind it,
// wired as in production except for the stores, which live in an in-memory
// Redis, and the one user.
type oauthTestServer struct {
	router *gin.Engine
	redis  *miniredis.Miniredis
	user   *user.User
	// cookie is the session cookie of a browser where the user is signed in.
	cookie *http.Cookie
}

func newOAuthTestServer(t *testing.T, clients ...oauth.Client) *oauthTestServer {
	t.Helper()
	gin.SetMode(gin.TestMode)

	store := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: store.Addr(), Protocol: 2, DisableIdentity: true})
	t.Cleanup(func() { _ = client.Close() })

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	signer := pkgjwt.NewSigner(key)
	verifier, err := pkgjwt.NewVerifier(oauthTokenIssuer, signer.PublicKey())
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	if len(clients) == 0 {
		clients = []oauth.Client{{ID: oauthTestClient, Name: "Test agent", RedirectURIs: []string{"http://127.0.0.1/callback"}}}
	}
	resolver, err := clientmetadata.NewResolver(clients, nil, client, oauthTestIssuer)
	if err != nil {
		t.Fatalf("NewResolver() error = %v", err)
	}

	s := &oauthTestServer{redis: store, user: &user.User{ID: uuid.NewV7(), WalletAddress: "0x00000000000000000000000000000000000000aa", IsActive: true}}
	users := oneUser{user: s.user}
	challenges := redisstore.NewChallengeStore(client)
	sessionsOf := func(kind sessionApp.Kind) sessionApp.Service {
		return sessionApp.NewService(sessionApp.Params{
			Users:    users,
			JWT:      &baseconfig.JWTConfig{Issuer: oauthTokenIssuer, AccessTokenExpire: 30 * time.Minute, RefreshTokenExpire: 24 * time.Hour},
			Signer:   signer,
			Verifier: verifier,
			Store:    redisstore.NewSessionStore(client),
			Kind:     kind,
		})
	}

	oauthCfg := oauthApp.Config{Issuer: oauthTestIssuer, Resource: oauthTestResource}
	sessions := sessionsOf(sessionApp.Browser())
	oauthUseCase := oauthApp.NewUseCase(oauthApp.Params{
		Users: users, Clients: resolver, Challenges: challenges,
		Sessions: sessionsOf(oauthApp.SessionKind(oauthCfg)), Config: oauthCfg,
	})

	h := NewOAuthHandler(oauthUseCase, sessions, OAuthConfig{
		Issuer: oauthTestIssuer, Resource: oauthTestResource, LoginURL: oauthTestLogin, ClientMetadataDocuments: true,
	})
	s.router = gin.New()
	s.router.Use(middleware.ErrorHandler())
	s.router.GET(OAuthResourceMetadataPath, h.ResourceMetadata)
	s.router.GET(OAuthServerMetadataPath, h.ServerMetadata)
	s.router.GET(OAuthAuthorizePath, h.Authorize)
	s.router.POST(OAuthAuthorizePath, h.Decide)
	s.router.POST(OAuthTokenPath, h.Token)
	s.router.POST("/mcp", middleware.MCPAuth(oauthUseCase.Authenticate, nil, oauthTestIssuer+OAuthResourceMetadataPath+"/mcp"),
		func(c *gin.Context) { response.OK(c, gin.H{"user_id": c.MustGet(constants.ContextKeyUserID)}) })

	// Sign the user in, as a wallet or passkey sign-in would.
	tokens, err := sessions.Start(t.Context(), s.user)
	if err != nil {
		t.Fatalf("start session: %v", err)
	}
	s.cookie = &http.Cookie{Name: constants.CookieAccessToken, Value: tokens.AccessToken}
	return s
}

func (s *oauthTestServer) do(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.router.ServeHTTP(rec, req)
	return rec
}

// authorizeQuery returns a valid authorization request.
func authorizeQuery() url.Values {
	sum := sha256.Sum256([]byte(oauthTestVerifier))
	return url.Values{
		"response_type":         {"code"},
		"client_id":             {oauthTestClient},
		"redirect_uri":          {oauthTestRedirect},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"state":                 {"state-123"},
		"scope":                 {"mcp"},
		"resource":              {oauthTestResource},
	}
}

// authorize sends an authorization request from a browser, signed in or not.
func (s *oauthTestServer) authorize(query url.Values, signedIn bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, OAuthAuthorizePath+"?"+query.Encode(), nil)
	if signedIn {
		req.AddCookie(s.cookie)
	}
	return s.do(req)
}

func (s *oauthTestServer) postForm(path string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	return s.do(req)
}

var requestIDField = regexp.MustCompile(`name="request_id" value="([^"]+)"`)

// requestID asks for consent and returns the ID the consent page would post.
func (s *oauthTestServer) requestID(t *testing.T) string {
	t.Helper()
	rec := s.authorize(authorizeQuery(), true)
	match := requestIDField.FindStringSubmatch(rec.Body.String())
	if rec.Code != http.StatusOK || match == nil {
		t.Fatalf("authorize: status %d, body %q", rec.Code, rec.Body.String())
	}
	return match[1]
}

// code runs the browser half of the flow and returns the authorization code.
func (s *oauthTestServer) code(t *testing.T) string {
	t.Helper()
	rec := s.postForm(OAuthAuthorizePath, url.Values{"request_id": {s.requestID(t)}, "decision": {"approve"}}, s.cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("decide: status %d, body %q", rec.Code, rec.Body.String())
	}
	return locationQuery(t, rec).Get("code")
}

func exchangeForm(code string) url.Values {
	return url.Values{
		"grant_type": {"authorization_code"}, "client_id": {oauthTestClient}, "code": {code},
		"code_verifier": {oauthTestVerifier}, "redirect_uri": {oauthTestRedirect}, "resource": {oauthTestResource},
	}
}

func locationQuery(t *testing.T, rec *httptest.ResponseRecorder) url.Values {
	t.Helper()
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse Location %q: %v", rec.Header().Get("Location"), err)
	}
	return location.Query()
}

func decodeJSON[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(rec.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	return value
}

func callMCP(s *oauthTestServer, header, value string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	if header != "" {
		req.Header.Set(header, value)
	}
	return s.do(req)
}

func TestOAuthHandler_FlowEndsInAUsableToken(t *testing.T) {
	s := newOAuthTestServer(t)

	// 1. The signed-in user is asked.
	page := s.authorize(authorizeQuery(), true)
	if page.Code != http.StatusOK || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("authorize = %d %s, want an HTML page", page.Code, page.Header().Get("Content-Type"))
	}
	for header, want := range map[string]string{
		"Cache-Control": "no-store", "X-Frame-Options": "DENY", "X-Content-Type-Options": "nosniff",
	} {
		if got := page.Header().Get(header); got != want {
			t.Errorf("consent page %s = %q, want %q", header, got, want)
		}
	}
	policy := page.Header().Get("Content-Security-Policy")
	if !strings.Contains(policy, "frame-ancestors 'none'") || !strings.Contains(policy, "default-src 'none'") || strings.Contains(policy, "form-action") {
		t.Errorf("consent page policy = %q", policy)
	}
	for _, shown := range []string{"Test agent", "127.0.0.1:43210", s.user.WalletAddress} {
		if !strings.Contains(page.Body.String(), shown) {
			t.Errorf("consent page does not show %q", shown)
		}
	}
	requestID := requestIDField.FindStringSubmatch(page.Body.String())
	if requestID == nil {
		t.Fatalf("consent page has no request_id field: %s", page.Body.String())
	}

	// 2. Approving sends the browser back to the client, as a GET.
	decided := s.postForm(OAuthAuthorizePath, url.Values{"request_id": {requestID[1]}, "decision": {"approve"}}, s.cookie)
	if decided.Code != http.StatusSeeOther || !strings.HasPrefix(decided.Header().Get("Location"), oauthTestRedirect+"?") {
		t.Fatalf("decide = %d to %q, want 303 to the client", decided.Code, decided.Header().Get("Location"))
	}
	answer := locationQuery(t, decided)
	if answer.Get("code") == "" || answer.Get("state") != "state-123" || answer.Get("iss") != oauthTestIssuer {
		t.Fatalf("answer = %v, want code, state and iss", answer)
	}

	// 3. The client trades the code for tokens.
	issued := s.postForm(OAuthTokenPath, exchangeForm(answer.Get("code")), nil)
	if issued.Code != http.StatusOK || issued.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("token = %d (Cache-Control %q), body %s", issued.Code, issued.Header().Get("Cache-Control"), issued.Body.String())
	}
	tokens := decodeJSON[oauthDTO.TokenResponse](t, issued)
	if tokens.TokenType != "Bearer" || tokens.ExpiresIn != 1800 || tokens.Scope != "mcp" || tokens.AccessToken == "" || tokens.RefreshToken == "" {
		t.Fatalf("token response = %+v", tokens)
	}

	// 4. The access token opens the MCP endpoint as the user who approved.
	called := callMCP(s, constants.AuthorizationHeader, "Bearer "+tokens.AccessToken)
	if called.Code != http.StatusOK || !strings.Contains(called.Body.String(), s.user.ID.String()) {
		t.Fatalf("MCP call = %d %s, want the user", called.Code, called.Body.String())
	}

	// 5. And it can be renewed.
	renewed := s.postForm(OAuthTokenPath, url.Values{
		"grant_type": {"refresh_token"}, "client_id": {oauthTestClient}, "refresh_token": {tokens.RefreshToken},
	}, nil)
	if renewed.Code != http.StatusOK || decodeJSON[oauthDTO.TokenResponse](t, renewed).RefreshToken == tokens.RefreshToken {
		t.Fatalf("refresh = %d %s, want a new refresh token", renewed.Code, renewed.Body.String())
	}
}

func TestOAuthHandler_Authorize_SendsStrangersToSignIn(t *testing.T) {
	s := newOAuthTestServer(t)
	query := authorizeQuery()

	for name, cookie := range map[string]*http.Cookie{
		"no cookie":        nil,
		"a made-up cookie": {Name: constants.CookieAccessToken, Value: "not-a-token"},
		"an empty cookie":  {Name: constants.CookieAccessToken, Value: ""},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, OAuthAuthorizePath+"?"+query.Encode(), nil)
			if cookie != nil {
				req.AddCookie(cookie)
			}
			rec := s.do(req)

			if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), oauthTestLogin+"?") {
				t.Fatalf("authorize = %d to %q, want 302 to the sign-in page", rec.Code, rec.Header().Get("Location"))
			}
			// The sign-in page is told to come back to this very request.
			want := oauthTestIssuer + OAuthAuthorizePath + "?" + query.Encode()
			if got := locationQuery(t, rec).Get("return_to"); got != want {
				t.Errorf("return_to = %q, want %q", got, want)
			}
			for _, key := range s.redis.Keys() {
				if strings.Contains(key, "challenge") {
					t.Errorf("a request from a stranger was stored: %s", key)
				}
			}
		})
	}
}

func TestOAuthHandler_Authorize_OutageIsNotASignInPrompt(t *testing.T) {
	s := newOAuthTestServer(t)
	s.redis.Close()

	rec := s.authorize(authorizeQuery(), true)

	// Sending a signed-in user to sign in again would hide the outage and loop.
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("Location") != "" {
		t.Fatalf("authorize during an outage = %d (Location %q), want 500", rec.Code, rec.Header().Get("Location"))
	}
}

func TestOAuthHandler_Authorize_Refusals(t *testing.T) {
	s := newOAuthTestServer(t)

	t.Run("stays on this page when the client or its redirect URI is not known", func(t *testing.T) {
		for name, change := range map[string]func(url.Values){
			"unknown client":           func(q url.Values) { q.Set("client_id", "someone-else") },
			"redirect URI not its own": func(q url.Values) { q.Set("redirect_uri", "https://evil.example.net/callback") },
			"no parameters at all":     func(q url.Values) { clear(q) },
		} {
			query := authorizeQuery()
			change(query)
			rec := s.authorize(query, true)

			if rec.Code != http.StatusBadRequest || rec.Header().Get("Location") != "" ||
				!strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
				t.Errorf("%s: authorize = %d (Location %q, %s), want a 400 page and no redirect",
					name, rec.Code, rec.Header().Get("Location"), rec.Header().Get("Content-Type"))
			}
			if strings.Contains(rec.Body.String(), `name="decision"`) {
				t.Errorf("%s: the refusal offers a consent form", name)
			}
		}
	})

	t.Run("tells the client about anything else", func(t *testing.T) {
		query := authorizeQuery()
		query.Del("code_challenge")
		rec := s.authorize(query, true)

		answer := locationQuery(t, rec)
		if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), oauthTestRedirect+"?") ||
			answer.Get("error") != "invalid_request" || answer.Get("state") != "state-123" || answer.Get("iss") != oauthTestIssuer {
			t.Errorf("authorize without PKCE = %d to %q, want the client told invalid_request", rec.Code, rec.Header().Get("Location"))
		}
	})
}

func TestOAuthHandler_ConsentPage_ShowsClientTextAsText(t *testing.T) {
	const hostile = `<script>alert(1)</script>"><img src=x onerror=alert(2)>`
	s := newOAuthTestServer(t, oauth.Client{ID: oauthTestClient, Name: hostile, RedirectURIs: []string{"http://127.0.0.1/callback"}})

	page := s.authorize(authorizeQuery(), true).Body.String()

	if strings.Contains(page, "<script>") || strings.Contains(page, "<img") {
		t.Fatalf("the client's name became markup: %s", page)
	}
	if !strings.Contains(page, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("the client's name is not shown escaped: %s", page)
	}
}

func TestOAuthHandler_Decide(t *testing.T) {
	t.Run("deny tells the client", func(t *testing.T) {
		s := newOAuthTestServer(t)
		rec := s.postForm(OAuthAuthorizePath, url.Values{"request_id": {s.requestID(t)}, "decision": {"deny"}}, s.cookie)

		answer := locationQuery(t, rec)
		if rec.Code != http.StatusSeeOther || answer.Get("error") != "access_denied" || answer.Get("code") != "" {
			t.Errorf("deny = %d %v, want access_denied", rec.Code, answer)
		}
	})

	t.Run("refused without leaving this page", func(t *testing.T) {
		s := newOAuthTestServer(t)
		used := s.requestID(t)
		s.postForm(OAuthAuthorizePath, url.Values{"request_id": {used}, "decision": {"approve"}}, s.cookie)

		tests := []struct {
			name   string
			form   url.Values
			cookie *http.Cookie
			status int
		}{
			{"answered twice", url.Values{"request_id": {used}, "decision": {"approve"}}, s.cookie, http.StatusBadRequest},
			{"unknown request", url.Values{"request_id": {"made-up"}, "decision": {"approve"}}, s.cookie, http.StatusBadRequest},
			{"no decision", url.Values{"request_id": {s.requestID(t)}}, s.cookie, http.StatusBadRequest},
			{"a decision that is neither", url.Values{"request_id": {s.requestID(t)}, "decision": {"maybe"}}, s.cookie, http.StatusBadRequest},
			{"not signed in", url.Values{"request_id": {s.requestID(t)}, "decision": {"approve"}}, nil, http.StatusUnauthorized},
		}
		for _, tt := range tests {
			rec := s.postForm(OAuthAuthorizePath, tt.form, tt.cookie)
			if rec.Code != tt.status || rec.Header().Get("Location") != "" {
				t.Errorf("%s: decide = %d (Location %q), want %d and no redirect", tt.name, rec.Code, rec.Header().Get("Location"), tt.status)
			}
		}
	})
}

func TestOAuthHandler_Token_RefusesInTheShapeOfTheRFC(t *testing.T) {
	s := newOAuthTestServer(t)

	tests := []struct {
		name   string
		form   func(form url.Values)
		basic  bool // send HTTP Basic client credentials
		status int
		code   string
	}{
		{"wrong verifier", func(f url.Values) { f.Set("code_verifier", strings.Repeat("x", 43)) }, false, 400, "invalid_grant"},
		{"unknown client", func(f url.Values) { f.Set("client_id", "someone-else") }, false, 401, "invalid_client"},
		{"no grant type", func(f url.Values) { f.Del("grant_type") }, false, 400, "unsupported_grant_type"},
		{"no code", func(f url.Values) { f.Del("code") }, false, 400, "invalid_request"},
		{"another resource", func(f url.Values) { f.Set("resource", "https://other.example.com/mcp") }, false, 400, "invalid_target"},
		// Public clients only: one that authenticates expects a client this server does not have.
		{"a client secret", func(f url.Values) { f.Set("client_secret", "s3cret") }, false, 401, "invalid_client"},
		{"a client assertion", func(f url.Values) { f.Set("client_assertion", "x.y.z") }, false, 401, "invalid_client"},
		{"HTTP Basic credentials", func(url.Values) {}, true, 401, "invalid_client"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			form := exchangeForm(s.code(t))
			tt.form(form)
			req := httptest.NewRequest(http.MethodPost, OAuthTokenPath, strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if tt.basic {
				req.SetBasicAuth(oauthTestClient, "s3cret")
			}

			rec := s.do(req)

			refusal := decodeJSON[map[string]any](t, rec)
			if rec.Code != tt.status || refusal["error"] != tt.code || refusal["error_description"] == "" || len(refusal) != 2 {
				t.Errorf("token = %d %v, want %d {error: %q, error_description}", rec.Code, refusal, tt.status, tt.code)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
			}
		})
	}

	t.Run("a JSON body is not a token request", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, OAuthTokenPath, strings.NewReader(`{"grant_type":"authorization_code"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := s.do(req)
		if rec.Code != http.StatusBadRequest || decodeJSON[map[string]any](t, rec)["error"] != "invalid_request" {
			t.Errorf("token with a JSON body = %d %s, want invalid_request", rec.Code, rec.Body.String())
		}
	})
}

func TestOAuthHandler_Token_OutageIsNotARefusal(t *testing.T) {
	s := newOAuthTestServer(t)
	code := s.code(t)
	s.redis.Close()

	rec := s.postForm(OAuthTokenPath, exchangeForm(code), nil)

	// invalid_grant would make the client throw the grant away.
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "invalid_grant") {
		t.Fatalf("token during an outage = %d %s, want 500", rec.Code, rec.Body.String())
	}
}

func TestOAuthHandler_MetadataDocuments(t *testing.T) {
	s := newOAuthTestServer(t)

	resource := decodeJSON[map[string]any](t, s.do(httptest.NewRequest(http.MethodGet, OAuthResourceMetadataPath, nil)))
	if resource["resource"] != oauthTestResource || len(resource["authorization_servers"].([]any)) != 1 ||
		resource["authorization_servers"].([]any)[0] != oauthTestIssuer {
		t.Errorf("protected resource metadata = %v", resource)
	}

	server := decodeJSON[map[string]any](t, s.do(httptest.NewRequest(http.MethodGet, OAuthServerMetadataPath, nil)))
	for name, want := range map[string]any{
		"issuer":                 oauthTestIssuer,
		"authorization_endpoint": oauthTestIssuer + "/oauth/authorize",
		"token_endpoint":         oauthTestIssuer + "/oauth/token",
		"authorization_response_iss_parameter_supported": true,
		"client_id_metadata_document_supported":          true,
	} {
		if server[name] != want {
			t.Errorf("authorization server metadata %s = %v, want %v", name, server[name], want)
		}
	}
	// Clients refuse to proceed without S256, and must not be offered what is not there.
	if methods := server["code_challenge_methods_supported"].([]any); len(methods) != 1 || methods[0] != "S256" {
		t.Errorf("code_challenge_methods_supported = %v, want [S256]", methods)
	}
	if _, offered := server["registration_endpoint"]; offered {
		t.Errorf("metadata offers a registration endpoint that does not exist")
	}
}
