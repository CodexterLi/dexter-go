package httputil

import (
	"context"
	"strings"
	"testing"
	"uuid"
)

func TestNewRequestID(t *testing.T) {
	first, second := NewRequestID(), NewRequestID()

	if first == second {
		t.Fatalf("NewRequestID() returned %q twice", first)
	}
	for _, id := range []string{first, second} {
		if _, err := uuid.Parse(id); err != nil {
			t.Errorf("NewRequestID() = %q, not a UUID: %v", id, err)
		}
		if !ValidRequestID(id) {
			t.Errorf("NewRequestID() = %q, rejected by ValidRequestID", id)
		}
	}
}

func TestValidRequestID(t *testing.T) {
	tests := []struct {
		name string
		id   string
		want bool
	}{
		{"uuid", "019a2b31-fa82-7e7a-9ab2-b543809a7f16", true},
		{"letters digits and separators", "req_01.ABC-xyz", true},
		{"longest accepted", strings.Repeat("a", 64), true},
		{"empty", "", false},
		{"too long", strings.Repeat("a", 65), false},
		{"space", "abc def", false},
		{"newline (log injection)", "abc\ninjected=1", false},
		{"quote", `abc"def`, false},
		{"non-ASCII", "请求", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidRequestID(tt.id); got != tt.want {
				t.Errorf("ValidRequestID(%q) = %v, want %v", tt.id, got, tt.want)
			}
		})
	}
}

func TestRequestIDContext(t *testing.T) {
	if got := RequestIDFromContext(context.Background()); got != "" {
		t.Errorf("RequestIDFromContext(empty context) = %q, want empty", got)
	}

	ctx := ContextWithRequestID(context.Background(), "req-1")
	if got := RequestIDFromContext(ctx); got != "req-1" {
		t.Errorf("RequestIDFromContext() = %q, want %q", got, "req-1")
	}
}
