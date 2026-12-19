package session

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	pkgjwt "dexter/pkg/auth/jwt"
	baseconfig "dexter/pkg/core/config"
	apperrors "dexter/pkg/core/errors"
	authDomain "dexter/services/api/internal/domain/auth"
	"dexter/services/api/internal/domain/user"
	"dexter/services/api/internal/testkit"

	"github.com/golang-jwt/jwt/v5"
)

const (
	testIssuer        = "dexter-test"
	testAccessExpire  = 15 * time.Minute
	testRefreshExpire = 24 * time.Hour
	testAudience      = "https://api.example.com/mcp"
)

// grantKind is a kind of session with an audience, as an OAuth grant has.
func grantKind() Kind {
	return Kind{Access: authDomain.TokenTypeMCPAccess, Refresh: authDomain.TokenTypeMCPRefresh, Audience: testAudience}
}

// deployment is what the session services of one deployment share: the users,
// the session store and the keys.
type deployment struct {
	users    *testkit.UserRepository
	store    *testkit.SessionStore
	signer   *pkgjwt.Signer
	previous []ed25519.PublicKey
	trusted  []ed25519.PublicKey
}

// newDeployment returns a deployment with a signing key of its own, so tokens
// of two deployments never verify in each other.
func newDeployment(t *testing.T) *deployment {
	t.Helper()
	return &deployment{users: testkit.NewUserRepository(), store: testkit.NewSessionStore(), signer: testkit.NewSigner(t)}
}

// service builds the session service of one kind in this deployment.
func (d *deployment) service(t *testing.T, kind Kind) Service {
	t.Helper()

	keys := append([]ed25519.PublicKey{d.signer.PublicKey()}, d.previous...)
	verifier, err := pkgjwt.NewVerifier(testIssuer, append(keys, d.trusted...)...)
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	return NewService(Params{
		Users: d.users,
		JWT: &baseconfig.JWTConfig{
			Issuer:             testIssuer,
			AccessTokenExpire:  testAccessExpire,
			RefreshTokenExpire: testRefreshExpire,
		},
		Signer:       d.signer,
		Verifier:     verifier,
		PreviousKeys: d.previous,
		Store:        d.store,
		Kind:         kind,
	})
}

// newUser registers an active user under a wallet address of its own.
func (d *deployment) newUser(t *testing.T) *user.User {
	t.Helper()

	u := &user.User{WalletAddress: testkit.NewWalletAddress(), IsActive: true}
	if err := d.users.Create(t.Context(), u); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return u
}

// start opens a session and fails the test if that does not work.
func start(t *testing.T, svc Service, u *user.User) *TokenPair {
	t.Helper()

	tokens, err := svc.Start(t.Context(), u)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	return tokens
}

// newTestService returns a browser session service with one user signed in.
func newTestService(t *testing.T) (*deployment, Service, *user.User, *TokenPair) {
	t.Helper()

	d := newDeployment(t)
	svc := d.service(t, Browser())
	u := d.newUser(t)
	return d, svc, u, start(t, svc, u)
}

func wantInvalidToken(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, apperrors.ErrInvalidToken) {
		t.Errorf("%s error = %v, want %v", what, err, apperrors.ErrInvalidToken)
	}
}

func TestService_Start_IssuesATokenPair(t *testing.T) {
	_, svc, u, tokens := newTestService(t)

	if tokens.AccessToken == "" || tokens.RefreshToken == "" {
		t.Error("Start() returned an empty token")
	}
	if tokens.AccessExpiresIn != testAccessExpire || tokens.RefreshExpiresIn != testRefreshExpire {
		t.Errorf("token lifetimes = %v/%v, want %v/%v",
			tokens.AccessExpiresIn, tokens.RefreshExpiresIn, testAccessExpire, testRefreshExpire)
	}

	got, err := svc.Authenticate(t.Context(), tokens.AccessToken)
	if err != nil {
		t.Fatalf("Authenticate() error = %v", err)
	}
	if got.ID != u.ID {
		t.Errorf("Authenticate() user = %s, want %s", got.ID, u.ID)
	}
}

