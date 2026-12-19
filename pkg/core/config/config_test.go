package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

const testConfig = `
server:
  port: 8080
database:
  host: "localhost"
  port: 5432
  password: "from-file"
jwt:
  access_token_expire: 15m
cors:
  allowed_origins:
    - "http://localhost:3000"
`

// overridableKeys are the variables the tests below set or must see unset.
var overridableKeys = []string{
	"SERVER_PORT", "DATABASE_HOST", "DATABASE_PORT", "DATABASE_PASSWORD",
	"JWT_ACCESS_TOKEN_EXPIRE", "CORS_ALLOWED_ORIGINS",
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

// clearOverrides hides variables a developer's shell may export: viper treats
// an empty variable as unset.
func clearOverrides(t *testing.T) {
	t.Helper()
	for _, key := range overridableKeys {
		t.Setenv(key, "")
	}
}

// TestLoad_EnvOverridesNestedKeys is a regression test: overrides used to be
// looked up under the dotted key ("DATABASE.HOST"), a name no shell can
// export, so every nested key silently kept the value from the file.
func TestLoad_EnvOverridesNestedKeys(t *testing.T) {
	clearOverrides(t)
	t.Setenv("SERVER_PORT", "9090")
	t.Setenv("DATABASE_HOST", "db.internal")
	t.Setenv("DATABASE_PASSWORD", "from-env")
	t.Setenv("JWT_ACCESS_TOKEN_EXPIRE", "1h")
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://a.example.com,https://b.example.com")

	cfg, err := Load[BaseConfig](writeConfig(t, testConfig))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.Server.Port != 9090 {
		t.Errorf("Server.Port = %d, want 9090 from SERVER_PORT", cfg.Server.Port)
	}
	if cfg.Database.Host != "db.internal" {
		t.Errorf("Database.Host = %q, want %q from DATABASE_HOST", cfg.Database.Host, "db.internal")
	}
	if cfg.Database.Password != "from-env" {
		t.Error("Database.Password was not taken from DATABASE_PASSWORD")
	}
	if cfg.JWT.AccessTokenExpire != time.Hour {
		t.Errorf("JWT.AccessTokenExpire = %v, want 1h from JWT_ACCESS_TOKEN_EXPIRE", cfg.JWT.AccessTokenExpire)
	}
	wantOrigins := []string{"https://a.example.com", "https://b.example.com"}
	if !slices.Equal(cfg.CORS.AllowedOrigins, wantOrigins) {
		t.Errorf("CORS.AllowedOrigins = %v, want %v from CORS_ALLOWED_ORIGINS", cfg.CORS.AllowedOrigins, wantOrigins)
	}
	// A key without a variable keeps its file value.
	if cfg.Database.Port != 5432 {
		t.Errorf("Database.Port = %d, want 5432 from the file", cfg.Database.Port)
	}
}

// TestLoad_EnvSetsKeysTheFileOmits is a regression test: a variable only
// counted when the file already had its key, so switching on a setting the
// file did not mention did nothing, and said nothing.
func TestLoad_EnvSetsKeysTheFileOmits(t *testing.T) {
	clearOverrides(t)
	t.Setenv("TELEMETRY_ENABLED", "true")
	t.Setenv("TELEMETRY_ENDPOINT", "http://collector:4318")
	t.Setenv("TELEMETRY_SAMPLE_RATIO", "0.25")
	t.Setenv("JWT_PREVIOUS_PUBLIC_KEYS", "key-one,key-two")
	t.Setenv("SERVER_TRUSTED_PLATFORM", "cloudflare")

	// The file has none of these keys, and no telemetry section at all.
	cfg, err := Load[BaseConfig](writeConfig(t, "server:\n  port: 8080\n"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if !cfg.Telemetry.Enabled || cfg.Telemetry.Endpoint != "http://collector:4318" {
		t.Errorf("Telemetry = %+v, want it switched on from the environment", cfg.Telemetry)
	}
	if cfg.Telemetry.SampleRatio == nil || *cfg.Telemetry.SampleRatio != 0.25 {
		t.Errorf("Telemetry.SampleRatio = %v, want 0.25", cfg.Telemetry.SampleRatio)
	}
	if !slices.Equal(cfg.JWT.PreviousPublicKeys, []string{"key-one", "key-two"}) {
		t.Errorf("JWT.PreviousPublicKeys = %v, want the two keys of the variable", cfg.JWT.PreviousPublicKeys)
	}
	if cfg.Server.TrustedPlatform != "cloudflare" || cfg.Server.Port != 8080 {
		t.Errorf("Server = %+v, want the variable next to the file's port", cfg.Server)
	}
}

// Two loads must not see each other: a key of the first file is not a key of
// the second.
func TestLoad_LoadsAreIndependent(t *testing.T) {
	clearOverrides(t)

	if _, err := Load[BaseConfig](writeConfig(t, "database:\n  host: first.internal\n")); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	cfg, err := Load[BaseConfig](writeConfig(t, "server:\n  port: 8080\n"))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Database.Host != "" {
		t.Errorf("Database.Host = %q, left over from an earlier Load", cfg.Database.Host)
	}
}

func TestSettingKeys(t *testing.T) {
	type inner struct {
		Host    string        `mapstructure:"host"`
		Timeout time.Duration `mapstructure:"timeout"`
	}
	type embedded struct {
		Level string `mapstructure:"level"`
	}
	type config struct {
		embedded `mapstructure:",squash"`
		Database inner    `mapstructure:"database"`
		Ratio    *float64 `mapstructure:"ratio"`
		Origins  []string `mapstructure:"origins"`
		Clients  []inner  `mapstructure:"clients"`
		Optional *inner   `mapstructure:"optional"`
		Skipped  string   `mapstructure:"-"`
		hidden   string   //nolint:unused // unexported fields are not settings
	}

	got := settingKeys(reflect.TypeFor[config](), "")

	want := []string{"level", "database.host", "database.timeout", "ratio", "origins", "clients", "optional.host", "optional.timeout"}
	if !slices.Equal(got, want) {
		t.Errorf("settingKeys() = %v\nwant %v", got, want)
	}
}

func TestLoad_KeepsFileValuesWithoutEnv(t *testing.T) {
	clearOverrides(t)

	cfg, err := Load[BaseConfig](writeConfig(t, testConfig))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.Server.Port != 8080 || cfg.Database.Host != "localhost" || cfg.Database.Password != "from-file" {
		t.Errorf("got port %d, host %q; want the values from the file", cfg.Server.Port, cfg.Database.Host)
	}
	if cfg.JWT.AccessTokenExpire != 15*time.Minute {
		t.Errorf("JWT.AccessTokenExpire = %v, want 15m", cfg.JWT.AccessTokenExpire)
	}
	if !slices.Equal(cfg.CORS.AllowedOrigins, []string{"http://localhost:3000"}) {
		t.Errorf("CORS.AllowedOrigins = %v, want the list from the file", cfg.CORS.AllowedOrigins)
	}
}

func TestLoad_MissingFile(t *testing.T) {
	if _, err := Load[BaseConfig](filepath.Join(t.TempDir(), "absent.yaml")); err == nil {
		t.Fatal("Load() of a missing file returned no error")
	}
}

// The sample ratio distinguishes "not set" (record every new trace) from an
// explicit 0 (record none), and can be overridden like every other key.
func TestLoad_TelemetrySampleRatio(t *testing.T) {
	const base = `
telemetry:
  enabled: true
  endpoint: "http://localhost:4318"
`
	tests := []struct {
		name string
		yaml string
		env  string
		want *float64
	}{
		{name: "not set", yaml: base},
		{name: "explicit zero", yaml: base + "  sample_ratio: 0\n", want: new(0.0)},
		{name: "from the file", yaml: base + "  sample_ratio: 0.25\n", want: new(0.25)},
		{name: "from the environment", yaml: base + "  sample_ratio: 1.0\n", env: "0.1", want: new(0.1)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TELEMETRY_SAMPLE_RATIO", tt.env)

			cfg, err := Load[BaseConfig](writeConfig(t, tt.yaml))
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			got := cfg.Telemetry.SampleRatio
			if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
				t.Errorf("Telemetry.SampleRatio = %v, want %v", deref(got), deref(tt.want))
			}
			if !cfg.Telemetry.Enabled || cfg.Telemetry.Endpoint != "http://localhost:4318" {
				t.Errorf("Telemetry = %+v, want it enabled with the endpoint from the file", cfg.Telemetry)
			}
		})
	}
}

// deref renders an optional number for a failure message.
func deref(v *float64) any {
	if v == nil {
		return "unset"
	}
	return *v
}
