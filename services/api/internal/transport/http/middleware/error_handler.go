package middleware

import (
	"errors"

	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/http/response"
	"dexter/services/api/internal/domain/apikey"
	"dexter/services/api/internal/domain/passkey"
	"dexter/services/api/internal/domain/user"

	"github.com/gin-gonic/gin"
)

// errAPIKeyNotFound reuses the generic not-found reason with a message naming
// the resource: API keys have no reason of their own in codes.go.
var errAPIKeyNotFound = apperrors.ErrNotFound.WithMessage("api key not found")

// errPasskeyNotFound does the same for passkeys.
var errPasskeyNotFound = apperrors.ErrNotFound.WithMessage("passkey not found")

// +scaffold:error-vars (make new-domain adds the not-found error of a new domain above this line)

// ErrorHandler converts errors registered on gin.Context by handlers into standard HTTP responses.
func ErrorHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()

		if c.Writer.Written() || len(c.Errors) == 0 {
			return
		}

		response.Error(c, toAppError(c.Errors.Last().Err))
	}
}

// toAppError translates domain sentinel errors into the application errors that
// carry their business code and HTTP status. Without it a sentinel such as
// user.ErrNotFound would reach the client as a generic 500 instead of a 404.
//
// An error that already carries an application error is returned unchanged, so
// the application layer can still pick a more specific code. Register every new
// domain sentinel here; unmapped errors stay a 500.
func toAppError(err error) error {
	if _, ok := errors.AsType[*apperrors.Error](err); ok {
		return err
	}

	switch {
	case errors.Is(err, user.ErrNotFound):
		return apperrors.ErrUserNotFound
	case errors.Is(err, user.ErrAlreadyExists):
		return apperrors.ErrUserAlreadyExists
	case errors.Is(err, apikey.ErrNotFound):
		return errAPIKeyNotFound
	case errors.Is(err, passkey.ErrNotFound):
		return errPasskeyNotFound
	// +scaffold:errors (make new-domain maps the sentinel of a new domain above this line)
	default:
		return err
	}
}
