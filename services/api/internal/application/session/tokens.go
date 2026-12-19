package session

import (
	"fmt"
	"slices"
	"time"
	"uuid"

	pkgjwt "dexter/pkg/auth/jwt"
	apperrors "dexter/pkg/core/errors"
	authDomain "dexter/services/api/internal/domain/auth"
	"dexter/services/api/internal/domain/user"

	"github.com/golang-jwt/jwt/v5"
)

// JWTClaims is the payload of the tokens this service issues: the claims every
// backend shares (pkgjwt.Claims: iss, sub, exp, iat, token_type and sid, where
// sub is the user ID and sid the session) plus the claims specific to this
// backend. The json tags define the JWT wire format, which is a
// token-issuance concern of this application service, not a domain concept.
type JWTClaims struct {
	pkgjwt.Claims
	// WalletAddress is a convenience for clients and logs. The user is always
	// identified by sub; other services ignore this claim.
	WalletAddress string `json:"wallet_address,omitempty"`
	// ClientID and Scope are set on the tokens of an OAuth grant only: the
	// client they were issued to and what it may do (RFC 9068 names).
	ClientID string `json:"client_id,omitempty"`
	Scope    string `json:"scope,omitempty"`
}

// Claims is what a validated token says.
type Claims struct {
	UserID        uuid.UUID            // user ID, from the sub claim
	TokenType     authDomain.TokenType // token type
	WalletAddress string               // wallet address at the time the token was issued
	IssuedAt      time.Time            // when the token was issued
	SessionID     uuid.UUID            // session the token belongs to, from the sid claim; zero when it names none
	TokenID       string               // token ID, from the jti claim; set on refresh tokens
	// Audience, ClientID and Scope describe an OAuth grant; empty on the
	// tokens of a browser session.
	Audience []string // who the token is for, from the aud claim
	ClientID string   // the OAuth client the token was issued to
	Scope    string   // what that client may do
	// Local reports whether this service signed the token itself, with its
	// current key or one it rotated away from, as opposed to another issuer's
	// key it trusts. Only local tokens are checked against a session.
	Local bool
}

// newTokenID returns a new refresh token ID ("jti").
func newTokenID() string {
	return uuid.NewV7().String()
}

// issue issues the access/refresh token pair of a session. refreshID is the
// ID the session accepts, carried by the refresh token.
func (s *service) issue(
	userEntity *user.User, sessionID uuid.UUID, refreshID string, client Client,
) (*TokenPair, error) {
	accessToken, err := s.sign(userEntity, s.kind.Access, sessionID, "", client)
	if err != nil {
		return nil, fmt.Errorf("failed to generate access token: %w", err)
	}

	refreshToken, err := s.sign(userEntity, s.kind.Refresh, sessionID, refreshID, client)
	if err != nil {
		return nil, fmt.Errorf("failed to generate refresh token: %w", err)
	}

	return &TokenPair{
		AccessToken:      accessToken,
		RefreshToken:     refreshToken,
		AccessExpiresIn:  s.jwtCfg.AccessTokenExpire,
		RefreshExpiresIn: s.jwtCfg.RefreshTokenExpire,
	}, nil
}

// sign issues one JWT of a session. tokenID is the token's "jti"; only
// refresh tokens carry one.
func (s *service) sign(
	userEntity *user.User, tokenType authDomain.TokenType, sessionID uuid.UUID, tokenID string, client Client,
) (string, error) {
	now := time.Now()
	lifetime := s.jwtCfg.AccessTokenExpire
	if tokenType == s.kind.Refresh {
		lifetime = s.jwtCfg.RefreshTokenExpire
	}

	// The subject is the user ID: it is what every service, in any language,
	// identifies the user by.
	claims := &JWTClaims{
		Claims: pkgjwt.Claims{
			TokenType: tokenType.String(),
			SessionID: sessionID.String(),
			RegisteredClaims: jwt.RegisteredClaims{
				Issuer:    s.jwtCfg.Issuer,
				Subject:   userEntity.ID.String(),
				IssuedAt:  jwt.NewNumericDate(now),
				ExpiresAt: jwt.NewNumericDate(now.Add(lifetime)),
				ID:        tokenID,
			},
		},
		ClientID: client.ID,
		Scope:    client.Scope,
	}
	if s.kind.Audience != "" {
		claims.Audience = jwt.ClaimStrings{s.kind.Audience}
	} else {
		// A convenience of browser sessions; a client acting for the user has no use for it.
		claims.WalletAddress = userEntity.WalletAddress
	}

	return s.signer.Sign(claims)
}

// validate verifies a JWT and returns what it says, or ErrInvalidToken. It
// checks everything a token carries; whether its session is still alive is
// the caller's question.
func (s *service) validate(tokenString string, expectedType authDomain.TokenType) (*Claims, error) {
	payload := &JWTClaims{}

	// 1. Signature, algorithm, issuer and expiry.
	kid, err := s.verifier.VerifyKey(tokenString, payload)
	if err != nil {
		return nil, apperrors.ErrInvalidToken
	}

	// 2. A token of one type must never pass as another: a refresh token as an
	// access token, or a browser session's token as an OAuth client's.
	if payload.TokenType != expectedType.String() {
		return nil, apperrors.ErrInvalidToken
	}

	// 3. The subject must be a user ID.
	userID, err := uuid.Parse(payload.Subject)
	if err != nil {
		return nil, apperrors.ErrInvalidToken
	}

	_, local := s.ownKeyIDs[kid]
	claims := &Claims{
		UserID:        userID,
		TokenType:     expectedType,
		WalletAddress: payload.WalletAddress,
		TokenID:       payload.ID,
		Audience:      payload.Audience,
		ClientID:      payload.ClientID,
		Scope:         payload.Scope,
		Local:         local,
	}

	// 4. Tokens for an audience must name it, and only this service issues them.
	if s.kind.Audience != "" && (!local || !slices.Contains(claims.Audience, s.kind.Audience)) {
		return nil, apperrors.ErrInvalidToken
	}

	// 5. A token this service signed always names its session. Tokens of other
	// trusted keys may carry a session ID too, but it means nothing here unless
	// it is one of this service's sessions (see Refresh).
	if sessionID, err := uuid.Parse(payload.SessionID); err == nil {
		claims.SessionID = sessionID
	} else if local {
		return nil, apperrors.ErrInvalidToken
	}
	if payload.IssuedAt != nil {
		claims.IssuedAt = payload.IssuedAt.Time
	}
	return claims, nil
}
