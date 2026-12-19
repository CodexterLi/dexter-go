package bootstrap

import (
	"context"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"uuid"

	pkgjwt "dexter/pkg/auth/jwt"
	apperrors "dexter/pkg/core/errors"
	"dexter/services/api/internal/config"
	"dexter/services/api/internal/domain/user"
	"dexter/services/api/internal/infrastructure/persistence/redisstore"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"
)

func tokenConfig(mode string) *config.Config {
	cfg := &config.Config{}
	cfg.Server.Mode = mode
	cfg.JWT.Issuer = "dexter-test"
	return cfg
}

func newKeyPEM(t *testing.T) string {
	t.Helper()
	keyPEM, err := pkgjwt.GeneratePrivateKeyPEM()
	if err != nil {
		t.Fatalf("GeneratePrivateKeyPEM() error = %v", err)
	}
	return string(keyPEM)
}

// TestLoadSigningKey_ReleaseRefusesToStartWithoutAKey guards production: a
// deployment must fail to start rather than run on a missing, placeholder or
// generated key.
func TestLoadSigningKey_ReleaseRefusesToStartWithoutAKey(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent.pem")

	tests := []struct {
		name    string
		prepare func(cfg *config.Config)
		wantErr string
	}{
		{"nothing configured", func(*config.Config) {}, "required in release mode"},
		{"placeholder value", func(cfg *config.Config) { cfg.JWT.PrivateKey = "change-me" }, "jwt.private_key"},
		{"key file does not exist", func(cfg *config.Config) { cfg.JWT.PrivateKeyFile = missing }, "jwt.private_key_file"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tokenConfig(gin.ReleaseMode)
			tt.prepare(cfg)

			_, err := loadSigningKey(cfg)

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("loadSigningKey() error = %v, want one mentioning %q", err, tt.wantErr)
			}
		})
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("release mode created a key file; it must never generate one")
	}
}

func TestLoadSigningKey_AcceptsEveryKeyForm(t *testing.T) {
	keyPEM := newKeyPEM(t)
	block, _ := pem.Decode([]byte(keyPEM))
	file := filepath.Join(t.TempDir(), "jwt.pem")
	if err := os.WriteFile(file, []byte(keyPEM), 0o600); err != nil {
		t.Fatalf("write key file: %v", err)
	}
	want, err := pkgjwt.ParsePrivateKey(keyPEM)
	if err != nil {
		t.Fatalf("ParsePrivateKey() error = %v", err)
	}

	tests := []struct {
		name    string
		prepare func(cfg *config.Config)
	}{
		{"inline PEM", func(cfg *config.Config) { cfg.JWT.PrivateKey = keyPEM }},
		{"inline single-line base64", func(cfg *config.Config) {
			cfg.JWT.PrivateKey = base64.StdEncoding.EncodeToString(block.Bytes)
		}},
		{"key file", func(cfg *config.Config) { cfg.JWT.PrivateKeyFile = file }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tokenConfig(gin.ReleaseMode)
			tt.prepare(cfg)

			got, err := loadSigningKey(cfg)
			if err != nil {
				t.Fatalf("loadSigningKey() error = %v", err)
			}
			if !got.Equal(want) {
				t.Error("loadSigningKey() returned a different key")
			}
		})
	}
}

// TestLoadSigningKey_DevelopmentCreatesAKeyOnce checks the zero-setup path:
// the key is created on first start and reused afterwards, so restarting the
// server does not log everyone out.
func TestLoadSigningKey_DevelopmentCreatesAKeyOnce(t *testing.T) {
	cfg := tokenConfig(gin.DebugMode)
	cfg.JWT.PrivateKeyFile = filepath.Join(t.TempDir(), "jwt.dev.pem")

	first, err := loadSigningKey(cfg)
	if err != nil {
		t.Fatalf("loadSigningKey() error = %v", err)
	}
	second, err := loadSigningKey(cfg)
	if err != nil {
		t.Fatalf("second loadSigningKey() error = %v", err)
	}

	if !first.Equal(second) {
		t.Error("the second start generated a new key instead of reusing the stored one")
	}
}

