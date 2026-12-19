package errors

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"testing"
)

// TestWithMessageDoesNotMutateSentinel is a regression test ensuring that
// WithMessage returns a copy and never pollutes the package-level sentinel
// errors shared across requests.
func TestWithMessageDoesNotMutateSentinel(t *testing.T) {
	original := *ErrUserNotFound

	derived := ErrUserNotFound.WithMessage("user 42 does not exist")

	if derived == ErrUserNotFound {
		t.Fatal("WithMessage must return a new instance, not the receiver")
	}
	if derived.Message != "user 42 does not exist" {
		t.Fatalf("derived.Message = %q, want the new message", derived.Message)
	}
	// The sentinel must remain untouched, also after chained calls.
	_ = derived.WithMessage("again").WithMessage("and again")
	if *ErrUserNotFound != original {
		t.Fatalf("sentinel changed: %+v, want %+v", *ErrUserNotFound, original)
	}
	// The copy keeps what identifies the error.
	if derived.Reason != original.Reason || derived.Status != original.Status {
		t.Fatalf("derived error lost its reason or status: %+v", derived)
	}
}

// TestError_Is checks that an error derived from a sentinel still matches it
// under errors.Is, which is how callers are told to match errors.
func TestError_Is(t *testing.T) {
	derived := ErrInvalidCredentials.WithMessage("signature does not match the wallet")
	wrapped := fmt.Errorf("login: %w", derived)

	if !errors.Is(derived, ErrInvalidCredentials) || !errors.Is(wrapped, ErrInvalidCredentials) {
		t.Error("an error derived with WithMessage no longer matches its sentinel")
	}
	if errors.Is(derived, ErrInvalidToken) {
		t.Error("errors with different reasons match each other")
	}
	if errors.Is(derived, errors.New("invalid credentials")) {
		t.Error("an application error matches a plain error")
	}
}

// TestStatus_HTTPStatus pins Google's status-to-HTTP mapping for the statuses in use.
func TestStatus_HTTPStatus(t *testing.T) {
	tests := map[Status]int{
		StatusInvalidArgument:   http.StatusBadRequest,
		StatusUnauthenticated:   http.StatusUnauthorized,
		StatusPermissionDenied:  http.StatusForbidden,
		StatusNotFound:          http.StatusNotFound,
		StatusAlreadyExists:     http.StatusConflict,
		StatusResourceExhausted: http.StatusTooManyRequests,
		StatusInternal:          http.StatusInternalServerError,
		Status("SOMETHING_NEW"): http.StatusInternalServerError,
	}
	for status, want := range tests {
		if got := status.HTTPStatus(); got != want {
			t.Errorf("%s.HTTPStatus() = %d, want %d", status, got, want)
		}
	}
}

// sentinels lists every error defined in codes.go.
var sentinels = []*Error{
	ErrBadRequest, ErrUnauthorized, ErrForbidden, ErrNotFound, ErrConflict, ErrInternalServer, ErrTooManyRequests,
	ErrUserNotFound, ErrUserAlreadyExists, ErrUserInactive, ErrInvalidPassword,
	ErrInvalidCredentials, ErrInvalidToken, ErrTokenExpired, ErrMissingToken,
}

// TestReasons guards what clients rely on: a reason identifies exactly one
// error, and is written the one way the error model prescribes.
func TestReasons(t *testing.T) {
	format := regexp.MustCompile(`^[A-Z][A-Z0-9]*(_[A-Z0-9]+)*$`)
	seen := map[string]bool{}

	for _, err := range sentinels {
		if !format.MatchString(err.Reason) {
			t.Errorf("reason %q is not UPPER_SNAKE_CASE", err.Reason)
		}
		if seen[err.Reason] {
			t.Errorf("reason %q is used by two errors", err.Reason)
		}
		seen[err.Reason] = true
		if err.Message == "" {
			t.Errorf("%s has no message", err.Reason)
		}
		if code := err.HTTPStatus(); code < 400 {
			t.Errorf("%s maps to HTTP %d", err.Reason, code)
		}
	}
}
