package oauth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
)

// Bounds of a PKCE code verifier (RFC 7636, section 4.1).
const (
	verifierMinLength = 43
	verifierMaxLength = 128
)

// challengeLength is the length of an S256 code challenge: 32 bytes in
// unpadded base64url.
const challengeLength = 43

// ValidChallenge reports whether a code challenge has the shape of an S256
// challenge. A client that sends anything else did not do PKCE properly.
func ValidChallenge(challenge string) bool {
	if len(challenge) != challengeLength {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(challenge)
	return err == nil
}

// VerifyChallenge reports whether verifier is the secret behind an S256 code
// challenge. Only the client that started an authorization knows it, so a
// stolen authorization code is useless without it.
func VerifyChallenge(verifier, challenge string) bool {
	if len(verifier) < verifierMinLength || len(verifier) > verifierMaxLength {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
}
