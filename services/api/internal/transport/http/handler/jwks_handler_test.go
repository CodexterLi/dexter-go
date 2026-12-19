package handler

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	pkgjwt "dexter/pkg/auth/jwt"

	"github.com/gin-gonic/gin"
)

func TestJWKSHandler_Get(t *testing.T) {
	gin.SetMode(gin.TestMode)

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	signer := pkgjwt.NewSigner(key)
	verifier, err := pkgjwt.NewVerifier("dexter-test", signer.PublicKey())
	if err != nil {
		t.Fatalf("NewVerifier() error = %v", err)
	}

	r := gin.New()
	r.GET(pkgjwt.JWKSPath, NewJWKSHandler(verifier).Get)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, pkgjwt.JWKSPath, nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=300" {
		t.Errorf("Cache-Control = %q, want a short public cache lifetime", got)
	}
	var set pkgjwt.JWKS
	if err := json.Unmarshal(rec.Body.Bytes(), &set); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	if len(set.Keys) != 1 || set.Keys[0].Kid != pkgjwt.KeyID(signer.PublicKey()) {
		t.Errorf("keys = %+v, want the server's public key", set.Keys)
	}
	// The private scalar of an OKP key would be the "d" member.
	if strings.Contains(rec.Body.String(), `"d"`) {
		t.Errorf("response exposes a private key member: %s", rec.Body.String())
	}
}
