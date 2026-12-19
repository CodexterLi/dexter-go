package jwt

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	pemPrivateKey = "PRIVATE KEY"
	pemPublicKey  = "PUBLIC KEY"
)

// ErrNotEd25519 is returned for a well-formed key of another algorithm.
var ErrNotEd25519 = errors.New("not an Ed25519 key")

// GeneratePrivateKeyPEM returns a new Ed25519 private key as PKCS#8 PEM.
func GeneratePrivateKeyPEM() ([]byte, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate key: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("encode key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: pemPrivateKey, Bytes: der}), nil
}

// MarshalPublicKeyPEM returns a public key as PKIX PEM, the form to hand to
// services that only verify.
func MarshalPublicKeyPEM(key ed25519.PublicKey) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return nil, fmt.Errorf("encode key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: pemPublicKey, Bytes: der}), nil
}

// ParsePrivateKey reads an Ed25519 private key given as PKCS#8 PEM or as the
// base64 body of that PEM on a single line. The second form fits environment
// variables and .env files, which cannot hold line breaks.
func ParsePrivateKey(text string) (ed25519.PrivateKey, error) {
	der, err := decodeKey(text, pemPrivateKey)
	if err != nil {
		return nil, err
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("parse PKCS#8 private key: %w", err)
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, ErrNotEd25519
	}
	return key, nil
}

// ParsePublicKey reads an Ed25519 public key given as PKIX PEM or as the
// base64 body of that PEM on a single line.
func ParsePublicKey(text string) (ed25519.PublicKey, error) {
	der, err := decodeKey(text, pemPublicKey)
	if err != nil {
		return nil, err
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, fmt.Errorf("parse PKIX public key: %w", err)
	}
	key, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, ErrNotEd25519
	}
	return key, nil
}

// LoadOrCreatePrivateKey reads the private key stored at path, creating a new
// one there (mode 0600) when the file does not exist. It reports whether the
// key was created. Meant for development: production keys are provisioned, not
// generated on first start.
func LoadOrCreatePrivateKey(path string) (key ed25519.PrivateKey, created bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if data, err = GeneratePrivateKeyPEM(); err != nil {
			return nil, false, err
		}
		if err = os.WriteFile(path, data, 0o600); err != nil {
			return nil, false, fmt.Errorf("write key file: %w", err)
		}
		created = true
	} else if err != nil {
		return nil, false, fmt.Errorf("read key file: %w", err)
	}

	key, err = ParsePrivateKey(string(data))
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", path, err)
	}
	return key, created, nil
}

// KeyID returns the key ID ("kid") of a public key: its RFC 7638 JWK
// thumbprint. It is derived from the key alone, so the issuer and every
// verifier compute the same ID without having to agree on a name.
func KeyID(key ed25519.PublicKey) string {
	// RFC 7638: SHA-256 over the required JWK members in lexicographic order,
	// with no whitespace. For an OKP key those are crv, kty and x (RFC 8037).
	canonical := `{"crv":"Ed25519","kty":"OKP","x":"` + base64.RawURLEncoding.EncodeToString(key) + `"}`
	sum := sha256.Sum256([]byte(canonical))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// decodeKey returns the DER bytes of a key given as PEM or as bare base64.
func decodeKey(text, pemType string) ([]byte, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("key is empty")
	}

	if strings.HasPrefix(text, "-----BEGIN") {
		block, _ := pem.Decode([]byte(text))
		if block == nil {
			return nil, errors.New("malformed PEM")
		}
		if block.Type != pemType {
			return nil, fmt.Errorf("PEM block is %q, want %q", block.Type, pemType)
		}
		return block.Bytes, nil
	}

	der, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, errors.New("key is neither PEM nor base64")
	}
	return der, nil
}
