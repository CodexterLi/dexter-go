package wallet

import (
	"crypto/ecdsa"
	"errors"
	"fmt"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
)

var (
	// ErrInvalidSignature indicates an invalid signature.
	ErrInvalidSignature = errors.New("invalid signature")
	// ErrInvalidAddress indicates an invalid address.
	ErrInvalidAddress = errors.New("invalid address")
)

// VerifySignature verifies an EIP-191 ("personal_sign") signature of an EVM
// wallet, as produced by MetaMask and compatible wallets on any EVM chain.
// address: the wallet address (0x...)
// message: the original message
// signature: the signature (0x...)
func VerifySignature(address, message, signature string) error {
	// 1. Validate the address format
	if !common.IsHexAddress(address) {
		return ErrInvalidAddress
	}

	// 2. Construct the Ethereum signed message (EIP-191)
	// "\x19Ethereum Signed Message:\n" + len(message) + message
	hash := crypto.Keccak256Hash([]byte(fmt.Sprintf("\x19Ethereum Signed Message:\n%d%s", len(message), message)))

	// 3. Decode the signature
	sig, err := hexutil.Decode(signature)
	if err != nil {
		return fmt.Errorf("failed to decode signature: %w", err)
	}

	// 4. Adjust the v value (MetaMask returns v as 27 or 28; it must be converted to 0 or 1)
	if len(sig) != 65 {
		return ErrInvalidSignature
	}
	if sig[64] >= 27 {
		sig[64] -= 27
	}

	// 5. Recover the public key
	pubKey, err := crypto.SigToPub(hash.Bytes(), sig)
	if err != nil {
		return fmt.Errorf("failed to recover public key: %w", err)
	}

	// 6. Derive the address from the public key
	recoveredAddr := crypto.PubkeyToAddress(*pubKey)

	// 7. Compare addresses (case-insensitive)
	if !strings.EqualFold(recoveredAddr.Hex(), address) {
		return ErrInvalidSignature
	}

	return nil
}

// ChecksumAddress returns an address in EIP-55 mixed-case checksum form, the
// form wallets display and Sign-In with Ethereum messages must carry.
func ChecksumAddress(address string) (string, error) {
	if !common.IsHexAddress(address) {
		return "", ErrInvalidAddress
	}
	return common.HexToAddress(address).Hex(), nil
}

// NormalizeAddress normalizes an address by converting it to lowercase.
func NormalizeAddress(address string) string {
	return strings.ToLower(address)
}

// IsValidAddress reports whether the given string is a valid Ethereum address.
func IsValidAddress(address string) bool {
	return common.IsHexAddress(address)
}

// PublicKeyToAddress derives the address from a public key.
func PublicKeyToAddress(pubKey *ecdsa.PublicKey) string {
	return crypto.PubkeyToAddress(*pubKey).Hex()
}