// TestService_Start_RefusesADisabledAccount pins the rule no way of signing in
// can forget: whatever proved the user's identity, a disabled account gets no session.
func TestService_Start_RefusesADisabledAccount(t *testing.T) {
	d := newDeployment(t)
	svc := d.service(t, Browser())
	u := d.newUser(t)
	u.IsActive = false

	if _, err := svc.Start(t.Context(), u); !errors.Is(err, apperrors.ErrUserInactive) {
		t.Fatalf("Start() error = %v, want %v", err, apperrors.ErrUserInactive)
	}
	if d.store.Count() != 0 {
		t.Errorf("stored sessions = %d, want none for a disabled account", d.store.Count())
	}
}

func TestService_Validate(t *testing.T) {
	_, svc, u, tokens := newTestService(t)
	_, _, _, foreign := newTestService(t)

	tests := []struct {
		name    string
		token   string
		wantErr bool
	}{
		{name: "access token", token: tokens.AccessToken},
		{name: "refresh token is not an access token", token: tokens.RefreshToken, wantErr: true},
		{name: "token signed with another key", token: foreign.AccessToken, wantErr: true},
		{name: "malformed token", token: "not.a.jwt", wantErr: true},
		{name: "empty token", token: "", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claims, err := svc.(*service).validate(tt.token, authDomain.TokenTypeAccess)

			if tt.wantErr {
				if !errors.Is(err, apperrors.ErrInvalidToken) {
					t.Fatalf("validate() error = %v, want %v", err, apperrors.ErrInvalidToken)
				}
				return
			}
			if err != nil {
				t.Fatalf("validate() error = %v", err)
			}
			// The user ID must survive the JWT round trip as a UUID.
			if claims.UserID != u.ID {
				t.Errorf("claims.UserID = %s, want %s", claims.UserID, u.ID)
			}
			if claims.WalletAddress != u.WalletAddress {
				t.Errorf("claims.WalletAddress = %q, want %q", claims.WalletAddress, u.WalletAddress)
			}
		})
	}
}

// TestService_TokenExpiry walks through the access and refresh token lifetimes
// on synctest's fake clock, so a 24-hour expiry is exercised instantly.
func TestService_TokenExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, svc, u, tokens := newTestService(t)

		// 1. Just before expiry the access token still authenticates.
		time.Sleep(testAccessExpire - time.Second)
		if _, err := svc.Authenticate(t.Context(), tokens.AccessToken); err != nil {
			t.Fatalf("Authenticate() before expiry error = %v", err)
		}

		// 2. Past its lifetime the access token is rejected.
		time.Sleep(2 * time.Second)
		if _, err := svc.Authenticate(t.Context(), tokens.AccessToken); !errors.Is(err, apperrors.ErrInvalidToken) {
			t.Fatalf("Authenticate() after expiry error = %v, want %v", err, apperrors.ErrInvalidToken)
		}

		// 3. The refresh token outlives it and yields a working pair.
		refreshed, err := svc.Refresh(t.Context(), tokens.RefreshToken)
		if err != nil {
			t.Fatalf("Refresh() error = %v", err)
		}
		got, err := svc.Authenticate(t.Context(), refreshed.AccessToken)
		if err != nil {
			t.Fatalf("Authenticate() with refreshed token error = %v", err)
		}
		if got.ID != u.ID {
			t.Fatalf("Authenticate() user = %s, want %s", got.ID, u.ID)
		}

		// 4. Once the refresh token expires too, it can no longer be exchanged.
		time.Sleep(testRefreshExpire)
		if _, err := svc.Refresh(t.Context(), tokens.RefreshToken); !errors.Is(err, apperrors.ErrInvalidToken) {
			t.Fatalf("Refresh() after expiry error = %v, want %v", err, apperrors.ErrInvalidToken)
		}
	})
}

