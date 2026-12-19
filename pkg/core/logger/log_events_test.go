package logger

import (
	"strings"
	"testing"
	"time"
)

func TestBuildLogBox(t *testing.T) {
	now := time.Date(2026, 1, 28, 10, 30, 0, 0, time.Local)

	got := BuildLogBox(
		"gRPC Request: StoreEncryptedKey",
		map[string]any{
			"user_id":        123,
			"private_key":    "abcdefghijklmnopqrstuvwxyz",
			"wallet_address": "0xabc",
		},
		WithLogBoxStatus(true),
		withLogBoxTime(now),
	)

	checks := []string{
		"[2026-01-28 10:30:00] gRPC Request: StoreEncryptedKey (success)",
		"private_key:       abcdefgh...stuvwxyz (len=26)",
		"user_id:           123",
		"wallet_address:    0xabc",
	}

	for _, check := range checks {
		if !strings.Contains(got, check) {
			t.Fatalf("BuildLogBox() missing %q in:\n%s", check, got)
		}
	}
}

func TestBuildLogBox_CustomMaskFields(t *testing.T) {
	got := BuildLogBox(
		"API Request: Test",
		map[string]any{"wallet_address": "0x1234567890abcdef"},
		WithLogBoxMaskFields(map[string]struct{}{"wallet_address": {}}),
		withLogBoxTime(time.Date(2026, 1, 28, 10, 30, 0, 0, time.Local)),
	)

	if !strings.Contains(got, "wallet_address:    0x123456...90abcdef (len=18)") {
		t.Fatalf("BuildLogBox() did not mask custom field:\n%s", got)
	}
}

func TestMaskSensitive(t *testing.T) {
	tests := []struct {
		name         string
		value        string
		visibleChars int
		want         string
	}{
		{name: "long", value: "abcdefghijklmnopqrstuvwxyz", visibleChars: 8, want: "abcdefgh...stuvwxyz (len=26)"},
		{name: "short", value: "secret", visibleChars: 8, want: "******"},
		{name: "default visible chars", value: "abcdefghijklmnopqrstuvwxyz", visibleChars: 0, want: "abcdefgh...stuvwxyz (len=26)"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MaskSensitive(tt.value, tt.visibleChars); got != tt.want {
				t.Fatalf("MaskSensitive() = %q, want %q", got, tt.want)
			}
		})
	}
}
