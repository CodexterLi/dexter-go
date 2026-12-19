package crypto

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

// NormalizePrivateKey normalizes a private key by stripping the 0x prefix if
// present, since crypto.HexToECDSA expects a hex string without the prefix.
func NormalizePrivateKey(privateKey string) string {
	return strings.TrimPrefix(privateKey, "0x")
}

// GenerateNonce generates a random nonce (used for wallet signing).
func GenerateNonce() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}