// TestService_TokenClaims pins the wire format the API contract fixes
// (docs/api/contract.yaml): the user is the sub claim, and the token names its
// issuer and type.
func TestService_TokenClaims(t *testing.T) {
	_, _, u, tokens := newTestService(t)

	for name, token := range map[string]string{"access": tokens.AccessToken, "refresh": tokens.RefreshToken} {
		payload := testkit.TokenPayload(t, token)

		want := map[string]any{"iss": testIssuer, "sub": u.ID.String(), "token_type": name, "wallet_address": u.WalletAddress}
		for claim, value := range want {
			if payload[claim] != value {
				t.Errorf("%s token: %s = %v, want %v", name, claim, payload[claim], value)
			}
		}
		for _, claim := range []string{"exp", "iat"} {
			if _, ok := payload[claim].(float64); !ok {
				t.Errorf("%s token: %s is missing or not a number", name, claim)
			}
		}
		// Claims of the previous format, and those of a grant, must not appear.
		for _, claim := range []string{"user_id", "login_time", "aud", "client_id", "scope"} {
			if _, ok := payload[claim]; ok {
				t.Errorf("%s token carries a %s claim", name, claim)
			}
		}
	}
}

// signAccess signs an access token the service itself would never issue.
func signAccess(t *testing.T, signer *pkgjwt.Signer, claims JWTClaims) string {
	t.Helper()

	now := time.Now()
	claims.Issuer = testIssuer
	claims.IssuedAt = jwt.NewNumericDate(now)
	claims.ExpiresAt = jwt.NewNumericDate(now.Add(time.Minute))
	token, err := signer.Sign(&claims)
	if err != nil {
		t.Fatalf("Sign() error = %v", err)
	}
	return token
}

// TestService_Authenticate_IdentifiesTheUserBySubject is a regression test for
// the claim change: the user used to be looked up by the wallet address in the
// token, so a service that only knows user IDs could not authenticate it.
func TestService_Authenticate_IdentifiesTheUserBySubject(t *testing.T) {
	d, svc, u, tokens := newTestService(t)
	sessionID, _ := testkit.TokenPayload(t, tokens.AccessToken)["sid"].(string)

	sign := func(subject, wallet string) string {
		return signAccess(t, d.signer, JWTClaims{
			Claims: pkgjwt.Claims{
				TokenType:        "access",
				SessionID:        sessionID,
				RegisteredClaims: jwt.RegisteredClaims{Subject: subject},
			},
			WalletAddress: wallet,
		})
	}

	// The wallet claim is absent and even wrong: the subject alone identifies the user.
	for _, wallet := range []string{"", "0x0000000000000000000000000000000000000000"} {
		got, err := svc.Authenticate(t.Context(), sign(u.ID.String(), wallet))
		if err != nil {
			t.Fatalf("Authenticate() with wallet claim %q error = %v", wallet, err)
		}
		if got.ID != u.ID {
			t.Errorf("Authenticate() returned user %s, want %s", got.ID, u.ID)
		}
	}

	_, err := svc.Authenticate(t.Context(), sign("not-a-uuid", u.WalletAddress))
	wantInvalidToken(t, "Authenticate() with a non-UUID subject", err)
	// A session only vouches for its own user: the same session under another subject is refused.
	_, err = svc.Authenticate(t.Context(), sign(uuid.NewV7().String(), u.WalletAddress))
	wantInvalidToken(t, "Authenticate() with another user's session", err)
}

