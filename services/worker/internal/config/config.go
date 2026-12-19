package config

import (
	"time"

	baseconfig "dexter/pkg/core/config"
	"dexter/pkg/grpc/grpcutil"
)

// Config is the worker configuration.
type Config struct {
	Log        LogConfig        `mapstructure:"log"`
	Blockchain BlockchainConfig `mapstructure:"blockchain"`
	GRPC       GRPCConfig       `mapstructure:"grpc"`
	// Telemetry is the same block as in the api service: traces and metrics
	// sent to a collector over OTLP/HTTP.
	Telemetry baseconfig.TelemetryConfig `mapstructure:"telemetry"`
}

// LogConfig holds logging settings.
type LogConfig struct {
	Level  string `mapstructure:"level"`
	Format string `mapstructure:"format"`
}

// BlockchainConfig holds blockchain connection settings.
type BlockchainConfig struct {
	WSUrl                  string        `mapstructure:"ws_url"`
	RPCUrl                 string        `mapstructure:"rpc_url"`
	PaymentContractAddress string        `mapstructure:"payment_contract_address"`
	FromBlock              uint64        `mapstructure:"from_block"`
	HealthCheckInterval    time.Duration `mapstructure:"health_check_interval"`
}

// GRPCConfig holds gRPC client settings: where the api service is, and the
// token and TLS settings the calls to it are made with.
type GRPCConfig struct {
	APIServiceAddr        string        `mapstructure:"api_service_addr"`
	Timeout               time.Duration `mapstructure:"timeout"`
	grpcutil.ClientConfig `mapstructure:",squash"`
}

// Load reads the configuration from the given file path. Like the api
// service, every key in the file can be overridden by an environment variable
// named after its upper-cased path, e.g. grpc.api_service_addr ->
// GRPC_API_SERVICE_ADDR.
func Load(path string) (*Config, error) {
	return baseconfig.Load[Config](path)
}
