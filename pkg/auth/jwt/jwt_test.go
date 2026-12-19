package jwt

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const testIssuer = "dexter-test"

func newKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return key
}

func newVerifier(t *testing.T, issuer string, keys ...ed25519.PublicKey) *Verifier {
	t.Helper()
	v, err := NewVerifier(issuer, keys...)
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}
	return v
}

func validClaims() *Claims {
	now := time.Now()
	return &Claims{
		TokenType: "access",
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    testIssuer,
			Subject:   "019a2b31-fa82-7e7a-9ab2-b543809a7f16",
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
		},
	}
}

func TestSignAndVerify(t *testing.T) {
	signer := NewSigner(newKey(t))
	verifier := newVerifier(t, testIssuer, signer.PublicKey())

	token, err := signer.Sign(validClaims())
	if err != nil {
		t.Fatalf("Sign() error = %v", err)
	}

	var got Claims
	if err := verifier.Verify(token, &got); err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if got.Subject != "019a2b31-fa82-7e7a-9ab2-b543809a7f16" || got.TokenType != "access" || got.Issuer != testIssuer {
		t.Errorf("claims = %+v, want the signed values", got)
	}
}

// TestSign_Header pins what verifiers in other languages rely on: the
// algorithm and the key ID travel in the header.
func TestSign_Header(t *testing.T) {
	signer := NewSigner(newKey(t))
	token, err := signer.Sign(validClaims())
	if err != nil {
		t.Fatalf("Sign() error = %v", err)
	}

	raw, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[0])
	if err != nil {
		t.Fatalf("decode header: %v", err)
	}
	var header map[string]string
	if err := json.Unmarshal(raw, &header); err != nil {
		t.Fatalf("parse header: %v", err)
	}

	if header["alg"] != Algorithm {
		t.Errorf("alg = %q, want %q", header["alg"], Algorithm)
	}
	if header["kid"] != KeyID(signer.PublicKey()) {
		t.Errorf("kid = %q, want the signing key's ID %q", header["kid"], KeyID(signer.PublicKey()))
	}
}

