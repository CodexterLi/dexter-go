package bootstrap

import (
	"strings"
	"testing"

	"dexter/services/api/internal/config"

	"github.com/gin-gonic/gin"
)

func TestOAuthSettings(t *testing.T) {
	tests := []struct {
		name     string
		mode     string
		issuer   string
		loginURL string
		wantErr  string
	}{
		{name: "development on this machine", mode: gin.DebugMode, issuer: "http://localhost:8080", loginURL: "http://localhost:5173/login"},
		{name: "release over https", mode: gin.ReleaseMode, issuer: "https://api.example.com", loginURL: "https://app.example.com/login"},

		// Authorization codes and tokens travel over the issuer's URL.
		{name: "release over plain http", mode: gin.ReleaseMode, issuer: "http://api.example.com", loginURL: "https://app.example.com/login", wantErr: "https"},
		{name: "no issuer", mode: gin.DebugMode, loginURL: "http://localhost:5173/login", wantErr: "issuer"},
		{name: "issuer with a path", mode: gin.DebugMode, issuer: "http://localhost:8080/api", loginURL: "http://localhost:5173/login", wantErr: "issuer"},
		{name: "issuer with a trailing slash", mode: gin.DebugMode, issuer: "http://localhost:8080/", loginURL: "http://localhost:5173/login", wantErr: "issuer"},
		{name: "no login page", mode: gin.DebugMode, issuer: "http://localhost:8080", wantErr: "login_url"},
		{name: "relative login page", mode: gin.DebugMode, issuer: "http://localhost:8080", loginURL: "/login", wantErr: "login_url"},
		{name: "login page that is no web page", mode: gin.DebugMode, issuer: "http://localhost:8080", loginURL: "javascript:alert(1)", wantErr: "login_url"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Server.Mode = tt.mode
			cfg.MCP.OAuth = config.MCPOAuthConfig{Enabled: true, Issuer: tt.issuer, LoginURL: tt.loginURL, ClientMetadataDocuments: true}

			got, err := oauthSettings(cfg)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("oauthSettings() error = %v, want one about %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("oauthSettings() error = %v", err)
			}
			// The resource identifier, and the audience of every token, is the MCP endpoint.
			if got.Resource != tt.issuer+"/mcp" || got.Issuer != tt.issuer || !got.ClientMetadataDocuments {
				t.Errorf("oauthSettings() = %+v", got)
			}
		})
	}
}

// With the endpoint or its authorization switched off, nothing is validated
// and nothing is built: a deployment that does not use it needs no settings.
func TestProvideOAuthUseCase_SwitchedOff(t *testing.T) {
	for name, mcp := range map[string]config.MCPConfig{
		"mcp off":   {Enabled: false, OAuth: config.MCPOAuthConfig{Enabled: true}},
		"oauth off": {Enabled: true, OAuth: config.MCPOAuthConfig{Enabled: false}},
	} {
		cfg := &config.Config{MCP: mcp}
		cfg.Server.Mode = gin.ReleaseMode

		useCase, err := ProvideOAuthUseCase(cfg, nil, nil, nil, AuthStores{}, nil)
		if useCase != nil || err != nil {
			t.Errorf("%s: ProvideOAuthUseCase() = %v, %v, want nothing", name, useCase, err)
		}
	}
}
