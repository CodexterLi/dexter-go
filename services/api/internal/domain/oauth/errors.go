package oauth

import "errors"

// Error codes of RFC 6749 (sections 4.1.2.1 and 5.2) and RFC 8707.
const (
	CodeInvalidRequest          = "invalid_request"
	CodeInvalidClient           = "invalid_client"
	CodeInvalidGrant            = "invalid_grant"
	CodeInvalidScope            = "invalid_scope"
	CodeInvalidTarget           = "invalid_target"
	CodeUnsupportedGrantType    = "unsupported_grant_type"
	CodeUnsupportedResponseType = "unsupported_response_type"
	CodeAccessDenied            = "access_denied"
)

// Error is a refusal in the vocabulary of the protocol: the code is what a
// client branches on, the description tells its developer what was wrong.
type Error struct {
	Code        string
	Description string
}

// NewError returns a protocol error.
func NewError(code, description string) *Error {
	return &Error{Code: code, Description: description}
}

// Error implements the error interface.
func (e *Error) Error() string {
	return e.Code + ": " + e.Description
}

// ErrClientUnavailable means a client's metadata document could not be fetched
// right now (network failure, timeout). Unlike a document that is wrong, the
// same request may succeed later.
var ErrClientUnavailable = errors.New("client metadata temporarily unavailable")
