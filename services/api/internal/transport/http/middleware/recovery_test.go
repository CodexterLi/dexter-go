package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apperrors "dexter/pkg/core/errors"
	"dexter/pkg/http/httputil"
	"dexter/pkg/http/response"

	"github.com/gin-gonic/gin"
)

// serveRecovering runs the handler behind RequestID and Recovery. A panic that
// escapes the middleware fails the test instead of crashing the test binary.
func serveRecovering(t *testing.T, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(RequestID(), Recovery())
	r.GET("/", handler)

	rec := httptest.NewRecorder()
	func() {
		defer func() {
			if escaped := recover(); escaped != nil {
				t.Fatalf("panic escaped the Recovery middleware: %v", escaped)
			}
		}()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	}()
	return rec
}

// TestRecovery_AnswersPanicWith500 is a regression test: recover() used to be
// called inside a helper rather than directly in the deferred function, where
// it always returns nil, so a handler panic was never recovered and the client
// got a dropped connection instead of a 500.
func TestRecovery_AnswersPanicWith500(t *testing.T) {
	rec := serveRecovering(t, func(*gin.Context) { panic("boom: dsn=postgres://user:secret@db") })

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	var body response.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	if body.Error.Reason() != apperrors.ErrInternalServer.Reason {
		t.Errorf("reason = %q, want %q", body.Error.Reason(), apperrors.ErrInternalServer.Reason)
	}
	if body.Error.Message != "internal server error" {
		t.Errorf("message = %q, want %q", body.Error.Message, "internal server error")
	}
	if strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("response leaked the panic value: %s", rec.Body.String())
	}
	if rec.Header().Get(httputil.HeaderRequestID) == "" {
		t.Error("the 500 response has no X-Request-ID header")
	}
}

// TestRecovery_KeepsWrittenResponse covers a panic after the handler already
// answered: the response on the wire must not get a second body appended.
func TestRecovery_KeepsWrittenResponse(t *testing.T) {
	rec := serveRecovering(t, func(c *gin.Context) {
		response.OK(c, gin.H{"ok": true})
		panic("late failure")
	})

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Body.String(); got != `{"ok":true}` {
		t.Errorf("body = %s, want the handler's own response only", got)
	}
}

func TestRecovery_PassesThroughWithoutPanic(t *testing.T) {
	rec := serveRecovering(t, func(c *gin.Context) { c.Status(http.StatusNoContent) })

	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
}
