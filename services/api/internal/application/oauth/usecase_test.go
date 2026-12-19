package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	pkgjwt "dexter/pkg/auth/jwt"
	baseconfig "dexter/pkg/core/config"
	apperrors "dexter/pkg/core/errors"
	"dexter/services/api/internal/application/session"
	authDomain "dexter/services/api/internal/domain/auth"
	oauthDomain "dexter/services/api/internal/domain/oauth"
	"dexter/services/api/internal/domain/user"
	"dexter/services/api/internal/testkit"

	"github.com/golang-jwt/jwt/v5"
)

const (
	testIssuer        = "dexter-test"
	testAccessExpire  = 15 * time.Minute
	testRefreshExpire = 24 * time.Hour
	testOAuthIssuer   = "https://api.example.com"
	testOAuthResource = "https://api.example.com/mcp"
	testClientID      = "test-agent"
	testRedirectURI   = "http://127.0.0.1:43210/callback"
	testVerifier      = "a-code-verifier-of-at-least-forty-three-characters"
)

// testChallenge is the S256 challenge of testVerifier.
var testChallenge = func() string {
	sum := sha256.Sum256([]byte(testVerifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}()

// fakeClientResolver knows one pre-registered client, and fails on demand.
type fakeClientResolver struct {
	err error
}

func (r *fakeClientResolver) Resolve(_ context.Context, clientID string) (*oauthDomain.Client, error) {
	if r.err != nil {
		return nil, r.err
	}
	if clientID != testClientID {
		return nil, oauthDomain.NewError(oauthDomain.CodeInvalidClient, "unknown client")
	}
	return &oauthDomain.Client{ID: testClientID, Name: "Test agent", RedirectURIs: []string{"http://127.0.0.1/callback"}}, nil
}

// fixture is an OAuth use case next to the browser sessions of the same
// deployment, as bootstrap puts them together: two session services of
// different kinds over one signer and one session store, and one user.
type fixture struct {
	useCase    *UseCase
	browser    session.Service
	signer     *pkgjwt.Signer
	store      *testkit.SessionStore
	challenges *testkit.ChallengeStore
	clients    *fakeClientResolver
	users      *testkit.UserRepository
	user       *user.User
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	signer := testkit.NewSigner(t)
	verifier, err := pkgjwt.NewVerifier(testIssuer, signer.PublicKey())
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	f := &fixture{
		signer:     signer,
		store:      testkit.NewSessionStore(),
		challenges: testkit.NewChallengeStore(),
		clients:    &fakeClientResolver{},
		users:      testkit.NewUserRepository(),
		user:       &user.User{WalletAddress: "0x00000000000000000000000000000000000000a1", IsActive: true},
	}
	if err := f.users.Create(t.Context(), f.user); err != nil {
		t.Fatalf("create user: %v", err)
	}

	cfg := Config{Issuer: testOAuthIssuer, Resource: testOAuthResource}
	sessions := func(kind session.Kind) session.Service {
		return session.NewService(session.Params{
			Users:    f.users,
			JWT:      &baseconfig.JWTConfig{Issuer: testIssuer, AccessTokenExpire: testAccessExpire, RefreshTokenExpire: testRefreshExpire},
			Signer:   signer,
			Verifier: verifier,
			Store:    f.store,
			Kind:     kind,
		})
	}
	f.browser = sessions(session.Browser())
	f.useCase = NewUseCase(Params{
		Users: f.users, Clients: f.clients, Challenges: f.challenges, Sessions: sessions(SessionKind(cfg)), Config: cfg,
	})
	return f
}

// request returns a valid authorization request.
func (f *fixture) request() AuthorizationParams {
	return AuthorizationParams{
		ResponseType:        "code",
		ClientID:            testClientID,
		RedirectURI:         testRedirectURI,
		CodeChallenge:       testChallenge,
		CodeChallengeMethod: "S256",
		State:               "state-123",
		Scope:               "mcp",
		Resource:            testOAuthResource,
	}
}

// code runs the browser half of the flow and returns the authorization code.
func (f *fixture) code(t *testing.T) string {
	t.Helper()
	consent, err := f.useCase.Authorize(t.Context(), f.request(), f.user.ID)
	if err != nil {
		t.Fatalf("Authorize() error = %v", err)
	}
	target, err := f.useCase.Decide(t.Context(), consent.RequestID, f.user.ID, true)
	if err != nil {
		t.Fatalf("Decide() error = %v", err)
	}
	return queryOf(t, target).Get("code")
}

// exchange returns a valid token request for a code.
func exchange(code string) TokenParams {
	return TokenParams{
		GrantType: "authorization_code", ClientID: testClientID, Code: code,
		CodeVerifier: testVerifier, RedirectURI: testRedirectURI, Resource: testOAuthResource,
	}
}

// grant runs the whole flow and returns the tokens of a new grant.
func (f *fixture) grant(t *testing.T) *Tokens {
	t.Helper()
	tokens, err := f.useCase.Token(t.Context(), exchange(f.code(t)))
	if err != nil {
		t.Fatalf("Token() error = %v", err)
	}
	return tokens
}

func queryOf(t *testing.T, rawURL string) url.Values {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse %q: %v", rawURL, err)
	}
	return parsed.Query()
}

// wantOAuthError asserts that err is a protocol error with the given code.
func wantOAuthError(t *testing.T, err error, code string) {
	t.Helper()
	refusal, ok := errors.AsType[*oauthDomain.Error](err)
	if !ok || refusal.Code != code {
		t.Fatalf("error = %v, want an OAuth error %q", err, code)
	}
}

func TestUseCase_AuthorizationCodeFlow(t *testing.T) {
	f := newFixture(t)

	// 1. The browser brings the request; the user is asked.
	consent, err := f.useCase.Authorize(t.Context(), f.request(), f.user.ID)
	if err != nil {
		t.Fatalf("Authorize() error = %v", err)
	}
	if consent.Client.Name != "Test agent" || consent.RedirectURI != testRedirectURI || consent.Scope != oauthDomain.ScopeMCP {
		t.Errorf("consent = %+v, want the client and what it asked for", consent)
	}

	// 2. Approving sends the browser back with a code, the client's state and this issuer.
	target, err := f.useCase.Decide(t.Context(), consent.RequestID, f.user.ID, true)
	if err != nil {
		t.Fatalf("Decide() error = %v", err)
	}
	if !strings.HasPrefix(target, testRedirectURI+"?") {
		t.Fatalf("redirect = %q, want the client's redirect URI", target)
	}
	answer := queryOf(t, target)
	if answer.Get("code") == "" || answer.Get("state") != "state-123" || answer.Get("iss") != testOAuthIssuer {
		t.Fatalf("answer = %v, want code, state and iss", answer)
	}

	// 3. The client trades the code for tokens.
	tokens, err := f.useCase.Token(t.Context(), exchange(answer.Get("code")))
	if err != nil {
		t.Fatalf("Token() error = %v", err)
	}
	if tokens.Scope != oauthDomain.ScopeMCP || tokens.ExpiresIn != testAccessExpire {
		t.Errorf("tokens = scope %q, expires in %v", tokens.Scope, tokens.ExpiresIn)
	}

	access, refresh := testkit.TokenPayload(t, tokens.AccessToken), testkit.TokenPayload(t, tokens.RefreshToken)
	for name, want := range map[string]any{
		"token_type": "mcp_access", "client_id": testClientID, "scope": "mcp", "sub": f.user.ID.String(),
	} {
		if access[name] != want {
			t.Errorf("access token %s = %v, want %v", name, access[name], want)
		}
	}
	if audience, _ := access["aud"].([]any); len(audience) != 1 || audience[0] != testOAuthResource {
		t.Errorf("access token aud = %v, want the MCP endpoint", access["aud"])
	}
	if refresh["token_type"] != "mcp_refresh" || refresh["jti"] == nil || refresh["sid"] != access["sid"] || access["jti"] != nil {
		t.Errorf("refresh token = %v, want an mcp_refresh token of the same session with a jti", refresh)
	}
	if access["wallet_address"] != nil {
		t.Errorf("access token carries wallet_address; a client has no use for it")
	}

	// 4. The access token acts for the user who approved.
	got, err := f.useCase.Authenticate(t.Context(), tokens.AccessToken)
	if err != nil || got.ID != f.user.ID {
		t.Fatalf("Authenticate() = %v, %v, want the user", got, err)
	}
}

func TestUseCase_Authorize_NeverRedirectsToAnUnknownPlace(t *testing.T) {
	tests := []struct {
		name   string
		change func(*AuthorizationParams)
		code   string
	}{
		{"no client", func(p *AuthorizationParams) { p.ClientID = "" }, oauthDomain.CodeInvalidRequest},
		{"unknown client", func(p *AuthorizationParams) { p.ClientID = "someone-else" }, oauthDomain.CodeInvalidClient},
		{"redirect URI of another site", func(p *AuthorizationParams) { p.RedirectURI = "https://evil.example.net/callback" }, oauthDomain.CodeInvalidRequest},
		{"redirect URI with another path", func(p *AuthorizationParams) { p.RedirectURI = "http://127.0.0.1:43210/other" }, oauthDomain.CodeInvalidRequest},
		{"no redirect URI", func(p *AuthorizationParams) { p.RedirectURI = "" }, oauthDomain.CodeInvalidRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			params := f.request()
			tt.change(&params)

			_, err := f.useCase.Authorize(t.Context(), params, f.user.ID)

			wantOAuthError(t, err, tt.code)
			if _, redirects := errors.AsType[*RedirectError](err); redirects {
				t.Errorf("error redirects to %q; the browser must stay here", params.RedirectURI)
			}
			if f.challenges.Count() != 0 {
				t.Errorf("a refused request was stored")
			}
		})
	}
}