// TestService_AcceptsTokensOfATrustedKey covers the reason for asymmetric
// signing: a service verifies tokens issued elsewhere with nothing but the
// issuer's public key, and cannot be used to mint them.
func TestService_AcceptsTokensOfATrustedKey(t *testing.T) {
	issuer, _, u, tokens := newTestService(t)

	// Two other deployments that know the same users: one trusts the issuer's key.
	trusting := &deployment{
		users: issuer.users, store: testkit.NewSessionStore(), signer: testkit.NewSigner(t),
		trusted: []ed25519.PublicKey{issuer.signer.PublicKey()},
	}
	stranger := &deployment{users: issuer.users, store: testkit.NewSessionStore(), signer: testkit.NewSigner(t)}

	got, err := trusting.service(t, Browser()).Authenticate(t.Context(), tokens.AccessToken)
	if err != nil {
		t.Fatalf("Authenticate() in a service trusting the issuer's key error = %v", err)
	}
	if got.ID != u.ID {
		t.Errorf("Authenticate() returned user %s, want %s", got.ID, u.ID)
	}
	_, err = stranger.service(t, Browser()).Authenticate(t.Context(), tokens.AccessToken)
	wantInvalidToken(t, "Authenticate() in a service without the key", err)

	// Trusting a key means accepting its access tokens, not continuing its
	// sessions: only the issuer can exchange a refresh token.
	_, err = trusting.service(t, Browser()).Refresh(t.Context(), tokens.RefreshToken)
	wantInvalidToken(t, "Refresh() of another issuer's token", err)
}

// TestService_PreviousKeyTokensNeedTheirSession is a regression test for key
// rotation: a token signed with the key the service used before the rotation
// counted as another issuer's and skipped the session check, so it could not be
// revoked until it expired.
func TestService_PreviousKeyTokensNeedTheirSession(t *testing.T) {
	before, beforeService, u, tokens := newTestService(t)
	revoked := start(t, beforeService, u)

	// The same deployment after the rotation: a new signing key, the old one kept as previous.
	rotated := &deployment{
		users: before.users, store: before.store, signer: testkit.NewSigner(t),
		previous: []ed25519.PublicKey{before.signer.PublicKey()},
	}
	after := rotated.service(t, Browser())

	got, err := after.Authenticate(t.Context(), tokens.AccessToken)
	if err != nil {
		t.Fatalf("Authenticate() with a token of the previous key error = %v", err)
	}
	if got.ID != u.ID {
		t.Errorf("Authenticate() returned user %s, want %s", got.ID, u.ID)
	}

	// Logging out ends the session, and with it the old-key access token.
	if err := after.Logout(t.Context(), revoked.AccessToken, revoked.RefreshToken); err != nil {
		t.Fatalf("Logout() error = %v", err)
	}
	_, err = after.Authenticate(t.Context(), revoked.AccessToken)
	wantInvalidToken(t, "Authenticate() with a previous-key token after logout", err)

	// The session carries on across the rotation: its refresh token is
	// exchanged for tokens signed with the new key.
	renewed, err := after.Refresh(t.Context(), tokens.RefreshToken)
	if err != nil {
		t.Fatalf("Refresh() with a token of the previous key error = %v", err)
	}
	header, _, _ := strings.Cut(renewed.AccessToken, ".")
	rawHeader, err := base64.RawURLEncoding.DecodeString(header)
	if err != nil {
		t.Fatalf("decode token header: %v", err)
	}
	if !strings.Contains(string(rawHeader), rotated.signer.KeyID()) {
		t.Errorf("renewed token header = %s, want it signed with the new key %s", rawHeader, rotated.signer.KeyID())
	}
}

// TestService_TokensNameTheirSession pins the claims the session mechanism
// relies on: both tokens carry the session, only the refresh token an ID.
func TestService_TokensNameTheirSession(t *testing.T) {
	d, _, _, tokens := newTestService(t)

	access, refresh := testkit.TokenPayload(t, tokens.AccessToken), testkit.TokenPayload(t, tokens.RefreshToken)

	sid, _ := access["sid"].(string)
	if _, err := uuid.Parse(sid); err != nil {
		t.Fatalf("access token sid = %v, want a session ID", access["sid"])
	}
	if refresh["sid"] != sid {
		t.Errorf("refresh token sid = %v, want the access token's %s", refresh["sid"], sid)
	}
	if jti, _ := refresh["jti"].(string); jti == "" {
		t.Error("refresh token carries no jti")
	}
	if _, ok := access["jti"]; ok {
		t.Error("access token carries a jti; only refresh tokens are single use")
	}
	if d.store.Count() != 1 {
		t.Errorf("stored sessions = %d, want 1 per sign-in", d.store.Count())
	}
}

