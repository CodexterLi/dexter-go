package jwt

import (
	"cmp"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"

	"github.com/golang-jwt/jwt/v5"
)

// Algorithm is the only signing algorithm issued and accepted.
const Algorithm = "EdDSA"

// JWKSPath is where an issuer publishes its public keys.
const JWKSPath = "/.well-known/jwks.json"

// Claim names shared by every backend (docs/api/contract.yaml). The registered
// claims iss, sub, exp and iat keep their standard meaning; sub is the user ID.
const (
	ClaimIssuer    = "iss"
	ClaimSubject   = "sub"
	ClaimExpiresAt = "exp"
	ClaimIssuedAt  = "iat"
	ClaimTokenType = "token_type"
	ClaimSessionID = "sid"
	ClaimTokenID   = "jti"
)

// Claims are the claims every token carries. A backend embeds it to add
// claims of its own; verifiers ignore claims they do not know.
type Claims struct {
	TokenType string `json:"token_type"` // "access" or "refresh"
	// SessionID names the login the token belongs to. Only the issuer can
	// tell whether that session is still alive; other verifiers ignore it.
	SessionID string `json:"sid,omitempty"`
	jwt.RegisteredClaims
}

// Signer issues tokens with one private key.
type Signer struct {
	key ed25519.PrivateKey
	kid string
}

// NewSigner returns a Signer for the given private key.
func NewSigner(key ed25519.PrivateKey) *Signer {
	return &Signer{key: key, kid: KeyID(key.Public().(ed25519.PublicKey))}
}

// Sign returns the signed token for claims. The header names the key by its
// ID, so verifiers holding several keys know which one to use.
func (s *Signer) Sign(claims jwt.Claims) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	token.Header["kid"] = s.kid

	signed, err := token.SignedString(s.key)
	if err != nil {
		return "", fmt.Errorf("failed to sign token: %w", err)
	}
	return signed, nil
}

// PublicKey returns the public half of the signing key.
func (s *Signer) PublicKey() ed25519.PublicKey {
	return s.key.Public().(ed25519.PublicKey)
}

// KeyID returns the ID tokens signed by s carry in their header.
func (s *Signer) KeyID() string {
	return s.kid
}

// Verifier accepts tokens of one issuer signed with any of its public keys.
type Verifier struct {
	issuer string
	keys   map[string]ed25519.PublicKey
	parser *jwt.Parser
}

// NewVerifier returns a Verifier for tokens whose "iss" claim is issuer and
// that are signed with one of keys. Several keys allow rotating the signing
// key without invalidating tokens signed with the previous one.
func NewVerifier(issuer string, keys ...ed25519.PublicKey) (*Verifier, error) {
	if issuer == "" {
		return nil, errors.New("issuer is empty")
	}
	if len(keys) == 0 {
		return nil, errors.New("no verification key")
	}

	byID := make(map[string]ed25519.PublicKey, len(keys))
	for _, key := range keys {
		byID[KeyID(key)] = key
	}
	return &Verifier{
		issuer: issuer,
		keys:   byID,
		// Pinning the algorithm closes the classic downgrades: "none", and
		// HS256 with the public key used as the shared secret.
		parser: jwt.NewParser(
			jwt.WithValidMethods([]string{Algorithm}),
			jwt.WithIssuer(issuer),
			jwt.WithExpirationRequired(),
			jwt.WithIssuedAt(),
		),
	}, nil
}

// Verify checks the signature, algorithm, issuer and expiry of tokenString and
// decodes its claims into claims. Callers still check what is specific to
// them, such as the token type.
func (v *Verifier) Verify(tokenString string, claims jwt.Claims) error {
	_, err := v.VerifyKey(tokenString, claims)
	return err
}

// VerifyKey is Verify that also reports the ID of the key the token was
// signed with. An issuer uses it to tell its own tokens from those of another
// key it trusts.
func (v *Verifier) VerifyKey(tokenString string, claims jwt.Claims) (string, error) {
	token, err := v.parser.ParseWithClaims(tokenString, claims, v.keyFor)
	if err != nil {
		return "", fmt.Errorf("failed to verify token: %w", err)
	}
	if !token.Valid {
		return "", errors.New("invalid token")
	}
	kid, _ := token.Header["kid"].(string)
	return kid, nil
}

// keyFor selects the verification key named by the token header.
func (v *Verifier) keyFor(token *jwt.Token) (any, error) {
	kid, _ := token.Header["kid"].(string)
	if kid == "" {
		return nil, errors.New("token has no key ID")
	}
	key, ok := v.keys[kid]
	if !ok {
		return nil, fmt.Errorf("unknown key ID %q", kid)
	}
	return key, nil
}

// JWK is one public key in JWK form (RFC 8037, OKP / Ed25519).
type JWK struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
}

// JWKS is a JWK Set (RFC 7517): what an issuer serves at JWKSPath.
type JWKS struct {
	Keys []JWK `json:"keys"`
}

// JWKS returns the verification keys as a JWK Set, ordered by key ID.
func (v *Verifier) JWKS() JWKS {
	set := JWKS{Keys: make([]JWK, 0, len(v.keys))}
	for kid, key := range v.keys {
		set.Keys = append(set.Keys, JWK{
			Kty: "OKP",
			Crv: "Ed25519",
			X:   base64.RawURLEncoding.EncodeToString(key),
			Kid: kid,
			Use: "sig",
			Alg: Algorithm,
		})
	}
	slices.SortFunc(set.Keys, func(a, b JWK) int { return cmp.Compare(a.Kid, b.Kid) })
	return set
}