func TestUseCase_Authorize_TellsTheClientWhyItIsRefused(t *testing.T) {
	tests := []struct {
		name   string
		change func(*AuthorizationParams)
		code   string
	}{
		{"implicit flow", func(p *AuthorizationParams) { p.ResponseType = "token" }, oauthDomain.CodeUnsupportedResponseType},
		{"no PKCE", func(p *AuthorizationParams) { p.CodeChallenge, p.CodeChallengeMethod = "", "" }, oauthDomain.CodeInvalidRequest},
		{"plain PKCE", func(p *AuthorizationParams) { p.CodeChallengeMethod = "plain" }, oauthDomain.CodeInvalidRequest},
		{"challenge that is no S256 digest", func(p *AuthorizationParams) { p.CodeChallenge = "too-short" }, oauthDomain.CodeInvalidRequest},
		{"another scope", func(p *AuthorizationParams) { p.Scope = "mcp admin" }, oauthDomain.CodeInvalidScope},
		{"another resource", func(p *AuthorizationParams) { p.Resource = "https://other.example.com/mcp" }, oauthDomain.CodeInvalidTarget},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			params := f.request()
			tt.change(&params)

			_, err := f.useCase.Authorize(t.Context(), params, f.user.ID)

			redirect, ok := errors.AsType[*RedirectError](err)
			if !ok || redirect.Err.Code != tt.code {
				t.Fatalf("error = %v, want a redirect with %q", err, tt.code)
			}
			answer := queryOf(t, redirect.URL)
			if !strings.HasPrefix(redirect.URL, testRedirectURI+"?") || answer.Get("error") != tt.code ||
				answer.Get("state") != "state-123" || answer.Get("iss") != testOAuthIssuer || answer.Get("code") != "" {
				t.Errorf("redirect = %q, want the client's URI with error, state and iss", redirect.URL)
			}
			if f.challenges.Count() != 0 {
				t.Errorf("a refused request was stored")
			}
		})
	}
}

