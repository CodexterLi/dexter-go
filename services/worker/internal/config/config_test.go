package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const testConfig = `
log:
  level: "debug"
blockchain:
  from_block: 0
grpc:
  api_service_addr: "localhost:50051"
  timeout: 5s
`

func writeConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(testConfig), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

// TestLoad_EnvOverridesFileValues is a regression test: the worker used to
// read its file only, so a deployment could not point it at another api
// address or log level without editing the mounted config.
func TestLoad_EnvOverridesFileValues(t *testing.T) {
	t.Setenv("GRPC_API_SERVICE_ADDR", "api:50051")
	t.Setenv("BLOCKCHAIN_FROM_BLOCK", "100")
	t.Setenv("LOG_LEVEL", "info")
	t.Setenv("GRPC_TIMEOUT", "") // an empty variable counts as unset

	cfg, err := Load(writeConfig(t))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.GRPC.APIServiceAddr != "api:50051" {
		t.Errorf("GRPC.APIServiceAddr = %q, want %q from GRPC_API_SERVICE_ADDR", cfg.GRPC.APIServiceAddr, "api:50051")
	}
	if cfg.Blockchain.FromBlock != 100 {
		t.Errorf("Blockchain.FromBlock = %d, want 100 from BLOCKCHAIN_FROM_BLOCK", cfg.Blockchain.FromBlock)
	}
	if cfg.Log.Level != "info" {
		t.Errorf("Log.Level = %q, want %q from LOG_LEVEL", cfg.Log.Level, "info")
	}
	// A key without a variable keeps its file value.
	if cfg.GRPC.Timeout != 5*time.Second {
		t.Errorf("GRPC.Timeout = %v, want 5s from the file", cfg.GRPC.Timeout)
	}
}
