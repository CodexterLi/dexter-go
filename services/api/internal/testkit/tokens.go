package testkit

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	pkgjwt "dexter/pkg/auth/jwt"
)

// NewSigner returns a token signer with a key of its own, so tokens of two
// signers built this way never verify against each other.
func NewSigner(t *testing.T) *pkgjwt.Signer {
	t.Helper()

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return pkgjwt.NewSigner(key)
}

// TokenPayload decodes the payload of a token without verifying it.
func TokenPayload(t *testing.T, token string) map[string]any {
	t.Helper()

	_, rest, _ := strings.Cut(token, ".")
	encoded, _, _ := strings.Cut(rest, ".")
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("decode token payload: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("parse token payload: %v", err)
	}
	return payload
}