func TestUseCase_Authorize_DefaultsScopeAndResource(t *testing.T) {
	f := newFixture(t)
	params := f.request()
	params.Scope, params.Resource = "", ""

	consent, err := f.useCase.Authorize(t.Context(), params, f.user.ID)
	if err != nil {
		t.Fatalf("Authorize() error = %v", err)
	}
	target, err := f.useCase.Decide(t.Context(), consent.RequestID, f.user.ID, true)
	if err != nil {
		t.Fatalf("Decide() error = %v", err)
	}
	request := exchange(queryOf(t, target).Get("code"))
	request.Resource = ""
	tokens, err := f.useCase.Token(t.Context(), request)
	if err != nil {
		t.Fatalf("Token() error = %v", err)
	}
	if _, err := f.useCase.Authenticate(t.Context(), tokens.AccessToken); err != nil {
		t.Errorf("Authenticate() error = %v, want a token for the MCP endpoint", err)
	}
}

func TestUseCase_Authorize_ClientUnavailableIsNotARefusal(t *testing.T) {
	f := newFixture(t)
	f.clients.err = oauthDomain.ErrClientUnavailable

	_, err := f.useCase.Authorize(t.Context(), f.request(), f.user.ID)

	if !errors.Is(err, oauthDomain.ErrClientUnavailable) {
		t.Fatalf("Authorize() error = %v, want %v", err, oauthDomain.ErrClientUnavailable)
	}
}

