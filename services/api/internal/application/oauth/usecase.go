// Package oauth makes this service the OAuth 2.1 authorization server of its
// own MCP endpoint: a signed-in user grants an MCP client access, and the
// client trades the grant for tokens.
//
// A grant is a session of the user, opened through application/session like
// every sign-in, of a kind of its own (see SessionKind): its tokens open the
// MCP endpoint and nothing else, and ending the user's sessions ends it.
package oauth

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"uuid"

	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/core/logger"
	"dexter/services/api/internal/application/session"
	authDomain "dexter/services/api/internal/domain/auth"
	oauthDomain "dexter/services/api/internal/domain/oauth"
	"dexter/services/api/internal/domain/user"

	"go.uber.org/zap"
)

// Config places this service on the network as an OAuth authorization
// server.
type Config struct {
	// Issuer is the public base URL of this API. It identifies the
	// authorization server and is the base of every URL it publishes, so it
	// carries no path, query or fragment.
	Issuer string
	// Resource identifies what tokens are issued for: the URL of the MCP
	// endpoint (RFC 8707). A token names it in "aud" and opens nothing else.
	Resource string
}

// Validate reports the first setting the flow could not work with. Outside
// development the issuer must be HTTPS: authorization codes and tokens travel
// over it.
func (c Config) Validate(requireHTTPS bool) error {
	issuer, err := url.Parse(c.Issuer)
	switch {
	case c.Issuer == "":
		return errors.New("issuer is required")
	case err != nil || issuer.Host == "":
		return errors.New("issuer must be an absolute URL")
	case issuer.Scheme != "https" && issuer.Scheme != "http":
		return errors.New("issuer must be an http(s) URL")
	case issuer.Path != "" || issuer.RawQuery != "" || issuer.Fragment != "" || issuer.User != nil:
		return errors.New("issuer is a bare origin: no path, query, fragment or credentials, and no trailing slash")
	case issuer.Scheme != "https" && requireHTTPS:
		return errors.New("issuer must use https")
	case !strings.HasPrefix(c.Resource, c.Issuer+"/"):
		return errors.New("resource must be a URL under the issuer")
	}
	return nil
}

// SessionKind is the kind of session a grant is: its tokens are of types of
// their own and name the MCP endpoint as their audience, so they open that
// endpoint and nothing else, and no other token opens it.
func SessionKind(cfg Config) session.Kind {
	return session.Kind{
		Access:   authDomain.TokenTypeMCPAccess,
		Refresh:  authDomain.TokenTypeMCPRefresh,
		Audience: cfg.Resource,
	}
}

// Grants is the session service as this use case needs it. It is implemented
// by the application/session service of SessionKind, which shares its store
// with the browser sessions: revoking a user's sessions revokes their grants.
type Grants interface {
	StartFor(ctx context.Context, userEntity *user.User, client session.Client) (*session.TokenPair, error)
	ValidateRefreshToken(refreshToken string) (*session.Claims, error)
	Refresh(ctx context.Context, refreshToken string) (*session.TokenPair, error)
	Authenticate(ctx context.Context, accessToken string) (*user.User, error)
}

// Params are the collaborators and settings of UseCase.
type Params struct {
	Users      user.Repository
	Clients    oauthDomain.ClientResolver
	Challenges authDomain.ChallengeStore
	Sessions   Grants
	Config     Config
}

// UseCase lets a signed-in user grant an MCP client access to the MCP
// endpoint (OAuth 2.1 authorization code flow with PKCE, public clients). It
// spans the user, session and OAuth client domains.
//
// The flow takes three requests. The client sends the user's browser to
// Authorize, which checks the request and remembers it; the user answers the
// consent page and Decide sends the browser back with a code; the client
// trades the code for tokens at Token. Everything remembered in between is
// kept in the challenge store and works once.
type UseCase struct {
	users      user.Repository
	clients    oauthDomain.ClientResolver
	challenges authDomain.ChallengeStore
	sessions   Grants
	cfg        Config
}

// NewUseCase creates the OAuth use case.
func NewUseCase(p Params) *UseCase {
	return &UseCase{
		users:      p.Users,
		clients:    p.Clients,
		challenges: p.Challenges,
		sessions:   p.Sessions,
		cfg:        p.Config,
	}
}

// AuthorizationParams are the parameters of an authorization request, exactly
// as the client sent them.
type AuthorizationParams struct {
	ResponseType        string
	ClientID            string
	RedirectURI         string
	CodeChallenge       string
	CodeChallengeMethod string
	State               string
	Scope               string
	Resource            string
}