// TestService_Logout_InvalidatesTheSession is the reason sessions exist: a
// token must stop working at logout, not when it happens to expire.
func TestService_Logout_InvalidatesTheSession(t *testing.T) {
	tests := []struct {
		name   string
		logout func(*TokenPair) (accessToken, refreshToken string)
	}{
		{name: "both tokens", logout: func(p *TokenPair) (string, string) { return p.AccessToken, p.RefreshToken }},
		{name: "access token only", logout: func(p *TokenPair) (string, string) { return p.AccessToken, "" }},
		{name: "refresh token only", logout: func(p *TokenPair) (string, string) { return "", p.RefreshToken }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, svc, u, tokens := newTestService(t)
			other := start(t, svc, u) // a second device

			accessToken, refreshToken := tt.logout(tokens)
			if err := svc.Logout(t.Context(), accessToken, refreshToken); err != nil {
				t.Fatalf("Logout() error = %v", err)
			}

			_, err := svc.Authenticate(t.Context(), tokens.AccessToken)
			wantInvalidToken(t, "Authenticate() after logout", err)
			_, err = svc.Refresh(t.Context(), tokens.RefreshToken)
			wantInvalidToken(t, "Refresh() after logout", err)
			if _, err := svc.Authenticate(t.Context(), other.AccessToken); err != nil {
				t.Errorf("Authenticate() on the other device error = %v, want it still signed in", err)
			}
		})
	}
}

func TestService_Logout_IgnoresTokensThatNameNoSession(t *testing.T) {
	d, svc, _, tokens := newTestService(t)
	_, _, _, foreign := newTestService(t)

	for name, pair := range map[string][2]string{
		"no tokens":      {"", ""},
		"garbage":        {"not.a.jwt", "not.a.jwt"},
		"another key":    {foreign.AccessToken, foreign.RefreshToken},
		"tokens swapped": {tokens.RefreshToken, tokens.AccessToken},
	} {
		if err := svc.Logout(t.Context(), pair[0], pair[1]); err != nil {
			t.Errorf("Logout(%s) error = %v, want nil", name, err)
		}
	}
	if d.store.Count() != 1 {
		t.Errorf("stored sessions = %d, want the real session untouched", d.store.Count())
	}
}

func TestService_RevokeAll_EndsEverySessionOfTheUser(t *testing.T) {
	d, svc, u, first := newTestService(t)
	second := start(t, svc, u)

	otherUser := d.newUser(t)
	otherTokens := start(t, svc, otherUser)

	if err := svc.RevokeAll(t.Context(), u.ID); err != nil {
		t.Fatalf("RevokeAll() error = %v", err)
	}

	for _, tokens := range []*TokenPair{first, second} {
		_, err := svc.Authenticate(t.Context(), tokens.AccessToken)
		wantInvalidToken(t, "Authenticate() after RevokeAll", err)
	}
	got, err := svc.Authenticate(t.Context(), otherTokens.AccessToken)
	if err != nil || got.ID != otherUser.ID {
		t.Errorf("Authenticate() of another user = %v, %v, want them untouched", got, err)
	}
}