func TestUseCase_Decide(t *testing.T) {
	t.Run("deny tells the client", func(t *testing.T) {
		f := newFixture(t)
		consent, _ := f.useCase.Authorize(t.Context(), f.request(), f.user.ID)

		target, err := f.useCase.Decide(t.Context(), consent.RequestID, f.user.ID, false)
		if err != nil {
			t.Fatalf("Decide() error = %v", err)
		}
		answer := queryOf(t, target)
		if answer.Get("error") != oauthDomain.CodeAccessDenied || answer.Get("code") != "" || answer.Get("state") != "state-123" {
			t.Errorf("answer = %v, want access_denied and no code", answer)
		}
	})

	t.Run("a request is answered once", func(t *testing.T) {
		f := newFixture(t)
		consent, _ := f.useCase.Authorize(t.Context(), f.request(), f.user.ID)
		if _, err := f.useCase.Decide(t.Context(), consent.RequestID, f.user.ID, false); err != nil {
			t.Fatalf("Decide() error = %v", err)
		}

		_, err := f.useCase.Decide(t.Context(), consent.RequestID, f.user.ID, true)
		wantOAuthError(t, err, oauthDomain.CodeInvalidRequest)
	})

	t.Run("only the user it was put to may answer", func(t *testing.T) {
		f := newFixture(t)
		other := &user.User{WalletAddress: "0x00000000000000000000000000000000000000aa", IsActive: true}
		if err := f.users.Create(t.Context(), other); err != nil {
			t.Fatalf("create user: %v", err)
		}
		consent, _ := f.useCase.Authorize(t.Context(), f.request(), f.user.ID)

		_, err := f.useCase.Decide(t.Context(), consent.RequestID, other.ID, true)
		wantOAuthError(t, err, oauthDomain.CodeInvalidRequest)
		// The attempt used the request up: its owner must start again.
		_, err = f.useCase.Decide(t.Context(), consent.RequestID, f.user.ID, true)
		wantOAuthError(t, err, oauthDomain.CodeInvalidRequest)
	})

	t.Run("a request the user took too long over", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFixture(t)
			consent, _ := f.useCase.Authorize(t.Context(), f.request(), f.user.ID)
			time.Sleep(oauthDomain.RequestTTL + time.Second)

			_, err := f.useCase.Decide(t.Context(), consent.RequestID, f.user.ID, true)
			wantOAuthError(t, err, oauthDomain.CodeInvalidRequest)
		})
	})

	t.Run("an unknown request", func(t *testing.T) {
		f := newFixture(t)
		for _, id := range []string{"", "made-up"} {
			_, err := f.useCase.Decide(t.Context(), id, f.user.ID, true)
			wantOAuthError(t, err, oauthDomain.CodeInvalidRequest)
		}
	})
}