// Consent is what the user is asked to decide.
type Consent struct {
	// RequestID names the stored request; the decision must quote it.
	RequestID string
	Client    *oauthDomain.Client
	// RedirectURI is where the browser goes after the decision.
	RedirectURI string
	Scope       string
}

// RedirectError is a refusal the client must be told about: the browser
// is sent back to the client's redirect URI with the error. It is only ever
// returned once that URI is known to belong to the client.
type RedirectError struct {
	// URL is the client's redirect URI with the error parameters added.
	URL string
	Err *oauthDomain.Error
}

// Error implements the error interface.
func (e *RedirectError) Error() string {
	return e.Err.Error()
}

// Unwrap returns the protocol error.
func (e *RedirectError) Unwrap() error {
	return e.Err
}

// Authorize checks an authorization request a signed-in user's browser brought
// and stores it until the user decides.
//
// It returns an *oauthDomain.Error when the request cannot even be answered to the
// client (no such client, or a redirect URI that is not the client's: the
// browser must not be sent there), an *RedirectError for any other
// refusal, and a plain error when the service itself failed.
func (uc *UseCase) Authorize(ctx context.Context, p AuthorizationParams, userID uuid.UUID) (*Consent, error) {
	// 1. Who is asking, and may the answer go where it asks? Until both are
	// settled nothing is sent to the redirect URI: it could be an attacker's.
	if p.ClientID == "" {
		return nil, oauthDomain.NewError(oauthDomain.CodeInvalidRequest, "client_id is required")
	}
	client, err := uc.clients.Resolve(ctx, p.ClientID)
	if err != nil {
		return nil, err
	}
	if !client.AllowsRedirect(p.RedirectURI) {
		return nil, oauthDomain.NewError(oauthDomain.CodeInvalidRequest, "redirect_uri is not registered for this client")
	}

	// 2. The rest of the request. From here on the client learns why it is refused.
	request := &oauthDomain.Request{
		ClientID:      client.ID,
		ClientName:    client.Name,
		RedirectURI:   p.RedirectURI,
		CodeChallenge: p.CodeChallenge,
		Scope:         oauthDomain.ScopeMCP,
		Resource:      uc.cfg.Resource,
		State:         p.State,
		UserID:        userID.String(),
	}
	if refusal := uc.checkRequest(p); refusal != nil {
		return nil, uc.redirectError(request, refusal)
	}

	// 3. Remember the request until the user answers the consent page. What
	// the user approves is what was checked here, not what a later request claims.
	requestID := rand.Text()
	if err := uc.put(ctx, oauthDomain.ChallengeRequest, requestID, request, oauthDomain.RequestTTL); err != nil {
		return nil, err
	}
	return &Consent{RequestID: requestID, Client: client, RedirectURI: p.RedirectURI, Scope: request.Scope}, nil
}

// checkRequest validates what an authorization request asks for.
func (uc *UseCase) checkRequest(p AuthorizationParams) *oauthDomain.Error {
	switch {
	case p.ResponseType != oauthDomain.ResponseTypeCode:
		return oauthDomain.NewError(oauthDomain.CodeUnsupportedResponseType, "response_type must be code")
	case p.CodeChallengeMethod != oauthDomain.ChallengeMethodS256:
		return oauthDomain.NewError(oauthDomain.CodeInvalidRequest, "code_challenge_method must be S256")
	case !oauthDomain.ValidChallenge(p.CodeChallenge):
		return oauthDomain.NewError(oauthDomain.CodeInvalidRequest, "code_challenge must be an S256 challenge")
	case !scopeGranted(p.Scope):
		return oauthDomain.NewError(oauthDomain.CodeInvalidScope, "the only scope is "+oauthDomain.ScopeMCP)
	case p.Resource != "" && p.Resource != uc.cfg.Resource:
		return oauthDomain.NewError(oauthDomain.CodeInvalidTarget, "resource must be "+uc.cfg.Resource)
	}
	return nil
}

// scopeGranted reports whether a requested scope asks for nothing beyond the
// one scope there is. Asking for none means asking for that one.
func scopeGranted(requested string) bool {
	return !slices.ContainsFunc(strings.Fields(requested), func(scope string) bool {
		return scope != oauthDomain.ScopeMCP
	})
}

