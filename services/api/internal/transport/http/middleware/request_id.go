package middleware

import (
	"dexter/pkg/http/httputil"

	"github.com/gin-gonic/gin"
)

// RequestID gives every request an ID: it adopts a well-formed X-Request-ID
// sent by the gateway or client and generates one otherwise. The ID is stored
// in the request context (read it with httputil.RequestIDFromContext) and
// echoed in the X-Request-ID response header, so a client report, the access
// log and application logs can be matched to each other.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader(httputil.HeaderRequestID)
		if !httputil.ValidRequestID(id) {
			id = httputil.NewRequestID()
		}

		c.Request = c.Request.WithContext(httputil.ContextWithRequestID(c.Request.Context(), id))
		c.Header(httputil.HeaderRequestID, id)

		c.Next()
	}
}
