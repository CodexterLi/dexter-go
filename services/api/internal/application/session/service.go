// Package session is where every way of signing in ends: it opens sessions,
// signs their tokens and answers whether a token is still good.
//
// Position in the layering: an application service next to application/user
// and application/apikey. The sign-in use cases (application/wallet,
// application/passkey, application/oauth) prove who the user is and then call
// Start. None of them signs a token or touches the session store, so they all
// produce the same tokens and the same kind of session, and a new way of
// signing in is a new package that depends on this one.
//
// Cookie reads and writes are a transport concern and live in transport/http;
// this package only returns token data plus the lifetime metadata the
// transport layer needs.
package session

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"time"
	"uuid"

	pkgjwt "dexter/pkg/auth/jwt"
	baseconfig "dexter/pkg/core/config"
	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/core/logger"
	authDomain "dexter/services/api/internal/domain/auth"
	"dexter/services/api/internal/domain/user"

	"go.uber.org/zap"
)

// TokenPair is a freshly issued access/refresh token pair together with the
// lifetime metadata the transport layer needs to persist the tokens (e.g. as
// cookie Max-Age values).
type TokenPair struct {
	AccessToken      string
	RefreshToken     string
	AccessExpiresIn  time.Duration // access token lifetime
	RefreshExpiresIn time.Duration // refresh token lifetime
}

// Kind is a kind of session: what its two tokens are called and what they
// open. A token of one kind never passes as another, so a new use of tokens
// gets a kind, and a Service, of its own rather than a flag on an existing one.
type Kind struct {
	Access  authDomain.TokenType
	Refresh authDomain.TokenType
	// Audience is who the tokens are for (the "aud" claim). Tokens of a kind
	// with an audience open that audience and nothing else, and only this
	// service issues them: another issuer's trusted key does not. Empty for
	// browser sessions, which open the whole API.
	Audience string
}

// Browser is the kind of session a user signs in to: its tokens open the
// whole API.
func Browser() Kind {
	return Kind{Access: authDomain.TokenTypeAccess, Refresh: authDomain.TokenTypeRefresh}
}

// Client is the OAuth client a session's tokens are issued to and what it may
// do with them (RFC 9068 "client_id" and "scope"). The zero value is a session
// the user holds themselves.
type Client struct {
	ID    string
	Scope string
}

// Service opens, continues and ends the sessions of one Kind.
type Service interface {
	// Start opens a session for a user who just proved their identity and
	// issues its first token pair. It returns ErrUserInactive for a disabled
	// account.
	Start(ctx context.Context, userEntity *user.User) (*TokenPair, error)
	// StartFor is Start for a session a client holds on the user's behalf: its
	// tokens name the client and what it may do.
	StartFor(ctx context.Context, userEntity *user.User, client Client) (*TokenPair, error)

	// Authenticate validates an access token and returns the active user it
	// belongs to. It is the entry point for request authentication.
	Authenticate(ctx context.Context, accessToken string) (*user.User, error)

	// ValidateRefreshToken returns what a refresh token says without
	// exchanging it, for callers that must check it against their own request
	// first (the client an OAuth token request comes from).
	ValidateRefreshToken(refreshToken string) (*Claims, error)
	// Refresh exchanges a refresh token for the next token pair of its
	// session. Refresh tokens are single use: one that comes back after it was
	// exchanged was copied, and ends the session.
	Refresh(ctx context.Context, refreshToken string) (*TokenPair, error)

	// Logout ends the session the given tokens belong to, which invalidates
	// both of them at once. Either token may be empty, expired or invalid:
	// logging out is always possible, and tokens that name no session of this
	// service are ignored.
	Logout(ctx context.Context, accessToken, refreshToken string) error
	// RevokeAll ends every session of a user, of every kind: "log out
	// everywhere", or the reaction to a compromised account.
	RevokeAll(ctx context.Context, userID uuid.UUID) error
}