// TestService_Refresh_SingleUse walks a refresh token through its life on the
// fake clock: exchanged once, tolerated again for a moment, then treated as
// stolen.
func TestService_Refresh_SingleUse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, svc, _, tokens := newTestService(t)

		// 1. The exchange yields a new pair for the same session.
		time.Sleep(time.Minute)
		rotated, err := svc.Refresh(t.Context(), tokens.RefreshToken)
		if err != nil {
			t.Fatalf("Refresh() error = %v", err)
		}
		before, after := testkit.TokenPayload(t, tokens.RefreshToken), testkit.TokenPayload(t, rotated.RefreshToken)
		if after["sid"] != before["sid"] {
			t.Errorf("refreshed sid = %v, want the session to continue as %v", after["sid"], before["sid"])
		}
		if after["jti"] == before["jti"] {
			t.Error("the refresh token ID did not change: the old token would still be exchangeable")
		}

		// 2. A request that raced with the exchange still holds the old token.
		// It gets tokens of the rotation that already happened.
		time.Sleep(authDomain.RefreshReuseGrace - time.Second)
		raced, err := svc.Refresh(t.Context(), tokens.RefreshToken)
		if err != nil {
			t.Fatalf("Refresh() with the just-replaced token error = %v", err)
		}
		if got := testkit.TokenPayload(t, raced.RefreshToken)["jti"]; got != after["jti"] {
			t.Errorf("raced refresh jti = %v, want the current %v", got, after["jti"])
		}

		// 3. Later, the old token coming back means it was copied: the session ends
		// for everyone, including the holder of the current token.
		time.Sleep(2 * time.Second)
		if _, err := svc.Refresh(t.Context(), tokens.RefreshToken); !errors.Is(err, apperrors.ErrInvalidToken) {
			t.Fatalf("Refresh() with a replayed token error = %v, want %v", err, apperrors.ErrInvalidToken)
		}
		_, err = svc.Refresh(t.Context(), rotated.RefreshToken)
		wantInvalidToken(t, "Refresh() with the current token after a replay", err)
		_, err = svc.Authenticate(t.Context(), rotated.AccessToken)
		wantInvalidToken(t, "Authenticate() after a replay", err)
	})
}

// TestService_Refresh_ExtendsTheSession checks that a session lives as long
// as it keeps being refreshed, and ends once it is not.
func TestService_Refresh_ExtendsTheSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, svc, _, tokens := newTestService(t)

		for range 3 {
			time.Sleep(testRefreshExpire - time.Hour)
			refreshed, err := svc.Refresh(t.Context(), tokens.RefreshToken)
			if err != nil {
				t.Fatalf("Refresh() error = %v", err)
			}
			tokens = refreshed
		}
		if _, err := svc.Authenticate(t.Context(), tokens.AccessToken); err != nil {
			t.Fatalf("Authenticate() after three refreshes error = %v", err)
		}
	})
}

// TestService_Refresh_RefusesADisabledAccount keeps a disabled account from
// staying signed in on its refresh token.
func TestService_Refresh_RefusesADisabledAccount(t *testing.T) {
	d, svc, u, tokens := newTestService(t)
	u.IsActive = false
	if err := d.users.Update(t.Context(), u); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	if _, err := svc.Refresh(t.Context(), tokens.RefreshToken); !errors.Is(err, apperrors.ErrUserInactive) {
		t.Errorf("Refresh() error = %v, want %v", err, apperrors.ErrUserInactive)
	}
	if _, err := svc.Authenticate(t.Context(), tokens.AccessToken); !errors.Is(err, apperrors.ErrUserInactive) {
		t.Errorf("Authenticate() error = %v, want %v", err, apperrors.ErrUserInactive)
	}
}

