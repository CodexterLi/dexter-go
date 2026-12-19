// Package errors defines the application's errors in the shape of Google's API
// error model (AIP-193): every error has a canonical status, the set gRPC and
// HTTP APIs share, and a reason, a stable name of the specific cause that
// clients branch and key translations on.
package errors

import (
	"fmt"
	"net/http"
)

// Domain names the system the reasons belong to. It is sent with every error,
// so a client that talks to several systems can tell whose reason it holds.
const Domain = "dexter"

// Status is a canonical error status: one of the google.rpc.Code names.
type Status string

// The statuses in use. Add one from google.rpc.Code when an error needs it,
// together with its HTTP mapping in HTTPStatus.
const (
	StatusInvalidArgument   Status = "INVALID_ARGUMENT"
	StatusUnauthenticated   Status = "UNAUTHENTICATED"
	StatusPermissionDenied  Status = "PERMISSION_DENIED"
	StatusNotFound          Status = "NOT_FOUND"
	StatusAlreadyExists     Status = "ALREADY_EXISTS"
	StatusResourceExhausted Status = "RESOURCE_EXHAUSTED"
	StatusInternal          Status = "INTERNAL"
)

// HTTPStatus returns the HTTP status code a status is answered with, following
// Google's mapping. An unknown status is a server error.
func (s Status) HTTPStatus() int {
	switch s {
	case StatusInvalidArgument:
		return http.StatusBadRequest
	case StatusUnauthenticated:
		return http.StatusUnauthorized
	case StatusPermissionDenied:
		return http.StatusForbidden
	case StatusNotFound:
		return http.StatusNotFound
	case StatusAlreadyExists:
		return http.StatusConflict
	case StatusResourceExhausted:
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

// Error is an application error.
type Error struct {
	// Reason is the stable, machine-readable cause in UPPER_SNAKE_CASE. It is
	// the error's identity: clients branch and key translations on it, so a
	// reason is never renamed once released.
	Reason string
	// Status is the canonical status. It decides the HTTP status code.
	Status Status
	// Message explains the error to a developer, in English. It may be made
	// more specific per occurrence (WithMessage); it is not a translation key.
	Message string
}

// New creates an application error.
func New(reason string, status Status, message string) *Error {
	return &Error{Reason: reason, Status: status, Message: message}
}

func (e *Error) Error() string {
	return fmt.Sprintf("[%s] %s", e.Reason, e.Message)
}

// Is reports whether target is an application error with the same reason, so
// an error derived with WithMessage still matches the sentinel it came from
// under errors.Is.
func (e *Error) Is(target error) bool {
	other, ok := target.(*Error)
	return ok && other.Reason == e.Reason
}

// HTTPStatus returns the HTTP status code the error is answered with.
func (e *Error) HTTPStatus() int {
	return e.Status.HTTPStatus()
}

// WithMessage returns a copy of the error with a message that says what
// happened this time. The receiver is left unmodified, so it is safe to derive
// from the package-level sentinel errors defined in codes.go.
func (e *Error) WithMessage(message string) *Error {
	clone := *e
	clone.Message = message
	return &clone
}
