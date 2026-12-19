package middleware

import (
	"dexter/pkg/core/telemetry"
	"dexter/pkg/http/httputil"
	"dexter/pkg/http/response"

	"github.com/gin-gonic/gin"
)

// Recovery is the HTTP panic recovery middleware: it logs the panic, records
// it on the request's span and answers with a generic 500 instead of letting
// the connection drop.
func Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			// recover must be called here, directly in the deferred function;
			// from inside a helper it returns nil and the panic keeps unwinding.
			recovered := recover()
			if recovered == nil {
				return
			}

			ctx := c.Request.Context()
			httputil.LogPanic(ctx, recovered, &httputil.RequestInfo{
				Method: c.Request.Method,
				Path:   c.Request.URL.Path,
			})
			telemetry.RecordPanic(ctx, recovered)
			if !c.Writer.Written() {
				response.InternalServerError(c, "internal server error")
			}
			c.Abort()
		}()
		c.Next()
	}
}