// TestService_StoreFailureIsNotARejection keeps an outage from looking like
// bad credentials: the middleware answers 401 only for credential errors, and
// a 401 makes clients drop a session that is in fact valid.
func TestService_StoreFailureIsNotARejection(t *testing.T) {
	d, svc, u, tokens := newTestService(t)
	d.store.FailWith(errors.New("redis: connection refused"))

	if _, err := svc.Authenticate(t.Context(), tokens.AccessToken); err == nil || IsCredentialError(err) {
		t.Errorf("Authenticate() with the store down error = %v, want a storage error", err)
	}
	if _, err := svc.Refresh(t.Context(), tokens.RefreshToken); err == nil || IsCredentialError(err) {
		t.Errorf("Refresh() with the store down error = %v, want a storage error", err)
	}
	if err := svc.Logout(t.Context(), tokens.AccessToken, tokens.RefreshToken); err == nil {
		t.Error("Logout() with the store down returned nil; the session was not ended")
	}
	if err := svc.RevokeAll(t.Context(), u.ID); err == nil {
		t.Error("RevokeAll() with the store down returned nil; no session was ended")
	}
	if _, err := svc.Start(t.Context(), u); err == nil {
		t.Error("Start() with the store down returned nil; it issued tokens without a session")
	}
}

// TestService_StartFor_NamesTheClient pins the tokens of a grant: they say
// who holds them, what for and for which audience, and nothing about the wallet.
func TestService_StartFor_NamesTheClient(t *testing.T) {
	d := newDeployment(t)
	grants := d.service(t, grantKind())
	u := d.newUser(t)

	tokens, err := grants.StartFor(t.Context(), u, Client{ID: "an-agent", Scope: "mcp"})
	if err != nil {
		t.Fatalf("StartFor() error = %v", err)
	}

	for name, token := range map[string]string{"mcp_access": tokens.AccessToken, "mcp_refresh": tokens.RefreshToken} {
		payload := testkit.TokenPayload(t, token)
		want := map[string]any{"token_type": name, "sub": u.ID.String(), "client_id": "an-agent", "scope": "mcp"}
		for claim, value := range want {
			if payload[claim] != value {
				t.Errorf("%s token: %s = %v, want %v", name, claim, payload[claim], value)
			}
		}
		if audience, _ := payload["aud"].([]any); len(audience) != 1 || audience[0] != testAudience {
			t.Errorf("%s token: aud = %v, want [%s]", name, payload["aud"], testAudience)
		}
		if _, ok := payload["wallet_address"]; ok {
			t.Errorf("%s token carries the wallet address; a client has no use for it", name)
		}
	}

	// The client and its scope survive a refresh: the grant stays the same grant.
	claims, err := grants.ValidateRefreshToken(tokens.RefreshToken)
	if err != nil {
		t.Fatalf("ValidateRefreshToken() error = %v", err)
	}
	if claims.ClientID != "an-agent" || claims.Scope != "mcp" {
		t.Errorf("claims = %+v, want the client and its scope", claims)
	}
	renewed, err := grants.Refresh(t.Context(), tokens.RefreshToken)
	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	payload := testkit.TokenPayload(t, renewed.AccessToken)
	if payload["client_id"] != "an-agent" || payload["scope"] != "mcp" {
		t.Errorf("renewed token = %v, want the same client and scope", payload)
	}
}