// Params are the collaborators and settings of a session service.
type Params struct {
	Users user.Repository
	JWT   *baseconfig.JWTConfig
	// Signer issues the tokens; Verifier accepts them, along with those signed
	// with any other public key it was given.
	Signer   *pkgjwt.Signer
	Verifier *pkgjwt.Verifier
	// PreviousKeys are the public keys this service signed with before a key
	// rotation. Tokens signed with them are still its own and need a live
	// session; tokens of every other key the Verifier accepts belong to another
	// issuer. The Verifier must hold these keys too.
	PreviousKeys []ed25519.PublicKey
	// Store holds one session per sign-in; a token this service signed is only
	// valid while its session is. Services of different kinds share one store,
	// which is what lets RevokeAll end them all.
	Store authDomain.SessionStore
	// Kind says which tokens this service issues and accepts.
	Kind Kind
}

type service struct {
	users    user.Repository
	jwtCfg   *baseconfig.JWTConfig
	signer   *pkgjwt.Signer
	verifier *pkgjwt.Verifier
	// ownKeyIDs are the IDs of the keys this service signs or signed with.
	ownKeyIDs map[string]struct{}
	store     authDomain.SessionStore
	kind      Kind
}

// NewService creates the session service of one kind of session.
func NewService(p Params) Service {
	ownKeyIDs := map[string]struct{}{p.Signer.KeyID(): {}}
	for _, key := range p.PreviousKeys {
		ownKeyIDs[pkgjwt.KeyID(key)] = struct{}{}
	}

	return &service{
		users:     p.Users,
		jwtCfg:    p.JWT,
		signer:    p.Signer,
		verifier:  p.Verifier,
		ownKeyIDs: ownKeyIDs,
		store:     p.Store,
		kind:      p.Kind,
	}
}

// Start opens a session for a user who just proved their identity.
func (s *service) Start(ctx context.Context, userEntity *user.User) (*TokenPair, error) {
	return s.StartFor(ctx, userEntity, Client{})
}

// StartFor opens a session whose tokens a client holds on the user's behalf.
func (s *service) StartFor(ctx context.Context, userEntity *user.User, client Client) (*TokenPair, error) {
	// No way of signing in may open a session for a disabled account.
	if !userEntity.IsActive {
		return nil, apperrors.ErrUserInactive
	}

	session := &authDomain.Session{ID: uuid.NewV7(), UserID: userEntity.ID, RefreshID: newTokenID()}
	if err := s.store.Create(ctx, session, s.jwtCfg.RefreshTokenExpire); err != nil {
		return nil, fmt.Errorf("failed to create session: %w", err)
	}
	return s.issue(userEntity, session.ID, session.RefreshID, client)
}

// Authenticate validates an access token and returns the associated active user.
func (s *service) Authenticate(ctx context.Context, accessToken string) (*user.User, error) {
	claims, err := s.validate(accessToken, s.kind.Access)
	if err != nil {
		return nil, err
	}

	// A token this service signed, with its current key or one it rotated
	// away from, is only as good as its session, which is how logout and
	// revocation take effect before the token expires. A token of another
	// issuer's trusted key has no session here: it stands on its signature
	// until it expires, so access tokens are kept short-lived.
	if claims.Local {
		if err := s.requireSession(ctx, claims); err != nil {
			return nil, err
		}
	}

	return s.activeUser(ctx, claims.UserID)
}

// ValidateRefreshToken returns what a refresh token of this kind says.
func (s *service) ValidateRefreshToken(refreshToken string) (*Claims, error) {
	return s.validate(refreshToken, s.kind.Refresh)
}

