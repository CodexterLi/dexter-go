package bootstrap

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"

	pkgjwt "dexter/pkg/auth/jwt"
	"dexter/pkg/core/logger"
	"dexter/services/api/internal/config"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// devSigningKeyFile is where a development signing key is created when the
// configuration names none. *.pem is git-ignored.
const devSigningKeyFile = "config/jwt.dev.pem"

// ProvideTokenSigner provides the signer of the tokens this binary issues.
func ProvideTokenSigner(cfg *config.Config) (*pkgjwt.Signer, error) {
	key, err := loadSigningKey(cfg)
	if err != nil {
		return nil, err
	}
	return pkgjwt.NewSigner(key), nil
}

// ProvideTokenVerifier provides the verifier of incoming tokens. It accepts
// tokens signed with this binary's own key, with the keys it signed with before
// a rotation (jwt.previous_public_keys) and with the keys of other issuers
// (jwt.trusted_public_keys). All of them are published in the JWKS.
func ProvideTokenVerifier(cfg *config.Config, signer *pkgjwt.Signer) (*pkgjwt.Verifier, error) {
	previous, err := previousSigningKeys(cfg)
	if err != nil {
		return nil, err
	}
	trusted, err := parsePublicKeys("jwt.trusted_public_keys", cfg.JWT.TrustedPublicKeys)
	if err != nil {
		return nil, err
	}

	keys := append([]ed25519.PublicKey{signer.PublicKey()}, previous...)
	verifier, err := pkgjwt.NewVerifier(cfg.JWT.Issuer, append(keys, trusted...)...)
	if err != nil {
		return nil, fmt.Errorf("jwt: %w", err)
	}
	return verifier, nil
}

// previousSigningKeys returns the public keys this binary signed tokens with
// before a key rotation (jwt.previous_public_keys). The authentication service
// treats their tokens as its own, which is what tells them apart from
// jwt.trusted_public_keys: a key listed in both counts as a previous key.
func previousSigningKeys(cfg *config.Config) ([]ed25519.PublicKey, error) {
	return parsePublicKeys("jwt.previous_public_keys", cfg.JWT.PreviousPublicKeys)
}

// parsePublicKeys parses the public keys of one configuration list; setting
// names the list in the error of a malformed entry.
func parsePublicKeys(setting string, texts []string) ([]ed25519.PublicKey, error) {
	keys := make([]ed25519.PublicKey, 0, len(texts))
	for i, text := range texts {
		key, err := pkgjwt.ParsePublicKey(text)
		if err != nil {
			return nil, fmt.Errorf("%s[%d]: %w", setting, i, err)
		}
		keys = append(keys, key)
	}
	return keys, nil
}

// loadSigningKey returns the Ed25519 key tokens are signed with.
//
// jwt.private_key wins over jwt.private_key_file. In release mode one of them
// must provide a key: starting with a missing or malformed key is refused, so
// a deployment can never run on a placeholder. In development a key is created
// once at the configured file (or devSigningKeyFile) and reused, so sessions
// survive restarts without any setup.
func loadSigningKey(cfg *config.Config) (ed25519.PrivateKey, error) {
	if cfg.JWT.PrivateKey != "" {
		key, err := pkgjwt.ParsePrivateKey(cfg.JWT.PrivateKey)
		if err != nil {
			return nil, fmt.Errorf("jwt.private_key: %w", err)
		}
		return key, nil
	}

	path := cfg.JWT.PrivateKeyFile
	if cfg.Server.Mode == gin.ReleaseMode {
		if path == "" {
			return nil, errors.New("jwt.private_key or jwt.private_key_file is required in release mode")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("jwt.private_key_file: %w", err)
		}
		key, err := pkgjwt.ParsePrivateKey(string(data))
		if err != nil {
			return nil, fmt.Errorf("jwt.private_key_file %s: %w", path, err)
		}
		return key, nil
	}

	if path == "" {
		path = devSigningKeyFile
	}
	key, created, err := pkgjwt.LoadOrCreatePrivateKey(path)
	if err != nil {
		return nil, fmt.Errorf("jwt.private_key_file: %w", err)
	}
	if created {
		logger.Warn("Created a development JWT signing key; set jwt.private_key or jwt.private_key_file in production",
			zap.String("file", path))
	}
	return key, nil
}