func TestUseCase_Token_RefusedCodes(t *testing.T) {
	tests := []struct {
		name   string
		change func(*TokenParams)
		code   string
	}{
		{"wrong verifier", func(p *TokenParams) { p.CodeVerifier = strings.Repeat("x", 43) }, oauthDomain.CodeInvalidGrant},
		{"verifier too short to be one", func(p *TokenParams) { p.CodeVerifier = "short" }, oauthDomain.CodeInvalidGrant},
		{"another redirect URI", func(p *TokenParams) { p.RedirectURI = "http://127.0.0.1:43210/other" }, oauthDomain.CodeInvalidGrant},
		{"another resource", func(p *TokenParams) { p.Resource = "https://other.example.com/mcp" }, oauthDomain.CodeInvalidTarget},
		{"made-up code", func(p *TokenParams) { p.Code = "made-up" }, oauthDomain.CodeInvalidGrant},
		{"no verifier", func(p *TokenParams) { p.CodeVerifier = "" }, oauthDomain.CodeInvalidRequest},
		{"no client", func(p *TokenParams) { p.ClientID = "" }, oauthDomain.CodeInvalidRequest},
		{"unknown client", func(p *TokenParams) { p.ClientID = "someone-else" }, oauthDomain.CodeInvalidClient},
		{"unknown grant type", func(p *TokenParams) { p.GrantType = "password" }, oauthDomain.CodeUnsupportedGrantType},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			request := exchange(f.code(t))
			tt.change(&request)

			_, err := f.useCase.Token(t.Context(), request)

			wantOAuthError(t, err, tt.code)
			if f.store.Count() != 0 {
				t.Errorf("a refused code opened a grant")
			}
		})
	}
}

func TestUseCase_Token_CodeWorksOnce(t *testing.T) {
	t.Run("a second exchange is refused", func(t *testing.T) {
		f := newFixture(t)
		code := f.code(t)
		if _, err := f.useCase.Token(t.Context(), exchange(code)); err != nil {
			t.Fatalf("Token() error = %v", err)
		}

		_, err := f.useCase.Token(t.Context(), exchange(code))
		wantOAuthError(t, err, oauthDomain.CodeInvalidGrant)
	})

	t.Run("a failed attempt uses the code up", func(t *testing.T) {
		f := newFixture(t)
		code := f.code(t)
		guess := exchange(code)
		guess.CodeVerifier = strings.Repeat("x", 43)
		if _, err := f.useCase.Token(t.Context(), guess); err == nil {
			t.Fatalf("Token() with a wrong verifier succeeded")
		}

		// The right verifier no longer helps: one attempt per code.
		_, err := f.useCase.Token(t.Context(), exchange(code))
		wantOAuthError(t, err, oauthDomain.CodeInvalidGrant)
	})

	t.Run("a code left lying expires", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFixture(t)
			code := f.code(t)
			time.Sleep(oauthDomain.CodeTTL + time.Second)

			_, err := f.useCase.Token(t.Context(), exchange(code))
			wantOAuthError(t, err, oauthDomain.CodeInvalidGrant)
		})
	})

	t.Run("a code of a user disabled meanwhile", func(t *testing.T) {
		f := newFixture(t)
		code := f.code(t)
		f.user.IsActive = false
		if err := f.users.Update(t.Context(), f.user); err != nil {
			t.Fatalf("disable user: %v", err)
		}

		_, err := f.useCase.Token(t.Context(), exchange(code))
		wantOAuthError(t, err, oauthDomain.CodeInvalidGrant)
	})
}

func refreshWith(token string) TokenParams {
	return TokenParams{GrantType: "refresh_token", ClientID: testClientID, RefreshToken: token}
}