// Decide records the user's answer to the consent page and returns where to
// send the browser: back to the client, with an authorization code or with
// the refusal.
//
// It returns an *oauthDomain.Error when there is nothing to decide: the request
// expired, was already answered, or was put to another user.
func (uc *UseCase) Decide(ctx context.Context, requestID string, userID uuid.UUID, approve bool) (string, error) {
	expired := oauthDomain.NewError(oauthDomain.CodeInvalidRequest,
		"this authorization request expired or was already answered; start again from the application")

	// 1. Take the request: a consent page can be answered once.
	request, err := uc.take(ctx, oauthDomain.ChallengeRequest, requestID)
	if errors.Is(err, authDomain.ErrChallengeNotFound) {
		return "", expired
	}
	if err != nil {
		return "", err
	}

	// 2. Only the user it was put to may answer it.
	if request.UserID != userID.String() {
		return "", expired
	}

	if !approve {
		return uc.redirectError(request, oauthDomain.NewError(oauthDomain.CodeAccessDenied, "the user denied the request")).URL, nil
	}

	// 3. Hand out the code the client trades for tokens. It stands for the
	// request as it was approved.
	code := rand.Text()
	if err := uc.put(ctx, oauthDomain.ChallengeCode, code, request, oauthDomain.CodeTTL); err != nil {
		return "", err
	}
	logger.Ctx(ctx).Info("OAuth client authorized",
		zap.String("user_id", request.UserID), zap.String("client_id", request.ClientID))
	return uc.redirectURL(request, url.Values{"code": {code}}), nil
}

// TokenParams are the parameters of a token request, exactly as the client sent them.
type TokenParams struct {
	GrantType    string
	ClientID     string
	Code         string
	CodeVerifier string
	RedirectURI  string
	Resource     string
	RefreshToken string
}

// Tokens is what a token request is answered with.
type Tokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    time.Duration // access token lifetime
	Scope        string
}

// Token answers a token request: an authorization code or a refresh token is
// traded for a new token pair. A refusal is an *oauthDomain.Error.
func (uc *UseCase) Token(ctx context.Context, p TokenParams) (*Tokens, error) {
	if p.ClientID == "" {
		return nil, oauthDomain.NewError(oauthDomain.CodeInvalidRequest, "client_id is required")
	}
	switch p.GrantType {
	case oauthDomain.GrantAuthorizationCode:
		return uc.exchangeCode(ctx, p)
	case oauthDomain.GrantRefreshToken:
		return uc.refresh(ctx, p)
	}
	return nil, oauthDomain.NewError(oauthDomain.CodeUnsupportedGrantType, "grant_type must be authorization_code or refresh_token")
}

// exchangeCode trades an authorization code for the first tokens of a grant.
func (uc *UseCase) exchangeCode(ctx context.Context, p TokenParams) (*Tokens, error) {
	if p.Code == "" || p.CodeVerifier == "" || p.RedirectURI == "" {
		return nil, oauthDomain.NewError(oauthDomain.CodeInvalidRequest, "code, code_verifier and redirect_uri are required")
	}
	refused := oauthDomain.NewError(oauthDomain.CodeInvalidGrant, "the authorization code is invalid, expired or already used")

	// 1. The client must still be one this server accepts.
	if _, err := uc.clients.Resolve(ctx, p.ClientID); err != nil {
		return nil, err
	}

	// 2. Take the code. It is good for one attempt, right or wrong, so a code
	// that leaked cannot be tried against several verifiers.
	request, err := uc.take(ctx, oauthDomain.ChallengeCode, p.Code)
	if errors.Is(err, authDomain.ErrChallengeNotFound) {
		return nil, refused
	}
	if err != nil {
		return nil, err
	}

	// 3. It must come back from the client it was issued to, for the same
	// redirect URI and resource, with the secret only that client holds.
	if request.ClientID != p.ClientID || request.RedirectURI != p.RedirectURI {
		return nil, refused
	}
	if p.Resource != "" && p.Resource != request.Resource {
		return nil, oauthDomain.NewError(oauthDomain.CodeInvalidTarget, "resource must be "+request.Resource)
	}
	if !oauthDomain.VerifyChallenge(p.CodeVerifier, request.CodeChallenge) {
		return nil, refused
	}

	// 4. The user who approved must still be allowed in.
	userID, err := uuid.Parse(request.UserID)
	if err != nil {
		return nil, refused
	}
	userEntity, err := uc.activeUser(ctx, userID)
	if err != nil {
		return nil, grantRefusal(err, refused)
	}

	// 5. Open the grant: a session of the user whose tokens open the MCP
	// endpoint and nothing else.
	pair, err := uc.sessions.StartFor(ctx, userEntity, session.Client{ID: request.ClientID, Scope: request.Scope})
	if err != nil {
		return nil, grantRefusal(err, refused)
	}
	return grantTokens(pair, request.Scope), nil
}

