package database

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"time"

	"dexter/pkg/core/logger"

	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// RedisConfig holds Redis connection settings.
type RedisConfig struct {
	Host            string
	Port            int
	Username        string
	Password        string
	DB              int
	PoolSize        int
	MinIdleConns    int
	Protocol        int
	ReadBuffer      int
	WriteBuffer     int
	TLSEnabled      bool // rediss:// indicates a TLS-encrypted connection
	DisableIdentity bool
}

// RedisClient wraps the underlying Redis client.
type RedisClient struct {
	client *redis.Client
}

// noopLogger is a no-op logger used to silence go-redis internal logging.
type noopLogger struct{}

func (n *noopLogger) Printf(ctx context.Context, format string, v ...any) {}

// NewRedisClient creates a Redis client.
func NewRedisClient(cfg *RedisConfig) (*RedisClient, error) {
	// Silence go-redis internal logging to avoid maint_notifications warnings
	redis.SetLogger(&noopLogger{})

	opts := &redis.Options{
		Addr:         fmt.Sprintf("%s:%d", cfg.Host, cfg.Port),
		Username:     cfg.Username, // Redis 6.0+ ACL support
		Password:     cfg.Password,
		DB:           cfg.DB,
		PoolSize:     cfg.PoolSize,
		MinIdleConns: cfg.MinIdleConns,

		// Connection timeouts
		MaxRetries:   3,
		DialTimeout:  5 * time.Second,
		ReadTimeout:  30 * time.Second, // Longer read timeout to support long-blocking operations (e.g. Streams)
		WriteTimeout: 3 * time.Second,
		PoolTimeout:  4 * time.Second, // Timeout for acquiring a connection from the pool

		// Honor context deadlines (e.g. the rate limiter's timeout, publish and
		// health-check timeouts); go-redis ignores them by default
		ContextTimeoutEnabled: true,

		// Connection lifecycle - let the Redis server manage it; the client never closes proactively
		ConnMaxIdleTime: 0, // 0 = disable client-side idle timeout; governed by the server's timeout setting
		ConnMaxLifetime: 0, // 0 = disable client-side max lifetime; managed by the server

		// Pool strategy
		PoolFIFO:        false, // LIFO: prefer reusing recently used connections so long-idle ones expire naturally
		DisableIdentity: cfg.DisableIdentity,
	}

	if cfg.ReadBuffer > 0 {
		opts.ReadBufferSize = cfg.ReadBuffer
	}
	if cfg.WriteBuffer > 0 {
		opts.WriteBufferSize = cfg.WriteBuffer
	}
	if cfg.Protocol > 0 {
		opts.Protocol = cfg.Protocol
	}

	// TLS-encrypted connection (rediss://)
	if cfg.TLSEnabled {
		opts.TLSConfig = &tls.Config{
			MinVersion: tls.VersionTLS12,
		}
	}

	client := redis.NewClient(opts)
	if err := instrument(client); err != nil {
		_ = client.Close()
		return nil, err
	}

	// Verify connectivity
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("failed to connect to redis: %w", err)
	}

	logger.Info("📮 Redis connected", zap.String("host", cfg.Host), zap.Int("db", cfg.DB))

	return &RedisClient{client: client}, nil
}

// instrument adds OpenTelemetry to the client: a client span per command or
// pipeline, named after the command ("get", "evalsha"), and the connection
// pool statistics as metrics.
//
// The spans carry no statement: the arguments of a command are keys and values
// (sessions, challenges, message payloads) and, for AUTH, credentials. They
// carry no caller location either, which would cost a stack walk per command.
func instrument(client *redis.Client) error {
	err := redisotel.InstrumentTracing(client, redisotel.WithDBStatement(false), redisotel.WithCallerEnabled(false))
	if err != nil {
		return fmt.Errorf("failed to instrument redis tracing: %w", err)
	}
	if err := redisotel.InstrumentMetrics(client); err != nil {
		return fmt.Errorf("failed to instrument redis metrics: %w", err)
	}
	return nil
}

// GetClient returns the underlying Redis client.
func (r *RedisClient) GetClient() *redis.Client {
	return r.client
}

// Close closes the Redis connection.
func (r *RedisClient) Close() error {
	return r.client.Close()
}

// Set stores a key-value pair.
func (r *RedisClient) Set(ctx context.Context, key string, value any, expiration time.Duration) error {
	return r.client.Set(ctx, key, value, expiration).Err()
}

// Get retrieves the value of a key.
func (r *RedisClient) Get(ctx context.Context, key string) (string, error) {
	return r.client.Get(ctx, key).Result()
}

// Del deletes keys.
func (r *RedisClient) Del(ctx context.Context, keys ...string) error {
	return r.client.Del(ctx, keys...).Err()
}

// Exists reports how many of the given keys exist.
func (r *RedisClient) Exists(ctx context.Context, keys ...string) (int64, error) {
	return r.client.Exists(ctx, keys...).Result()
}

// Expire sets the expiration of a key.
func (r *RedisClient) Expire(ctx context.Context, key string, expiration time.Duration) error {
	return r.client.Expire(ctx, key, expiration).Err()
}

// TTL returns the remaining time to live of a key.
func (r *RedisClient) TTL(ctx context.Context, key string) (time.Duration, error) {
	return r.client.TTL(ctx, key).Result()
}

// Incr increments the value of a key.
func (r *RedisClient) Incr(ctx context.Context, key string) (int64, error) {
	return r.client.Incr(ctx, key).Result()
}

// Decr decrements the value of a key.
func (r *RedisClient) Decr(ctx context.Context, key string) (int64, error) {
	return r.client.Decr(ctx, key).Result()
}

// HSet sets hash fields.
func (r *RedisClient) HSet(ctx context.Context, key string, values ...any) error {
	return r.client.HSet(ctx, key, values...).Err()
}

// HGet retrieves a hash field.
func (r *RedisClient) HGet(ctx context.Context, key, field string) (string, error) {
	return r.client.HGet(ctx, key, field).Result()
}

// HGetAll retrieves all fields of a hash.
func (r *RedisClient) HGetAll(ctx context.Context, key string) (map[string]string, error) {
	return r.client.HGetAll(ctx, key).Result()
}

// HDel deletes hash fields.
func (r *RedisClient) HDel(ctx context.Context, key string, fields ...string) error {
	return r.client.HDel(ctx, key, fields...).Err()
}

// ==================== JSON convenience methods ====================

// GetJSON retrieves a value and unmarshals it from JSON.
func (r *RedisClient) GetJSON(ctx context.Context, key string, dest any) error {
	data, err := r.Get(ctx, key)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(data), dest)
}

// SetJSON marshals a value to JSON and stores it.
func (r *RedisClient) SetJSON(ctx context.Context, key string, value any, expiration time.Duration) error {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("failed to marshal value: %w", err)
	}
	return r.Set(ctx, key, string(data), expiration)
}