func TestUseCase_Refresh(t *testing.T) {
	t.Run("rotates the refresh token within the same grant", func(t *testing.T) {
		f := newFixture(t)
		first := f.grant(t)

		second, err := f.useCase.Token(t.Context(), refreshWith(first.RefreshToken))
		if err != nil {
			t.Fatalf("Token() error = %v", err)
		}
		before, after := testkit.TokenPayload(t, first.RefreshToken), testkit.TokenPayload(t, second.RefreshToken)
		if after["sid"] != before["sid"] || after["jti"] == before["jti"] || after["client_id"] != testClientID {
			t.Errorf("refreshed token = %v, want the same session and client with a new jti", after)
		}
		if _, err := f.useCase.Authenticate(t.Context(), second.AccessToken); err != nil {
			t.Errorf("Authenticate() with the new access token error = %v", err)
		}
		if f.store.Count() != 1 {
			t.Errorf("sessions = %d, want the one grant", f.store.Count())
		}
	})

	t.Run("a refresh token used again after the grace period ends the grant", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := newFixture(t)
			first := f.grant(t)
			second, err := f.useCase.Token(t.Context(), refreshWith(first.RefreshToken))
			if err != nil {
				t.Fatalf("Token() error = %v", err)
			}
			time.Sleep(authDomain.RefreshReuseGrace + time.Second)

			_, err = f.useCase.Token(t.Context(), refreshWith(first.RefreshToken))
			wantOAuthError(t, err, oauthDomain.CodeInvalidGrant)
			// The copy is out there: the client holding the current token loses the grant too.
			_, err = f.useCase.Token(t.Context(), refreshWith(second.RefreshToken))
			wantOAuthError(t, err, oauthDomain.CodeInvalidGrant)
			if _, err := f.useCase.Authenticate(t.Context(), second.AccessToken); !errors.Is(err, apperrors.ErrInvalidToken) {
				t.Errorf("Authenticate() after reuse error = %v, want %v", err, apperrors.ErrInvalidToken)
			}
		})
	})

	t.Run("refused refresh tokens", func(t *testing.T) {
		f := newFixture(t)
		tokens := f.grant(t)
		browserTokens, err := f.browser.Start(t.Context(), f.user)
		if err != nil {
			t.Fatalf("Start() error = %v", err)
		}

		tests := []struct {
			name    string
			request TokenParams
			code    string
		}{
			{"presented by another client", TokenParams{GrantType: "refresh_token", ClientID: "someone-else", RefreshToken: tokens.RefreshToken}, oauthDomain.CodeInvalidGrant},
			{"an access token", refreshWith(tokens.AccessToken), oauthDomain.CodeInvalidGrant},
			{"a browser session's refresh token", refreshWith(browserTokens.RefreshToken), oauthDomain.CodeInvalidGrant},
			{"garbage", refreshWith("not-a-token"), oauthDomain.CodeInvalidGrant},
			{"none", refreshWith(""), oauthDomain.CodeInvalidRequest},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				_, err := f.useCase.Token(t.Context(), tt.request)
				wantOAuthError(t, err, tt.code)
			})
		}
	})
}

func TestUseCase_TokensOpenTheMCPEndpointAndNothingElse(t *testing.T) {
	f := newFixture(t)
	grant := f.grant(t)
	browserTokens, err := f.browser.Start(t.Context(), f.user)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	// A client's token does not open the API.
	if _, err := f.browser.Authenticate(t.Context(), grant.AccessToken); !errors.Is(err, apperrors.ErrInvalidToken) {
		t.Errorf("API with an MCP access token error = %v, want %v", err, apperrors.ErrInvalidToken)
	}
	if _, err := f.browser.Refresh(t.Context(), grant.RefreshToken); !errors.Is(err, apperrors.ErrInvalidToken) {
		t.Errorf("session refresh with an MCP refresh token error = %v, want %v", err, apperrors.ErrInvalidToken)
	}
	// A browser session's token does not open the MCP endpoint: nobody granted it to a client.
	if _, err := f.useCase.Authenticate(t.Context(), browserTokens.AccessToken); !errors.Is(err, apperrors.ErrInvalidToken) {
		t.Errorf("MCP with a session token error = %v, want %v", err, apperrors.ErrInvalidToken)
	}
	if _, err := f.useCase.Authenticate(t.Context(), grant.RefreshToken); !errors.Is(err, apperrors.ErrInvalidToken) {
		t.Errorf("MCP with a refresh token error = %v, want %v", err, apperrors.ErrInvalidToken)
	}
}