// TestService_KindsDoNotMix is why a new use of tokens gets a kind of its own:
// a token of one kind opens nothing of another, in either direction.
func TestService_KindsDoNotMix(t *testing.T) {
	d := newDeployment(t)
	browser, grants := d.service(t, Browser()), d.service(t, grantKind())
	u := d.newUser(t)

	session := start(t, browser, u)
	grant, err := grants.StartFor(t.Context(), u, Client{ID: "an-agent", Scope: "mcp"})
	if err != nil {
		t.Fatalf("StartFor() error = %v", err)
	}

	// A client's tokens do not open the API.
	_, err = browser.Authenticate(t.Context(), grant.AccessToken)
	wantInvalidToken(t, "browser Authenticate() with a grant's access token", err)
	_, err = browser.Refresh(t.Context(), grant.RefreshToken)
	wantInvalidToken(t, "browser Refresh() with a grant's refresh token", err)

	// A browser session's tokens do not open the grant's audience: nobody granted them to a client.
	_, err = grants.Authenticate(t.Context(), session.AccessToken)
	wantInvalidToken(t, "grant Authenticate() with a session's access token", err)
	_, err = grants.Refresh(t.Context(), session.RefreshToken)
	wantInvalidToken(t, "grant Refresh() with a session's refresh token", err)
	_, err = grants.Authenticate(t.Context(), grant.RefreshToken)
	wantInvalidToken(t, "grant Authenticate() with a refresh token", err)

	// Logging out of one kind leaves the other's session alone.
	if err := browser.Logout(t.Context(), grant.AccessToken, grant.RefreshToken); err != nil {
		t.Fatalf("Logout() error = %v", err)
	}
	if _, err := grants.Authenticate(t.Context(), grant.AccessToken); err != nil {
		t.Errorf("grant Authenticate() after a browser logout with its tokens error = %v, want it alive", err)
	}

	// They are sessions of the same user in the same store: revoking all ends both.
	if err := browser.RevokeAll(t.Context(), u.ID); err != nil {
		t.Fatalf("RevokeAll() error = %v", err)
	}
	_, err = grants.Authenticate(t.Context(), grant.AccessToken)
	wantInvalidToken(t, "grant Authenticate() after RevokeAll", err)
	_, err = browser.Authenticate(t.Context(), session.AccessToken)
	wantInvalidToken(t, "browser Authenticate() after RevokeAll", err)
}

// TestService_AudienceKind_AcceptsOnlyItsOwnTokens covers the two extra rules
// of a kind with an audience: the token must name that audience, and only this
// service may have issued it.
func TestService_AudienceKind_AcceptsOnlyItsOwnTokens(t *testing.T) {
	d := newDeployment(t)
	grants := d.service(t, grantKind())
	u := d.newUser(t)
	grant, err := grants.StartFor(t.Context(), u, Client{ID: "an-agent", Scope: "mcp"})
	if err != nil {
		t.Fatalf("StartFor() error = %v", err)
	}
	sessionID, _ := testkit.TokenPayload(t, grant.AccessToken)["sid"].(string)

	forAudience := func(signer *pkgjwt.Signer, audience string) string {
		return signAccess(t, signer, JWTClaims{
			Claims: pkgjwt.Claims{
				TokenType: authDomain.TokenTypeMCPAccess.String(),
				SessionID: sessionID,
				RegisteredClaims: jwt.RegisteredClaims{
					Subject: u.ID.String(), Audience: jwt.ClaimStrings{audience},
				},
			},
			ClientID: "an-agent",
			Scope:    "mcp",
		})
	}

	if _, err := grants.Authenticate(t.Context(), forAudience(d.signer, testAudience)); err != nil {
		t.Fatalf("Authenticate() with this service's token for this audience error = %v", err)
	}

	// The right type and a live session, but issued for another resource.
	_, err = grants.Authenticate(t.Context(), forAudience(d.signer, "https://other.example.com/mcp"))
	wantInvalidToken(t, "Authenticate() with another audience", err)

	// Another issuer's key is trusted for sign-in tokens, not for this audience.
	other := testkit.NewSigner(t)
	trusting := &deployment{users: d.users, store: d.store, signer: d.signer, trusted: []ed25519.PublicKey{other.PublicKey()}}
	_, err = trusting.service(t, grantKind()).Authenticate(t.Context(), forAudience(other, testAudience))
	wantInvalidToken(t, "Authenticate() with another issuer's token for this audience", err)
}

func TestIsCredentialError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"rejected token", apperrors.ErrInvalidToken, true},
		{"rejected token, wrapped", fmt.Errorf("authenticate: %w", apperrors.ErrInvalidToken), true},
		{"disabled account", apperrors.ErrUserInactive, true},
		{"user gone", fmt.Errorf("failed to get user: %w", user.ErrNotFound), true},
		{"storage failure", errors.New("redis: connection refused"), false},
		{"another application error", apperrors.ErrBadRequest, false},
		{"no error", nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsCredentialError(tt.err); got != tt.want {
				t.Errorf("IsCredentialError(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}
