package oauth

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
)

func TestClient_AllowsRedirect(t *testing.T) {
	client := &Client{
		ID:   "agent",
		Name: "Agent",
		RedirectURIs: []string{
			"https://agent.example.com/oauth/callback",
			"http://127.0.0.1/callback",
			"http://localhost:7777/cb?x=1",
		},
	}

	tests := []struct {
		name string
		uri  string
		want bool
	}{
		{"registered exactly", "https://agent.example.com/oauth/callback", true},
		{"loopback on any port", "http://127.0.0.1:51234/callback", true},
		{"loopback without a port", "http://127.0.0.1/callback", true},
		{"localhost on another port", "http://localhost:9/cb?x=1", true},

		{"https on another port", "https://agent.example.com:8443/oauth/callback", false},
		{"https with another path", "https://agent.example.com/oauth/callback/x", false},
		{"https with a query added", "https://agent.example.com/oauth/callback?next=evil", false},
		{"https with a trailing slash", "https://agent.example.com/oauth/callback/", false},
		{"another host with the registered one as prefix", "https://agent.example.com.evil.net/oauth/callback", false},
		{"userinfo trick", "https://agent.example.com@evil.net/oauth/callback", false},
		{"loopback with another path", "http://127.0.0.1:51234/other", false},
		{"loopback with another query", "http://localhost:9/cb?x=2", false},
		{"another loopback name than registered", "http://localhost:51234/callback", false},
		{"plain http elsewhere", "http://agent.example.com/oauth/callback", false},
		{"fragment", "https://agent.example.com/oauth/callback#x", false},
		{"empty", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := client.AllowsRedirect(tt.uri); got != tt.want {
				t.Errorf("AllowsRedirect(%q) = %v, want %v", tt.uri, got, tt.want)
			}
		})
	}
}

func TestValidateRedirectURI(t *testing.T) {
	valid := []string{
		"https://agent.example.com/callback",
		"https://agent.example.com:8443/callback?x=1",
		"http://localhost/callback",
		"http://127.0.0.1:3000/callback",
		"http://[::1]:3000/callback",
	}
	invalid := []string{
		"http://agent.example.com/callback", // an authorization code in clear text across the network
		"http://localhost.evil.net/callback",
		"http://127.0.0.2/callback",
		"javascript:alert(1)",
		"data:text/html,x",
		"cursor://callback", // only https and loopback, as the MCP authorization rules require
		"https://agent.example.com/callback#fragment",
		"https://user:pass@agent.example.com/callback",
		"/callback",
		"",
	}

	for _, uri := range valid {
		if err := ValidateRedirectURI(uri); err != nil {
			t.Errorf("ValidateRedirectURI(%q) error = %v, want nil", uri, err)
		}
	}
	for _, uri := range invalid {
		if err := ValidateRedirectURI(uri); err == nil {
			t.Errorf("ValidateRedirectURI(%q) = nil, want an error", uri)
		}
	}
}

func TestClient_Validate(t *testing.T) {
	valid := Client{ID: "agent", Name: "Agent", RedirectURIs: []string{"http://127.0.0.1/callback"}}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	for name, client := range map[string]Client{
		"no ID":              {Name: "Agent", RedirectURIs: valid.RedirectURIs},
		"blank name":         {ID: "agent", Name: "  ", RedirectURIs: valid.RedirectURIs},
		"no redirect URIs":   {ID: "agent", Name: "Agent"},
		"a bad redirect URI": {ID: "agent", Name: "Agent", RedirectURIs: []string{"http://127.0.0.1/callback", "http://evil.net/cb"}},
	} {
		if err := client.Validate(); err == nil {
			t.Errorf("Validate() of a client with %s = nil, want an error", name)
		}
	}
}

func TestValidateMetadataDocumentID(t *testing.T) {
	valid := []string{
		"https://agent.example.com/oauth/client.json",
		"https://agent.example.com:8443/client",
		"https://agent.example.com/client?v=1",
	}
	invalid := []string{
		"http://agent.example.com/client.json",
		"https://agent.example.com",
		"https://agent.example.com/",
		"https://agent.example.com/a/../client.json",
		"https://agent.example.com/./client.json",
		"https://agent.example.com/client.json#x",
		"https://user:pass@agent.example.com/client.json",
		"https:///client.json",
		"agent",
	}

	for _, id := range valid {
		if err := ValidateMetadataDocumentID(id); err != nil {
			t.Errorf("ValidateMetadataDocumentID(%q) error = %v, want nil", id, err)
		}
	}
	for _, id := range invalid {
		if err := ValidateMetadataDocumentID(id); err == nil {
			t.Errorf("ValidateMetadataDocumentID(%q) = nil, want an error", id)
		}
	}
}

func TestVerifyChallenge(t *testing.T) {
	// The example of RFC 7636, appendix B.
	const (
		verifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
		challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	)
	if !VerifyChallenge(verifier, challenge) {
		t.Fatalf("VerifyChallenge() rejected the RFC 7636 example")
	}
	if !ValidChallenge(challenge) {
		t.Fatalf("ValidChallenge() rejected the RFC 7636 example")
	}

	long := strings.Repeat("a", 129)
	sum := sha256.Sum256([]byte(long))
	for name, pair := range map[string][2]string{
		"another verifier":          {strings.Repeat("x", 43), challenge},
		"the challenge as verifier": {challenge, challenge}, // what a "plain" client would send
		"empty verifier":            {"", challenge},
		"verifier too short":        {"dBjftJeZ4CVP", challenge},
		"verifier too long":         {long, base64.RawURLEncoding.EncodeToString(sum[:])},
	} {
		if VerifyChallenge(pair[0], pair[1]) {
			t.Errorf("VerifyChallenge() accepted %s", name)
		}
	}

	for _, bad := range []string{"", "short", challenge + "=", strings.Repeat("!", 43)} {
		if ValidChallenge(bad) {
			t.Errorf("ValidChallenge(%q) = true, want false", bad)
		}
	}
}