func TestProvideTokenVerifier(t *testing.T) {
	cfg := tokenConfig(gin.DebugMode)
	cfg.JWT.PrivateKeyFile = filepath.Join(t.TempDir(), "jwt.dev.pem")
	signer, err := ProvideTokenSigner(cfg)
	if err != nil {
		t.Fatalf("ProvideTokenSigner() error = %v", err)
	}

	other, err := pkgjwt.ParsePrivateKey(newKeyPEM(t))
	if err != nil {
		t.Fatalf("ParsePrivateKey() error = %v", err)
	}
	otherPublic, err := pkgjwt.MarshalPublicKeyPEM(pkgjwt.NewSigner(other).PublicKey())
	if err != nil {
		t.Fatalf("MarshalPublicKeyPEM() error = %v", err)
	}

	t.Run("own key plus trusted keys", func(t *testing.T) {
		cfg.JWT.TrustedPublicKeys = []string{string(otherPublic)}
		verifier, err := ProvideTokenVerifier(cfg, signer)
		if err != nil {
			t.Fatalf("ProvideTokenVerifier() error = %v", err)
		}
		if got := len(verifier.JWKS().Keys); got != 2 {
			t.Errorf("verifier holds %d keys, want 2", got)
		}
	})
	t.Run("malformed trusted key", func(t *testing.T) {
		cfg.JWT.TrustedPublicKeys = []string{"not a key"}
		if _, err := ProvideTokenVerifier(cfg, signer); err == nil || !strings.Contains(err.Error(), "trusted_public_keys[0]") {
			t.Fatalf("ProvideTokenVerifier() error = %v, want one naming the bad entry", err)
		}
	})
	t.Run("previous keys are accepted and published", func(t *testing.T) {
		cfg.JWT.TrustedPublicKeys = nil
		cfg.JWT.PreviousPublicKeys = []string{string(otherPublic)}
		verifier, err := ProvideTokenVerifier(cfg, signer)
		if err != nil {
			t.Fatalf("ProvideTokenVerifier() error = %v", err)
		}

		published := map[string]bool{}
		for _, key := range verifier.JWKS().Keys {
			published[key.Kid] = true
		}
		previousID := pkgjwt.NewSigner(other).KeyID()
		if len(published) != 2 || !published[signer.KeyID()] || !published[previousID] {
			t.Errorf("JWKS key IDs = %v, want the signing key %s and the previous key %s", published, signer.KeyID(), previousID)
		}
	})
	t.Run("malformed previous key", func(t *testing.T) {
		cfg.JWT.PreviousPublicKeys = []string{string(otherPublic), "not a key"}
		if _, err := ProvideTokenVerifier(cfg, signer); err == nil || !strings.Contains(err.Error(), "previous_public_keys[1]") {
			t.Fatalf("ProvideTokenVerifier() error = %v, want one naming the bad entry", err)
		}
	})
	t.Run("missing issuer", func(t *testing.T) {
		noIssuer := tokenConfig(gin.DebugMode)
		noIssuer.JWT.Issuer = ""
		if _, err := ProvideTokenVerifier(noIssuer, signer); err == nil {
			t.Fatal("ProvideTokenVerifier() accepted an empty issuer")
		}
	})
}

// oneUserRepository knows a single active user. The methods the test does not
// reach are those of the nil embedded interface.
type oneUserRepository struct {
	user.Repository
	known *user.User
}

func (r oneUserRepository) GetByID(_ context.Context, id uuid.UUID) (*user.User, error) {
	if id != r.known.ID {
		return nil, user.ErrNotFound
	}
	return r.known, nil
}

// TestProvideAuthService_KeyListsDecideWhoseTokenItIs checks what the two key
// lists mean once wired: a token of a key in jwt.previous_public_keys is this
// server's own and needs a live session, while a token of a key in
// jwt.trusted_public_keys is another issuer's and stands on its signature.
// Before previous_public_keys existed, a rotated-out key could only be listed
// as trusted, which left its access tokens impossible to revoke.
func TestProvideAuthService_KeyListsDecideWhoseTokenItIs(t *testing.T) {
	rotatedOut, err := pkgjwt.ParsePrivateKey(newKeyPEM(t))
	if err != nil {
		t.Fatalf("ParsePrivateKey() error = %v", err)
	}
	oldSigner := pkgjwt.NewSigner(rotatedOut)
	oldPublic, err := pkgjwt.MarshalPublicKeyPEM(oldSigner.PublicKey())
	if err != nil {
		t.Fatalf("MarshalPublicKeyPEM() error = %v", err)
	}

	// An access token of the old key whose session no longer exists.
	known := &user.User{ID: uuid.NewV7(), IsActive: true}
	now := time.Now()
	token, err := oldSigner.Sign(&pkgjwt.Claims{
		TokenType: "access",
		SessionID: uuid.NewV7().String(),
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "dexter-test",
			Subject:   known.ID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(time.Minute)),
		},
	})
	if err != nil {
		t.Fatalf("Sign() error = %v", err)
	}

	tests := []struct {
		name    string
		prepare func(cfg *config.Config)
		wantErr error
	}{
		{"previous key: the ended session rejects the token",
			func(cfg *config.Config) { cfg.JWT.PreviousPublicKeys = []string{string(oldPublic)} }, apperrors.ErrInvalidToken},
		{"trusted key: accepted on the signature alone",
			func(cfg *config.Config) { cfg.JWT.TrustedPublicKeys = []string{string(oldPublic)} }, nil},
		{"listed as both: previous wins",
			func(cfg *config.Config) {
				cfg.JWT.PreviousPublicKeys = []string{string(oldPublic)}
				cfg.JWT.TrustedPublicKeys = []string{string(oldPublic)}
			}, apperrors.ErrInvalidToken},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tokenConfig(gin.DebugMode)
			cfg.JWT.PrivateKeyFile = filepath.Join(t.TempDir(), "jwt.dev.pem")
			cfg.SIWE = config.SIWEConfig{Domain: "app.example.com", URI: "https://app.example.com", ChainID: 1, NonceTTL: time.Minute}
			tt.prepare(cfg)

			client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr(), Protocol: 2, DisableIdentity: true})
			t.Cleanup(func() { _ = client.Close() })
			signer, err := ProvideTokenSigner(cfg)
			if err != nil {
				t.Fatalf("ProvideTokenSigner() error = %v", err)
			}
			verifier, err := ProvideTokenVerifier(cfg, signer)
			if err != nil {
				t.Fatalf("ProvideTokenVerifier() error = %v", err)
			}
			svc, err := ProvideSessionService(oneUserRepository{known: known}, cfg, signer, verifier, AuthStores{
				Sessions:   redisstore.NewSessionStore(client),
				Challenges: redisstore.NewChallengeStore(client),
			})
			if err != nil {
				t.Fatalf("ProvideSessionService() error = %v", err)
			}

			_, err = svc.Authenticate(t.Context(), token)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Authenticate() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
