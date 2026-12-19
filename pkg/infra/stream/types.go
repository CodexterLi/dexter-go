package stream

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// ============ Interface definitions ============

// Publisher publishes messages to streams.
type Publisher interface {
	// Publish publishes a message to the given stream.
	Publish(ctx context.Context, stream string, values map[string]any) (string, error)
	// PublishWithOptions publishes a message with options.
	PublishWithOptions(ctx context.Context, stream string, values map[string]any, opts *PublishOptions) (string, error)
	// Close closes the publisher.
	Close() error
}

// StreamClient is the Redis Stream client interface.
type StreamClient interface {
	Publisher
	// CreateConsumerGroup creates a consumer group that consumes from the beginning.
	CreateConsumerGroup(ctx context.Context, stream, group string) error
	// CreateConsumerGroupFromLatest creates a consumer group that only consumes new messages.
	CreateConsumerGroupFromLatest(ctx context.Context, stream, group string) error
	// ReadGroup reads messages via a consumer group.
	ReadGroup(ctx context.Context, group, consumer, stream string, count int64, block time.Duration) ([]redis.XStream, error)
	// Ack acknowledges a message.
	Ack(ctx context.Context, stream, group, msgID string) error
	// Del deletes messages.
	Del(ctx context.Context, stream string, ids ...string) error
	// Pending lists pending messages.
	Pending(ctx context.Context, stream, group string, count int64) ([]redis.XPendingExt, error)
	// Claim claims pending messages that have exceeded the idle timeout.
	Claim(ctx context.Context, stream, group, consumer string, minIdle time.Duration, ids ...string) ([]redis.XMessage, error)
	// GetClient returns the underlying Redis client.
	GetClient() *redis.Client
}

// ============ Options ============

// PublishOptions configures message publishing.
type PublishOptions struct {
	// MaxLen is the maximum stream length (approximate).
	MaxLen int64
	// ID is the message ID (leave empty to auto-generate).
	ID string
}

// DefaultPublishOptions returns the default publish options.
func DefaultPublishOptions() *PublishOptions {
	return &PublishOptions{
		MaxLen: 10000,
		ID:     "*",
	}
}

// ============ Message types ============

// Message is a generic stream message.
type Message struct {
	ID        string
	Stream    string
	Values    map[string]any
	Timestamp time.Time
}

// NewMessage creates a Message from a redis.XMessage.
func NewMessage(stream string, xmsg redis.XMessage) *Message {
	return &Message{
		ID:        xmsg.ID,
		Stream:    stream,
		Values:    xmsg.Values,
		Timestamp: time.Now(),
	}
}
