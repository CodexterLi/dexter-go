package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"uuid"

	"dexter/pkg/http/httputil"

	"github.com/gin-gonic/gin"
)

func TestRequestID(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name     string
		incoming string
		adopted  bool
	}{
		{name: "generates an ID when the request has none", incoming: ""},
		{name: "adopts a well-formed incoming ID", incoming: "gateway-req_01.A", adopted: true},
		{name: "replaces a malformed incoming ID", incoming: "abc\ninjected=1"},
		{name: "replaces an oversized incoming ID", incoming: strings.Repeat("a", 65)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var seen string
			r := gin.New()
			r.Use(RequestID())
			r.GET("/", func(c *gin.Context) {
				seen = httputil.RequestIDFromContext(c.Request.Context())
				c.Status(http.StatusNoContent)
			})

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.incoming != "" {
				req.Header.Set(httputil.HeaderRequestID, tt.incoming)
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			got := rec.Header().Get(httputil.HeaderRequestID)
			if got == "" {
				t.Fatal("response has no X-Request-ID header")
			}
			if seen != got {
				t.Errorf("handler saw request ID %q, response header carries %q", seen, got)
			}
			if tt.adopted {
				if got != tt.incoming {
					t.Errorf("request ID = %q, want the incoming %q", got, tt.incoming)
				}
				return
			}
			if got == tt.incoming {
				t.Errorf("request ID = %q, want the incoming value to be replaced", got)
			}
			if _, err := uuid.Parse(got); err != nil {
				t.Errorf("generated request ID %q is not a UUID: %v", got, err)
			}
		})
	}
}
