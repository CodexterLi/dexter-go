package auth

import (
	"testing"
	"time"
)

func signInMessage() SignInMessage {
	return SignInMessage{
		Domain:    "app.example.com",
		Address:   "0x52908400098527886E0F7030069857D2E4169EE7",
		Statement: "Sign in to Dexter.",
		URI:       "https://app.example.com",
		ChainID:   56,
		Nonce:     "0f3a9c5d7e1b2a4c",
		IssuedAt:  time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		ExpiresAt: time.Date(2026, 1, 2, 3, 9, 5, 0, time.UTC),
	}
}

// TestSignInMessage_String pins the EIP-4361 layout byte for byte: wallets
// parse it, and the signature covers every character.
func TestSignInMessage_String(t *testing.T) {
	want := "app.example.com wants you to sign in with your Ethereum account:\n" +
		"0x52908400098527886E0F7030069857D2E4169EE7\n" +
		"\n" +
		"Sign in to Dexter.\n" +
		"\n" +
		"URI: https://app.example.com\n" +
		"Version: 1\n" +
		"Chain ID: 56\n" +
		"Nonce: 0f3a9c5d7e1b2a4c\n" +
		"Issued At: 2026-01-02T03:04:05Z\n" +
		"Expiration Time: 2026-01-02T03:09:05Z"

	if got := signInMessage().String(); got != want {
		t.Errorf("String() =\n%q\nwant\n%q", got, want)
	}
}

func TestSignInMessage_String_WithoutStatement(t *testing.T) {
	message := signInMessage()
	message.Statement = ""

	// EIP-4361 keeps both blank lines when the statement is left out.
	want := "app.example.com wants you to sign in with your Ethereum account:\n" +
		"0x52908400098527886E0F7030069857D2E4169EE7\n" +
		"\n" +
		"\n" +
		"URI: https://app.example.com\n" +
		"Version: 1\n" +
		"Chain ID: 56\n" +
		"Nonce: 0f3a9c5d7e1b2a4c\n" +
		"Issued At: 2026-01-02T03:04:05Z\n" +
		"Expiration Time: 2026-01-02T03:09:05Z"

	if got := message.String(); got != want {
		t.Errorf("String() =\n%q\nwant\n%q", got, want)
	}
}

func TestSignInMessage_String_UsesUTC(t *testing.T) {
	message := signInMessage()
	message.IssuedAt = message.IssuedAt.In(time.FixedZone("UTC+8", 8*3600))

	if got, want := message.String(), signInMessage().String(); got != want {
		t.Errorf("the same instant in another zone rendered differently:\n%q\nwant\n%q", got, want)
	}
}

func TestSignInAddress(t *testing.T) {
	if got := SignInAddress(signInMessage().String()); got != "0x52908400098527886E0F7030069857D2E4169EE7" {
		t.Errorf("SignInAddress() = %q, want the address the message was made for", got)
	}
	for _, text := range []string{"", "one line only"} {
		if got := SignInAddress(text); got != "" {
			t.Errorf("SignInAddress(%q) = %q, want empty", text, got)
		}
	}
}

func TestSignInNonce(t *testing.T) {
	tests := []struct {
		name    string
		message string
		want    string
		wantOK  bool
	}{
		{name: "rendered message", message: signInMessage().String(), want: "0f3a9c5d7e1b2a4c", wantOK: true},
		{name: "legacy free-form message", message: "Sign this message to login: abc"},
		{name: "empty nonce", message: "Nonce: \nIssued At: now"},
		{name: "nonce not at the start of a line", message: "URI: x Nonce: abc"},
		{name: "empty", message: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := SignInNonce(tt.message)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("SignInNonce() = %q, %v, want %q, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
