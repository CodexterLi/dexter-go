package config

import (
	"time"

	baseconfig "dexter/pkg/core/config"
	"dexter/pkg/grpc/grpcutil"
)

// Config holds the user service configuration (embedded base config plus service-specific settings).
type Config struct {
	baseconfig.BaseConfig `mapstructure:",squash"` // embedded base configuration

	// User-service-specific configuration
	RateLimit  RateLimitConfig             `mapstructure:"rate_limit"`
	GRPC       grpcutil.ServerConfig       `mapstructure:"grpc"` // the gRPC server other services call
	SIWE       SIWEConfig                  `mapstructure:"siwe"`
	Passkey    PasskeyConfig               `mapstructure:"passkey"`
	MCP        MCPConfig                   `mapstructure:"mcp"`
	Wallet     baseconfig.WalletConfig     `mapstructure:"wallet"`
	Blockchain baseconfig.BlockchainConfig `mapstructure:"blockchain"`
}

// SIWEConfig is what the Sign-In with Ethereum message (EIP-4361) of a wallet
// login tells the wallet user.
type SIWEConfig struct {
	// Domain is the host[:port] of the site asking for the signature. Wallets
	// warn their user when it differs from the page that requested it.
	Domain string `mapstructure:"domain"`
	// URI is that site's origin.
	URI string `mapstructure:"uri"`
	// Statement is one line telling the user what they are signing; optional.
	Statement string `mapstructure:"statement"`
	// ChainID is the EIP-155 chain ID shown to the user. The signature itself
	// does not depend on the chain.
	ChainID int64 `mapstructure:"chain_id"`
	// NonceTTL is how long an issued message may be signed and returned.
	NonceTTL time.Duration `mapstructure:"nonce_ttl"`
}

// PasskeyConfig identifies this site to browsers and authenticators for
// passkey (WebAuthn) registration and sign-in.
type PasskeyConfig struct {
	// RPID is the domain passkeys are bound to, without scheme or port.
	// Changing it later orphans every passkey already registered.
	RPID string `mapstructure:"rp_id"`
	// RPName is what the browser shows the user when a passkey is created.
	RPName string `mapstructure:"rp_name"`
	// Origins are the pages allowed to create and use passkeys.
	Origins []string `mapstructure:"origins"`
	// ChallengeTTL is how long the user has to complete a ceremony.
	ChallengeTTL time.Duration `mapstructure:"challenge_ttl"`
}

// MCPConfig switches the Model Context Protocol endpoint for AI agents (/mcp).
type MCPConfig struct {
	Enabled bool           `mapstructure:"enabled"`
	OAuth   MCPOAuthConfig `mapstructure:"oauth"`
}

// MCPOAuthConfig makes this service the OAuth 2.1 authorization server of its
// MCP endpoint, so an agent can ask a user for access instead of being handed
// an API key.
type MCPOAuthConfig struct {
	Enabled bool `mapstructure:"enabled"`
	// Issuer is the public base URL of this API, as clients reach it: scheme
	// and host only. Every OAuth URL the service publishes starts with it.
	Issuer string `mapstructure:"issuer"`
	// LoginURL is the frontend page that signs a user in. A browser that
	// arrives without a session is sent there with a return_to parameter.
	LoginURL string `mapstructure:"login_url"`
	// ClientMetadataDocuments lets a client identify itself with a Client ID
	// Metadata Document: the HTTPS URL of a JSON document it publishes.
	ClientMetadataDocuments bool `mapstructure:"client_metadata_documents"`
	// Clients are the clients known in advance.
	Clients []OAuthClientConfig `mapstructure:"clients"`
}

// OAuthClientConfig is one pre-registered public OAuth client.
type OAuthClientConfig struct {
	ClientID     string   `mapstructure:"client_id"`
	Name         string   `mapstructure:"name"`
	RedirectURIs []string `mapstructure:"redirect_uris"`
}

// RateLimitConfig limits how many requests one client IP may send.
type RateLimitConfig struct {
	Enabled bool `mapstructure:"enabled"`
	// Timeout bounds one counter lookup. When it passes, the request is let
	// through, so a Redis that hangs cannot stall the API. Zero means 200ms.
	Timeout time.Duration `mapstructure:"timeout"`
	// Auth covers the endpoints open to guessing and flooding: sign-in, nonce and token refresh.
	Auth RateLimitRule `mapstructure:"auth"`
	// API covers every route under /api/v1, the Auth ones included.
	API RateLimitRule `mapstructure:"api"`
}

// RateLimitRule allows Requests per Window; Requests <= 0 means no limit.
type RateLimitRule struct {
	Requests int           `mapstructure:"requests"`
	Window   time.Duration `mapstructure:"window"`
}

// Load loads the configuration from the given path.
func Load(configPath string) (*Config, error) {
	return baseconfig.Load[Config](configPath)
}
