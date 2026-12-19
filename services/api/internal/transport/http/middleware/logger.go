package middleware

import (
	"time"

	"dexter/pkg/http/httputil"

	"github.com/gin-gonic/gin"
)

// Logger is the HTTP request logging middleware.
func Logger() gin.HandlerFunc {
	return func(c *gin.Context) {
		startTime := time.Now()
		path := c.Request.URL.Path
		method := c.Request.Method

		// Process the request
		c.Next()

		// Log the request
		httputil.LogRequest(c.Request.Context(), &httputil.RequestInfo{
			Method:     method,
			Path:       path,
			StatusCode: c.Writer.Status(),
			ClientIP:   c.ClientIP(),
			Latency:    time.Since(startTime),
			UserAgent:  c.Request.UserAgent(),
			ErrorMessage: func() string {
				if len(c.Errors) > 0 {
					return c.Errors.String()
				}
				return ""
			}(),
		})
	}
}