// Refresh exchanges a valid refresh token for the next token pair of its session.
func (s *service) Refresh(ctx context.Context, refreshToken string) (*TokenPair, error) {
	// 1. Validate the refresh token. It must name one of this service's sessions.
	claims, err := s.ValidateRefreshToken(refreshToken)
	if err != nil {
		return nil, err
	}
	if claims.SessionID == uuid.Nil() || claims.TokenID == "" {
		return nil, apperrors.ErrInvalidToken
	}

	// 2. Fetch the user and ensure the account is active.
	userEntity, err := s.activeUser(ctx, claims.UserID)
	if err != nil {
		return nil, err
	}

	// 3. Exchange the refresh token: only the one the session currently accepts passes.
	session := &authDomain.Session{ID: claims.SessionID, UserID: claims.UserID}
	refreshID, err := s.store.Rotate(ctx, session, claims.TokenID, newTokenID(), s.jwtCfg.RefreshTokenExpire)
	switch {
	case errors.Is(err, authDomain.ErrSessionNotFound):
		return nil, apperrors.ErrInvalidToken
	case errors.Is(err, authDomain.ErrRefreshTokenReused):
		logger.Ctx(ctx).Warn("Refresh token reused; session revoked",
			zap.Stringer("user_id", claims.UserID), zap.Stringer("session_id", claims.SessionID),
			zap.String("client_id", claims.ClientID))
		return nil, apperrors.ErrInvalidToken
	case err != nil:
		return nil, fmt.Errorf("failed to rotate session: %w", err)
	}

	// 4. Issue the next pair of the same session, for the same client.
	return s.issue(userEntity, claims.SessionID, refreshID, Client{ID: claims.ClientID, Scope: claims.Scope})
}

// Logout ends the session the given tokens belong to.
func (s *service) Logout(ctx context.Context, accessToken, refreshToken string) error {
	candidates := []struct {
		token     string
		tokenType authDomain.TokenType
	}{
		{refreshToken, s.kind.Refresh},
		{accessToken, s.kind.Access},
	}

	for _, candidate := range candidates {
		if candidate.token == "" {
			continue
		}
		// An expired or forged token names no session that can be trusted.
		claims, err := s.validate(candidate.token, candidate.tokenType)
		if err != nil || claims.SessionID == uuid.Nil() {
			continue
		}
		if err := s.store.Delete(ctx, claims.UserID, claims.SessionID); err != nil {
			return fmt.Errorf("failed to end session: %w", err)
		}
	}
	return nil
}

// RevokeAll ends every session of a user.
func (s *service) RevokeAll(ctx context.Context, userID uuid.UUID) error {
	if _, err := s.store.DeleteByUser(ctx, userID); err != nil {
		return fmt.Errorf("failed to revoke sessions: %w", err)
	}
	return nil
}

// requireSession checks that the session named by a token is still alive and
// belongs to the token's user.
func (s *service) requireSession(ctx context.Context, claims *Claims) error {
	session, err := s.store.Get(ctx, claims.SessionID)
	if errors.Is(err, authDomain.ErrSessionNotFound) {
		return apperrors.ErrInvalidToken
	}
	if err != nil {
		return fmt.Errorf("failed to load session: %w", err)
	}
	if session.UserID != claims.UserID {
		return apperrors.ErrInvalidToken
	}
	return nil
}

// activeUser loads the user a token was issued to and ensures the account is active.
func (s *service) activeUser(ctx context.Context, userID uuid.UUID) (*user.User, error) {
	userEntity, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get user: %w", err)
	}

	if !userEntity.IsActive {
		return nil, apperrors.ErrUserInactive
	}

	return userEntity, nil
}

// IsCredentialError reports whether an error returned by a session service
// means the caller's credentials are no good (a rejected token, a user that is
// gone or disabled). Anything else is a failure of the service itself, which
// must never be answered as bad credentials: clients would drop sessions that
// are in fact valid.
func IsCredentialError(err error) bool {
	if errors.Is(err, apperrors.ErrUserInactive) || errors.Is(err, user.ErrNotFound) {
		return true
	}
	appErr, ok := errors.AsType[*apperrors.Error](err)
	return ok && appErr.Status == apperrors.StatusUnauthenticated
}