func TestUseCase_Authenticate_RequiresThisAudience(t *testing.T) {
	f := newFixture(t)
	grant := f.grant(t)
	sessionID := testkit.TokenPayload(t, grant.AccessToken)["sid"].(string)

	// A token of the right type and a live session, but issued for another resource.
	elsewhere, err := f.signer.Sign(&session.JWTClaims{
		Claims: pkgjwt.Claims{
			TokenType: authDomain.TokenTypeMCPAccess.String(),
			SessionID: sessionID,
			RegisteredClaims: jwt.RegisteredClaims{
				Issuer:    testIssuer,
				Subject:   f.user.ID.String(),
				Audience:  jwt.ClaimStrings{"https://other.example.com/mcp"},
				IssuedAt:  jwt.NewNumericDate(time.Now()),
				ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
			},
		},
		ClientID: testClientID,
		Scope:    oauthDomain.ScopeMCP,
	})
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	if _, err := f.useCase.Authenticate(t.Context(), elsewhere); !errors.Is(err, apperrors.ErrInvalidToken) {
		t.Errorf("Authenticate() with another audience error = %v, want %v", err, apperrors.ErrInvalidToken)
	}
}

func TestUseCase_RevokingSessionsEndsGrants(t *testing.T) {
	f := newFixture(t)
	grant := f.grant(t)

	if err := f.browser.RevokeAll(t.Context(), f.user.ID); err != nil {
		t.Fatalf("RevokeAll() error = %v", err)
	}

	if _, err := f.useCase.Authenticate(t.Context(), grant.AccessToken); !errors.Is(err, apperrors.ErrInvalidToken) {
		t.Errorf("Authenticate() after revocation error = %v, want %v", err, apperrors.ErrInvalidToken)
	}
	_, err := f.useCase.Token(t.Context(), refreshWith(grant.RefreshToken))
	wantOAuthError(t, err, oauthDomain.CodeInvalidGrant)
}

func TestUseCase_DisabledUserLosesAccess(t *testing.T) {
	f := newFixture(t)
	grant := f.grant(t)
	f.user.IsActive = false
	if err := f.users.Update(t.Context(), f.user); err != nil {
		t.Fatalf("disable user: %v", err)
	}

	if _, err := f.useCase.Authenticate(t.Context(), grant.AccessToken); !errors.Is(err, apperrors.ErrUserInactive) {
		t.Errorf("Authenticate() error = %v, want %v", err, apperrors.ErrUserInactive)
	}
	_, err := f.useCase.Token(t.Context(), refreshWith(grant.RefreshToken))
	wantOAuthError(t, err, oauthDomain.CodeInvalidGrant)
}

func TestUseCase_StoreFailureIsNotARefusal(t *testing.T) {
	f := newFixture(t)
	grant := f.grant(t)
	code := f.code(t)
	f.store.FailWith(errors.New("redis: connection refused"))

	// An outage must never look like bad credentials: clients would throw away good tokens.
	if _, err := f.useCase.Authenticate(t.Context(), grant.AccessToken); err == nil || session.IsCredentialError(err) {
		t.Errorf("Authenticate() error = %v, want a failure that is not about credentials", err)
	}
	for name, request := range map[string]TokenParams{"code": exchange(code), "refresh": refreshWith(grant.RefreshToken)} {
		_, err := f.useCase.Token(t.Context(), request)
		if _, refused := errors.AsType[*oauthDomain.Error](err); err == nil || refused {
			t.Errorf("Token(%s) error = %v, want a failure that is not a protocol refusal", name, err)
		}
	}
}

func TestConfig_Validate(t *testing.T) {
	tests := []struct {
		name         string
		issuer       string
		requireHTTPS bool
		wantErr      bool
	}{
		{"https origin", "https://api.example.com", true, false},
		{"https origin with a port", "https://api.example.com:8443", true, false},
		{"plain http in development", "http://localhost:8080", false, false},
		{"plain http where https is required", "http://localhost:8080", true, true},
		{"empty", "", false, true},
		{"trailing slash", "https://api.example.com/", false, true},
		{"path", "https://api.example.com/api", false, true},
		{"query", "https://api.example.com?x=1", false, true},
		{"no scheme", "api.example.com", false, true},
		{"another scheme", "ftp://api.example.com", false, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Config{Issuer: tt.issuer, Resource: tt.issuer + "/mcp"}.Validate(tt.requireHTTPS)
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}

	if err := (Config{Issuer: "https://api.example.com", Resource: "https://other.example.com/mcp"}).Validate(true); err == nil {
		t.Errorf("Validate() accepted a resource outside the issuer")
	}
}