func TestVerify_Rejects(t *testing.T) {
	key := newKey(t)
	signer := NewSigner(key)
	public := signer.PublicKey()
	verifier := newVerifier(t, testIssuer, public)
	kid := KeyID(public)

	sign := func(mutate func(*Claims)) string {
		claims := validClaims()
		mutate(claims)
		token, err := signer.Sign(claims)
		if err != nil {
			t.Fatalf("Sign() error = %v", err)
		}
		return token
	}
	// forge builds a token with an arbitrary header, signed however the test wants.
	forge := func(method jwt.SigningMethod, header map[string]any, signingKey any) string {
		token := jwt.NewWithClaims(method, validClaims())
		for k, v := range header {
			token.Header[k] = v
		}
		signed, err := token.SignedString(signingKey)
		if err != nil {
			t.Fatalf("forge token: %v", err)
		}
		return signed
	}
	valid := sign(func(*Claims) {})
	parts := strings.Split(valid, ".")

	tests := []struct {
		name  string
		token string
	}{
		{"expired", sign(func(c *Claims) { c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute)) })},
		{"no expiry", sign(func(c *Claims) { c.ExpiresAt = nil })},
		{"issued in the future", sign(func(c *Claims) { c.IssuedAt = jwt.NewNumericDate(time.Now().Add(time.Hour)) })},
		{"another issuer", sign(func(c *Claims) { c.Issuer = "someone-else" })},
		{"no issuer", sign(func(c *Claims) { c.Issuer = "" })},
		{"signed with an unknown key", func() string {
			token, _ := NewSigner(newKey(t)).Sign(validClaims())
			return token
		}()},
		{"unknown key signing under the trusted key ID", forge(jwt.SigningMethodEdDSA, map[string]any{"kid": kid}, newKey(t))},
		{"no key ID", forge(jwt.SigningMethodEdDSA, nil, key)},
		// Algorithm confusion: an attacker who only has the public key uses it as an HMAC secret.
		{"HS256 keyed with the public key", forge(jwt.SigningMethodHS256, map[string]any{"kid": kid}, []byte(public))},
		{"alg none", forge(jwt.SigningMethodNone, map[string]any{"kid": kid}, jwt.UnsafeAllowNoneSignatureType)},
		{"tampered payload", parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"dexter-test","sub":"attacker","token_type":"access","exp":4102444800}`)) + "." + parts[2]},
		{"truncated signature", parts[0] + "." + parts[1] + "." + parts[2][:len(parts[2])-4]},
		{"not a token", "not.a.token"},
		{"empty", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var claims Claims
			if err := verifier.Verify(tt.token, &claims); err == nil {
				t.Fatalf("Verify() accepted a token that is %s", tt.name)
			}
		})
	}
}

// TestVerify_KeyRotation covers rotating the signing key: tokens signed with
// the previous key stay valid while its public key is still listed.
func TestVerify_KeyRotation(t *testing.T) {
	previous, current := NewSigner(newKey(t)), NewSigner(newKey(t))
	verifier := newVerifier(t, testIssuer, current.PublicKey(), previous.PublicKey())

	for name, signer := range map[string]*Signer{"previous key": previous, "current key": current} {
		token, err := signer.Sign(validClaims())
		if err != nil {
			t.Fatalf("Sign() error = %v", err)
		}
		var claims Claims
		if err := verifier.Verify(token, &claims); err != nil {
			t.Errorf("Verify() of a token signed with the %s: %v", name, err)
		}
	}
}

func TestNewVerifier_RequiresIssuerAndKeys(t *testing.T) {
	if _, err := NewVerifier("", newKey(t).Public().(ed25519.PublicKey)); err == nil {
		t.Error("NewVerifier() accepted an empty issuer")
	}
	if _, err := NewVerifier(testIssuer); err == nil {
		t.Error("NewVerifier() accepted an empty key list")
	}
}

// TestKeyID_RFC8037Vector checks the key ID against the published thumbprint
// of the RFC 8037 example key (appendix A.3), so every implementation that
// follows RFC 7638 computes the same ID.
func TestKeyID_RFC8037Vector(t *testing.T) {
	x, err := base64.RawURLEncoding.DecodeString("11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo")
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}

	const want = "kPrK_qmxVWaYVA9wwBF6Iuo3vVzz7TxHCTwXBygrS4k"
	if got := KeyID(ed25519.PublicKey(x)); got != want {
		t.Errorf("KeyID() = %q, want %q", got, want)
	}
}

func TestJWKS(t *testing.T) {
	first, second := NewSigner(newKey(t)), NewSigner(newKey(t))
	set := newVerifier(t, testIssuer, first.PublicKey(), second.PublicKey()).JWKS()

	if len(set.Keys) != 2 {
		t.Fatalf("JWKS has %d keys, want 2", len(set.Keys))
	}
	if set.Keys[0].Kid >= set.Keys[1].Kid {
		t.Errorf("keys are not ordered by key ID: %q, %q", set.Keys[0].Kid, set.Keys[1].Kid)
	}
	for _, key := range set.Keys {
		if key.Kty != "OKP" || key.Crv != "Ed25519" || key.Alg != Algorithm || key.Use != "sig" {
			t.Errorf("JWK = %+v, want an Ed25519 signature key", key)
		}
		raw, err := base64.RawURLEncoding.DecodeString(key.X)
		if err != nil || KeyID(ed25519.PublicKey(raw)) != key.Kid {
			t.Errorf("JWK x does not decode to the key named by kid %q", key.Kid)
		}
	}
	// Only public material may ever appear in the set.
	out, err := json.Marshal(set)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(out), `"d"`) {
		t.Errorf("JWKS exposes a private key member: %s", out)
	}
}

func TestParseKeys(t *testing.T) {
	keyPEM, err := GeneratePrivateKeyPEM()
	if err != nil {
		t.Fatalf("GeneratePrivateKeyPEM() error = %v", err)
	}
	block, _ := pem.Decode(keyPEM)
	oneLine := base64.StdEncoding.EncodeToString(block.Bytes)

	fromPEM, err := ParsePrivateKey(string(keyPEM))
	if err != nil {
		t.Fatalf("ParsePrivateKey(PEM) error = %v", err)
	}
	fromOneLine, err := ParsePrivateKey("  " + oneLine + "\n")
	if err != nil {
		t.Fatalf("ParsePrivateKey(base64) error = %v", err)
	}
	if !fromPEM.Equal(fromOneLine) {
		t.Error("the PEM and the single-line form decode to different keys")
	}

	publicPEM, err := MarshalPublicKeyPEM(fromPEM.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatalf("MarshalPublicKeyPEM() error = %v", err)
	}
	public, err := ParsePublicKey(string(publicPEM))
	if err != nil {
		t.Fatalf("ParsePublicKey() error = %v", err)
	}
	if !public.Equal(fromPEM.Public()) {
		t.Error("the public key does not survive a PEM round trip")
	}
}

func TestParseKeys_RejectsOtherInput(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	rsaDER, err := x509.MarshalPKCS8PrivateKey(rsaKey)
	if err != nil {
		t.Fatalf("encode RSA key: %v", err)
	}
	keyPEM, _ := GeneratePrivateKeyPEM()
	key, _ := ParsePrivateKey(string(keyPEM))
	publicPEM, _ := MarshalPublicKeyPEM(key.Public().(ed25519.PublicKey))

	private := map[string]string{
		"empty":                "",
		"placeholder":          "change-me",
		"malformed PEM":        "-----BEGIN PRIVATE KEY-----\nnot base64\n-----END PRIVATE KEY-----",
		"RSA key":              string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: rsaDER})),
		"public key PEM":       string(publicPEM),
		"base64 of junk":       base64.StdEncoding.EncodeToString([]byte("junk")),
		"an HMAC-style secret": "0123456789abcdef0123456789abcdef",
	}
	for name, text := range private {
		if _, err := ParsePrivateKey(text); err == nil {
			t.Errorf("ParsePrivateKey() accepted %s", name)
		}
	}
	if _, err := ParsePublicKey(string(keyPEM)); err == nil {
		t.Error("ParsePublicKey() accepted a private key")
	}
}

func TestLoadOrCreatePrivateKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jwt.dev.pem")

	first, created, err := LoadOrCreatePrivateKey(path)
	if err != nil {
		t.Fatalf("LoadOrCreatePrivateKey() error = %v", err)
	}
	if !created {
		t.Error("the first call did not report creating the key")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat key file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("key file mode = %v, want 0600", info.Mode().Perm())
	}

	second, created, err := LoadOrCreatePrivateKey(path)
	if err != nil {
		t.Fatalf("second LoadOrCreatePrivateKey() error = %v", err)
	}
	if created || !first.Equal(second) {
		t.Error("the second call did not reuse the stored key")
	}
}

func TestLoadOrCreatePrivateKey_RejectsACorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jwt.dev.pem")
	if err := os.WriteFile(path, []byte("corrupt"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	if _, _, err := LoadOrCreatePrivateKey(path); err == nil {
		t.Fatal("LoadOrCreatePrivateKey() accepted a corrupt key file instead of failing")
	}
}