// refresh trades a refresh token for the next token pair of its grant.
func (uc *UseCase) refresh(ctx context.Context, p TokenParams) (*Tokens, error) {
	if p.RefreshToken == "" {
		return nil, oauthDomain.NewError(oauthDomain.CodeInvalidRequest, "refresh_token is required")
	}
	refused := oauthDomain.NewError(oauthDomain.CodeInvalidGrant, "the refresh token is invalid, expired or already used")

	// 1. It must be a refresh token of a grant, presented by the client it was
	// issued to. This comes before the exchange: a request from the wrong
	// client must not use the token up.
	claims, err := uc.sessions.ValidateRefreshToken(p.RefreshToken)
	if err != nil || claims.ClientID != p.ClientID {
		return nil, refused
	}

	// 2. Exchange it. Refresh tokens are single use, under the same rules as a
	// browser session's, and a user who may no longer sign in gets no new ones.
	pair, err := uc.sessions.Refresh(ctx, p.RefreshToken)
	if err != nil {
		return nil, grantRefusal(err, refused)
	}
	return grantTokens(pair, claims.Scope), nil
}

// Authenticate returns the user an MCP client's access token acts for.
//
// The token must have been issued for the MCP endpoint, and its grant must
// still be alive, which is how revoking a user's sessions cuts clients off
// before their tokens expire. A browser session token is not accepted here:
// it was never granted to a client.
func (uc *UseCase) Authenticate(ctx context.Context, accessToken string) (*user.User, error) {
	return uc.sessions.Authenticate(ctx, accessToken)
}

// activeUser loads a user and ensures the account is active.
func (uc *UseCase) activeUser(ctx context.Context, userID uuid.UUID) (*user.User, error) {
	userEntity, err := uc.users.GetByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get user: %w", err)
	}
	if !userEntity.IsActive {
		return nil, apperrors.ErrUserInactive
	}
	return userEntity, nil
}

// grantRefusal turns "this user may not sign in" and "this token is no good"
// into the protocol's refusal, and lets failures of the service itself through
// as they are.
func grantRefusal(err error, refused *oauthDomain.Error) error {
	if session.IsCredentialError(err) {
		return refused
	}
	return err
}

// grantTokens shapes a token pair as a token response.
func grantTokens(pair *session.TokenPair, scope string) *Tokens {
	return &Tokens{
		AccessToken:  pair.AccessToken,
		RefreshToken: pair.RefreshToken,
		ExpiresIn:    pair.AccessExpiresIn,
		Scope:        scope,
	}
}

// redirectError builds the redirect that tells a client why it was refused.
func (uc *UseCase) redirectError(request *oauthDomain.Request, refusal *oauthDomain.Error) *RedirectError {
	params := url.Values{"error": {refusal.Code}, "error_description": {refusal.Description}}
	return &RedirectError{URL: uc.redirectURL(request, params), Err: refusal}
}

// redirectURL adds the answer to the client's redirect URI, together with the
// state it sent and this server's issuer. The issuer lets a client that talks
// to several authorization servers notice an answer from the wrong one
// (RFC 9207).
func (uc *UseCase) redirectURL(request *oauthDomain.Request, params url.Values) string {
	target, err := url.Parse(request.RedirectURI)
	if err != nil {
		// Unreachable: the URI was matched against the client's registered ones.
		return request.RedirectURI
	}

	query := target.Query()
	for name, values := range params {
		query[name] = values
	}
	if request.State != "" {
		query.Set("state", request.State)
	}
	query.Set("iss", uc.cfg.Issuer)
	target.RawQuery = query.Encode()
	return target.String()
}

// put stores a request in the challenge store.
func (uc *UseCase) put(ctx context.Context, kind, id string, request *oauthDomain.Request, ttl time.Duration) error {
	payload, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("failed to encode authorization request: %w", err)
	}
	if err := uc.challenges.Put(ctx, kind, id, payload, ttl); err != nil {
		return fmt.Errorf("failed to store authorization request: %w", err)
	}
	return nil
}

// take returns a stored request and removes it. It returns
// authDomain.ErrChallengeNotFound when there is none.
func (uc *UseCase) take(ctx context.Context, kind, id string) (*oauthDomain.Request, error) {
	if id == "" {
		return nil, authDomain.ErrChallengeNotFound
	}
	payload, err := uc.challenges.Take(ctx, kind, id)
	if err != nil {
		if errors.Is(err, authDomain.ErrChallengeNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("failed to load authorization request: %w", err)
	}

	request := &oauthDomain.Request{}
	if err := json.Unmarshal(payload, request); err != nil {
		return nil, fmt.Errorf("failed to decode authorization request: %w", err)
	}
	return request, nil
}
