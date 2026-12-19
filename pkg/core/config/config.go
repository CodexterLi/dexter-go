package config

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// BaseConfig is the base configuration shared by all services.
type BaseConfig struct {
	Server    ServerConfig    `mapstructure:"server"`
	Database  DatabaseConfig  `mapstructure:"database"`
	Redis     RedisConfig     `mapstructure:"redis"`
	JWT       JWTConfig       `mapstructure:"jwt"`
	Cookie    CookieConfig    `mapstructure:"cookie"`
	CORS      CORSConfig      `mapstructure:"cors"`
	Log       LogConfig       `mapstructure:"log"`
	Telemetry TelemetryConfig `mapstructure:"telemetry"`
}

// ServerConfig holds server configuration.
type ServerConfig struct {
	Host            string   `mapstructure:"host"`
	Port            int      `mapstructure:"port"`
	GRPCPort        int      `mapstructure:"grpc_port"`
	Mode            string   `mapstructure:"mode"`             // debug, release, test
	TrustedProxies  []string `mapstructure:"trusted_proxies"`  // trusted reverse-proxy CIDRs/IPs; an empty list means proxy headers are not trusted
	TrustedPlatform string   `mapstructure:"trusted_platform"` // cloudflare, flyio, google_app_engine, or a custom trusted request header
	PprofAddr       string   `mapstructure:"pprof_addr"`       // optional net/http/pprof listener, e.g. 127.0.0.1:6060; empty disables it
}

// DatabaseConfig holds database configuration.
type DatabaseConfig struct {
	Host            string        `mapstructure:"host"`
	Port            int           `mapstructure:"port"`
	User            string        `mapstructure:"user"`
	Password        string        `mapstructure:"password"`
	DBName          string        `mapstructure:"dbname"`
	SSLMode         string        `mapstructure:"sslmode"`
	RequireAuth     string        `mapstructure:"require_auth"` // optional: scram-sha-256, restricts the PostgreSQL authentication method
	MaxConns        int           `mapstructure:"max_conns"`
	MinConns        int           `mapstructure:"min_conns"`
	ConnMaxLifetime time.Duration `mapstructure:"conn_max_lifetime"`
}

// RedisConfig holds Redis configuration.
type RedisConfig struct {
	Host            string `mapstructure:"host"`
	Port            int    `mapstructure:"port"`
	Username        string `mapstructure:"username"`
	Password        string `mapstructure:"password"`
	DB              int    `mapstructure:"db"`
	PoolSize        int    `mapstructure:"pool_size"`
	MinIdleConns    int    `mapstructure:"min_idle_conns"`
	Protocol        int    `mapstructure:"protocol"` // 0 uses the go-redis default; 2/3 select RESP2/RESP3 respectively
	ReadBuffer      int    `mapstructure:"read_buffer"`
	WriteBuffer     int    `mapstructure:"write_buffer"`
	TLSEnabled      bool   `mapstructure:"tls_enabled"`      // rediss:// indicates TLS encryption
	DisableIdentity bool   `mapstructure:"disable_identity"` // disable CLIENT SETINFO for compatibility with Redis proxies that don't support it
}

// JWTConfig holds JWT configuration.
type JWTConfig struct {
	// Issuer is the "iss" claim of issued tokens and the only issuer accepted.
	Issuer string `mapstructure:"issuer"`
	// PrivateKey is the Ed25519 signing key: PKCS#8 PEM, or the base64 body of
	// that PEM on one line (the form that fits an environment variable).
	PrivateKey string `mapstructure:"private_key"`
	// PrivateKeyFile is a file holding the signing key; PrivateKey wins when both are set.
	PrivateKeyFile string `mapstructure:"private_key_file"`
	// PreviousPublicKeys are public keys this service itself signed with before
	// a key rotation. Their tokens stay valid and are still its own: they need a
	// live session, so they can be revoked. Keep a key here until the refresh
	// tokens signed with it have expired.
	PreviousPublicKeys []string `mapstructure:"previous_public_keys"`
	// TrustedPublicKeys are the public keys of other issuers. Their tokens are
	// accepted on the signature alone: this service holds no session for them.
	TrustedPublicKeys  []string      `mapstructure:"trusted_public_keys"`
	AccessTokenExpire  time.Duration `mapstructure:"access_token_expire"`
	RefreshTokenExpire time.Duration `mapstructure:"refresh_token_expire"`
}

// CookieConfig holds cookie configuration.
type CookieConfig struct {
	Domain   string `mapstructure:"domain"`
	Secure   bool   `mapstructure:"secure"`
	SameSite string `mapstructure:"same_site"` // strict, lax, none
}

