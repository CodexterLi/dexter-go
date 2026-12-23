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
	if !common.IsHexAddress(address) {
		return ErrInvalidAddress
	}

	// EIP-191 personal_sign prefix: "\x19Ethereum Signed Message:\n" + len(message) + message.
	hash := crypto.Keccak256Hash([]byte(fmt.Sprintf("\x19Ethereum Signed Message:\n%d%s", len(message), message)))

	sig, err := hexutil.Decode(signature)
	if err != nil {
		return fmt.Errorf("failed to decode signature: %w", err)
	}

	if len(sig) != 65 {
		return ErrInvalidSignature
	}
	// MetaMask returns v as 27 or 28; go-ethereum expects 0 or 1.
	if sig[64] >= 27 {
		sig[64] -= 27
	}

	pubKey, err := crypto.SigToPub(hash.Bytes(), sig)
	if err != nil {
		return fmt.Errorf("failed to recover public key: %w", err)
	}

	recoveredAddr := crypto.PubkeyToAddress(*pubKey)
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
