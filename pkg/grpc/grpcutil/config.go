package grpcutil

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"

	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
)

// MinAuthTokenLength is the shortest token ValidateAuthToken accepts: the
// length of `openssl rand -hex 16`. It keeps placeholders such as "change-me"
// out of production.
const MinAuthTokenLength = 32

// TLSConfig configures transport encryption for one side of a connection.
type TLSConfig struct {
	Enabled bool `mapstructure:"enabled"`
	// CertFile and KeyFile are this side's certificate. A server needs them; a
	// client only when the server asks for client certificates.
	CertFile string `mapstructure:"cert_file"`
	KeyFile  string `mapstructure:"key_file"`
	// CAFile is the CA the other side's certificate must be signed by. On a
	// server it turns on mutual TLS: callers without such a certificate are
	// refused. On a client it replaces the system roots.
	CAFile string `mapstructure:"ca_file"`
	// ServerName overrides the name a client expects in the server certificate.
	ServerName string `mapstructure:"server_name"`
}

// ServerConfig configures a gRPC server.
type ServerConfig struct {
	// AuthToken is the token callers must present; empty accepts every caller.
	AuthToken string    `mapstructure:"auth_token"`
	TLS       TLSConfig `mapstructure:"tls"`
}

// ClientConfig configures a gRPC client.
type ClientConfig struct {
	// AuthToken is sent with every call; it must be the server's token.
	AuthToken string    `mapstructure:"auth_token"`
	TLS       TLSConfig `mapstructure:"tls"`
}

// ValidateAuthToken reports whether token is acceptable for production.
func ValidateAuthToken(token string) error {
	if token == "" {
		return errors.New("auth token is empty")
	}
	if len(token) < MinAuthTokenLength {
		return fmt.Errorf("auth token is shorter than %d characters", MinAuthTokenLength)
	}
	return nil
}

// serverCredentials returns the transport credentials of a server.
func serverCredentials(cfg TLSConfig) (credentials.TransportCredentials, error) {
	if !cfg.Enabled {
		return insecure.NewCredentials(), nil
	}
	if cfg.CertFile == "" || cfg.KeyFile == "" {
		return nil, errors.New("tls: a server needs cert_file and key_file")
	}

	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("tls: load certificate: %w", err)
	}
	config := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}

	if cfg.CAFile != "" {
		pool, err := loadCertPool(cfg.CAFile)
		if err != nil {
			return nil, err
		}
		config.ClientCAs = pool
		config.ClientAuth = tls.RequireAndVerifyClientCert
	}
	return credentials.NewTLS(config), nil
}

// clientCredentials returns the transport credentials of a client.
func clientCredentials(cfg TLSConfig) (credentials.TransportCredentials, error) {
	if !cfg.Enabled {
		return insecure.NewCredentials(), nil
	}
	if (cfg.CertFile == "") != (cfg.KeyFile == "") {
		return nil, errors.New("tls: cert_file and key_file go together")
	}

	config := &tls.Config{ServerName: cfg.ServerName, MinVersion: tls.VersionTLS13}
	if cfg.CAFile != "" {
		pool, err := loadCertPool(cfg.CAFile)
		if err != nil {
			return nil, err
		}
		config.RootCAs = pool
	}
	if cfg.CertFile != "" {
		cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("tls: load certificate: %w", err)
		}
		config.Certificates = []tls.Certificate{cert}
	}
	return credentials.NewTLS(config), nil
}

// loadCertPool reads the PEM certificates of a CA file.
func loadCertPool(path string) (*x509.CertPool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("tls: read ca_file: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(data) {
		return nil, fmt.Errorf("tls: ca_file %s holds no certificate", path)
	}
	return pool, nil
}
