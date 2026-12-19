package common

import "uuid"

// IDParam binds a resource ID from the URI path.
//
// The parser option makes Gin decode the value through uuid.UUID's
// encoding.TextUnmarshaler, so malformed IDs are rejected at the binding step;
// binding:"required" additionally rejects the nil UUID.
type IDParam struct {
	ID uuid.UUID `uri:"id,parser=encoding.TextUnmarshaler" binding:"required"`
}
