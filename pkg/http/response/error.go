package response

import (
	"errors"

	apperrors "dexter/pkg/core/errors"

	"github.com/gin-gonic/gin"
)

// ErrorInfoType is the type URL of google.rpc.ErrorInfo, the kind of detail
// every error response carries.
const ErrorInfoType = "type.googleapis.com/google.rpc.ErrorInfo"

// ErrorResponse is the body of every error response, in the shape of Google's
// API error model (AIP-193):
//
//	{
//	  "error": {
//	    "code": 404,
//	    "message": "user not found",
//	    "status": "NOT_FOUND",
//	    "details": [
//	      {"@type": "type.googleapis.com/google.rpc.ErrorInfo", "reason": "USER_NOT_FOUND", "domain": "dexter"}
//	    ]
//	  }
//	}
//
// Clients branch and key translations on the reason; the message is for
// developers.
type ErrorResponse struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail describes one error.
type ErrorDetail struct {
	Code    int         `json:"code"`    // HTTP status code, the same as the response status line
	Message string      `json:"message"` // Developer-facing explanation, in English
	Status  string      `json:"status"`  // Canonical status (google.rpc.Code name), e.g. NOT_FOUND
	Details []ErrorInfo `json:"details"` // Machine-readable details; always carries one ErrorInfo
}

// Reason returns the reason of the error, as carried by its ErrorInfo. It is
// what a client branches on.
func (d ErrorDetail) Reason() string {
	for _, info := range d.Details {
		if info.Type == ErrorInfoType {
			return info.Reason
		}
	}
	return ""
}

// ErrorInfo is a google.rpc.ErrorInfo: the stable identity of the error.
type ErrorInfo struct {
	Type   string `json:"@type"`  // Always ErrorInfoType
	Reason string `json:"reason"` // Stable cause in UPPER_SNAKE_CASE, e.g. USER_NOT_FOUND
	Domain string `json:"domain"` // The system the reason belongs to
}

// Body returns the response body of an application error.
func Body(err *apperrors.Error) ErrorResponse {
	return ErrorResponse{
		Error: ErrorDetail{
			Code:    err.HTTPStatus(),
			Message: err.Message,
			Status:  string(err.Status),
			Details: []ErrorInfo{{Type: ErrorInfoType, Reason: err.Reason, Domain: apperrors.Domain}},
		},
	}
}

// Error sends an error response. An application error keeps its status, reason
// and message, also when wrapped with fmt.Errorf("...: %w", err); anything
// else is answered as a generic internal error, without the cause.
func Error(c *gin.Context, err error) {
	appErr, ok := errors.AsType[*apperrors.Error](err)
	if !ok {
		appErr = apperrors.ErrInternalServer
	}
	c.JSON(appErr.HTTPStatus(), Body(appErr))
}

// BadRequest sends a 400 error (INVALID_ARGUMENT) with the given message.
func BadRequest(c *gin.Context, message string) {
	Error(c, apperrors.ErrBadRequest.WithMessage(message))
}

// Unauthorized sends a 401 error (UNAUTHENTICATED) with the given message.
func Unauthorized(c *gin.Context, message string) {
	Error(c, apperrors.ErrUnauthorized.WithMessage(message))
}

// Forbidden sends a 403 error (PERMISSION_DENIED) with the given message.
func Forbidden(c *gin.Context, message string) {
	Error(c, apperrors.ErrForbidden.WithMessage(message))
}

// NotFound sends a 404 error (NOT_FOUND) with the given message.
func NotFound(c *gin.Context, message string) {
	Error(c, apperrors.ErrNotFound.WithMessage(message))
}

// Conflict sends a 409 error (ALREADY_EXISTS) with the given message.
func Conflict(c *gin.Context, message string) {
	Error(c, apperrors.ErrConflict.WithMessage(message))
}

// TooManyRequests sends a 429 error (RESOURCE_EXHAUSTED) with the given message.
func TooManyRequests(c *gin.Context, message string) {
	Error(c, apperrors.ErrTooManyRequests.WithMessage(message))
}

// InternalServerError sends a 500 error (INTERNAL) with the given message.
func InternalServerError(c *gin.Context, message string) {
	Error(c, apperrors.ErrInternalServer.WithMessage(message))
}