// CORSConfig holds CORS configuration.
type CORSConfig struct {
	AllowedOrigins   []string `mapstructure:"allowed_origins"`
	AllowedMethods   []string `mapstructure:"allowed_methods"`
	AllowedHeaders   []string `mapstructure:"allowed_headers"`
	AllowCredentials bool     `mapstructure:"allow_credentials"`
}

// LogConfig holds logging configuration.
type LogConfig struct {
	Level  string `mapstructure:"level"`  // debug, info, warn, error
	Format string `mapstructure:"format"` // json, console
}

// TelemetryConfig holds the OpenTelemetry settings: traces and metrics sent to
// a collector over OTLP/HTTP.
type TelemetryConfig struct {
	// Enabled exports traces and metrics. Trace IDs are propagated and logged
	// either way.
	Enabled bool `mapstructure:"enabled"`
	// Endpoint is the OTLP/HTTP base URL of the collector, e.g. http://localhost:4318.
	// Required when Enabled.
	Endpoint string `mapstructure:"endpoint"`
	// ServiceName is the service.name of the telemetry; empty means the binary's name.
	ServiceName string `mapstructure:"service_name"`
	// SampleRatio is the share of new traces recorded, from 0 to 1; unset means 1.
	// A caller's sampling decision is kept.
	SampleRatio *float64 `mapstructure:"sample_ratio"`
}

// BlockchainConfig holds blockchain configuration (used by some services).
type BlockchainConfig struct {
	WSUrl                  string        `mapstructure:"ws_url"`
	PaymentContractAddress string        `mapstructure:"payment_contract_address"`
	FromBlock              uint64        `mapstructure:"from_block"`
	HealthCheckInterval    time.Duration `mapstructure:"health_check_interval"`
	RPCUrl                 string        `mapstructure:"rpc_url"`
}

// WalletConfig holds wallet configuration (used by some services).
type WalletConfig struct {
	PrivateKey string `mapstructure:"private_key"`
}

// Load loads configuration from the given path into a struct of type T.
//
// Every setting can be overridden by an environment variable named after its
// upper-cased key path, e.g. jwt.private_key -> JWT_PRIVATE_KEY,
// database.password -> DATABASE_PASSWORD. That holds whether or not the YAML
// file mentions the key: the keys are taken from T itself, so a deployment
// can switch a setting on from the environment alone. An empty variable
// counts as unset. Settings inside a list (mcp.oauth.clients) have no
// variable of their own; a list of plain values can be given as one
// comma-separated variable.
func Load[T any](configPath string) (*T, error) {
	// A viper of its own: the package-level one would carry the keys and the
	// file of an earlier Load into this one.
	v := viper.New()
	v.SetConfigFile(configPath)
	v.SetConfigType("yaml")
	// Without the replacer viper looks nested keys up as "DATABASE.PASSWORD",
	// a name no shell can export, so overrides would silently not apply.
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	if err := v.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	// AutomaticEnv alone only overrides keys viper already knows from the
	// file: a variable for a key the file leaves out would be ignored without
	// a word. Binding every key of T makes the variable count either way.
	for _, key := range settingKeys(reflect.TypeFor[T](), "") {
		if err := v.BindEnv(key); err != nil {
			return nil, fmt.Errorf("failed to bind %s to the environment: %w", key, err)
		}
	}

	var config T
	if err := v.Unmarshal(&config); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	return &config, nil
}

// settingKeys returns the key path of every setting of a configuration
// struct, as its mapstructure tags spell them ("database.password"). It
// descends into nested and embedded structs and stops at anything else:
// scalars, durations, lists and maps are settings themselves.
func settingKeys(t reflect.Type, prefix string) []string {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil
	}

	var keys []string
	for field := range t.Fields() {
		// An embedded struct counts even when its type is unexported: its
		// exported fields are still settings.
		if !field.IsExported() && !field.Anonymous {
			continue
		}
		name, options, _ := strings.Cut(field.Tag.Get("mapstructure"), ",")
		if name == "-" {
			continue
		}

		fieldType := field.Type
		if fieldType.Kind() == reflect.Pointer {
			fieldType = fieldType.Elem()
		}
		squashed := strings.Contains(options, "squash")
		if name == "" && !squashed {
			name = strings.ToLower(field.Name) // mapstructure's own default
		}
		key := prefix
		if !squashed {
			key = prefix + name
		}

		if fieldType.Kind() == reflect.Struct {
			nested := key
			if !squashed {
				nested += "."
			}
			keys = append(keys, settingKeys(fieldType, nested)...)
			continue
		}
		keys = append(keys, key)
	}
	return keys
}
