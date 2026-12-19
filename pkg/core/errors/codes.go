package errors

// The reasons below are part of the API: clients branch and key translations
// on them. Add reasons freely; never rename or reuse one.

// Generic errors. Their reasons are pinned by the API contract
// (docs/api/contract.yaml, x-contract.errors).
var (
	ErrBadRequest     = New("INVALID_REQUEST", StatusInvalidArgument, "bad request")
	ErrUnauthorized   = New("UNAUTHENTICATED", StatusUnauthenticated, "unauthorized")
	ErrForbidden      = New("PERMISSION_DENIED", StatusPermissionDenied, "forbidden")
	ErrNotFound       = New("NOT_FOUND", StatusNotFound, "not found")
	ErrConflict       = New("ALREADY_EXISTS", StatusAlreadyExists, "conflict")
	ErrInternalServer = New("INTERNAL_ERROR", StatusInternal, "internal server error")
	// ErrTooManyRequests answers a client that exceeded a rate limit.
	ErrTooManyRequests = New("RATE_LIMIT_EXCEEDED", StatusResourceExhausted, "too many requests")
)

// User errors.
var (
	ErrUserNotFound      = New("USER_NOT_FOUND", StatusNotFound, "user not found")
	ErrUserAlreadyExists = New("USER_ALREADY_EXISTS", StatusAlreadyExists, "user already exists")
	ErrUserInactive      = New("USER_INACTIVE", StatusPermissionDenied, "user is inactive")
	ErrInvalidPassword   = New("INVALID_PASSWORD", StatusInvalidArgument, "invalid password")
)

// Authentication errors.
var (
	ErrInvalidCredentials = New("INVALID_CREDENTIALS", StatusUnauthenticated, "invalid credentials")
	ErrInvalidToken       = New("INVALID_TOKEN", StatusUnauthenticated, "invalid token")
	ErrTokenExpired       = New("TOKEN_EXPIRED", StatusUnauthenticated, "token expired")
	ErrMissingToken       = New("MISSING_TOKEN", StatusUnauthenticated, "missing authentication token")
)
