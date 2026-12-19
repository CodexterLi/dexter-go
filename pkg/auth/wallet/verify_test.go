package wallet

import (
	"crypto/ecdsa"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/crypto"
)

// personalSign signs a message the way a wallet's personal_sign does. v27
// selects the 27/28 recovery ID wallets return over the raw 0/1.
func personalSign(t *testing.T, key *ecdsa.PrivateKey, message string, v27 bool) string {
	t.Helper()
	digest := crypto.Keccak256(fmt.Appendf(nil, "\x19Ethereum Signed Message:\n%d%s", len(message), message))
	signature, err := crypto.Sign(digest, key)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	if v27 {
		signature[64] += 27
	}
	return "0x" + hex.EncodeToString(signature)
}

func TestVerifySignature(t *testing.T) {
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	other, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	address := crypto.PubkeyToAddress(key.PublicKey).Hex()
	const message = "example.com wants you to sign in with your Ethereum account:\nline two"
	valid := personalSign(t, key, message, true)

	tests := []struct {
		name      string
		address   string
		message   string
		signature string
		wantErr   bool
	}{
		{name: "wallet-style recovery ID", address: address, message: message, signature: valid},
		{name: "raw recovery ID", address: address, message: message, signature: personalSign(t, key, message, false)},
		{name: "lower-case address", address: strings.ToLower(address), message: message, signature: valid},
		{name: "another message", address: address, message: message + "!", signature: valid, wantErr: true},
		{name: "another signer", address: address, message: message, signature: personalSign(t, other, message, true), wantErr: true},
		{name: "another address", address: crypto.PubkeyToAddress(other.PublicKey).Hex(), message: message, signature: valid, wantErr: true},
		{name: "truncated signature", address: address, message: message, signature: valid[:100], wantErr: true},
		{name: "not hex", address: address, message: message, signature: "0xsignature", wantErr: true},
		{name: "empty signature", address: address, message: message, signature: "", wantErr: true},
		{name: "malformed address", address: "0x1234", message: message, signature: valid, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := VerifySignature(tt.address, tt.message, tt.signature)
			if (err != nil) != tt.wantErr {
				t.Fatalf("VerifySignature() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestChecksumAddress(t *testing.T) {
	// Test vectors from EIP-55.
	for _, want := range []string{
		"0x52908400098527886E0F7030069857D2E4169EE7",
		"0xde709f2102306220921060314715629080e2fb77",
		"0x5aAeb6053F3E94C9b9A09f33669435E7Ef1BeAed",
		"0xfB6916095ca1df60bB79Ce92cE3Ea74c37c5d359",
	} {
		for _, input := range []string{want, strings.ToLower(want), "0x" + strings.ToUpper(want[2:])} {
			got, err := ChecksumAddress(input)
			if err != nil || got != want {
				t.Errorf("ChecksumAddress(%q) = %q, %v, want %q", input, got, err, want)
			}
		}
	}

	for _, input := range []string{"", "0x1234", "0x" + strings.Repeat("z", 40)} {
		if _, err := ChecksumAddress(input); !errors.Is(err, ErrInvalidAddress) {
			t.Errorf("ChecksumAddress(%q) error = %v, want %v", input, err, ErrInvalidAddress)
		}
	}
}
