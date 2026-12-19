package stream

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// ============ Redis Stream client implementation ============

// redisStreamClient is the Redis Stream client implementation.
type redisStreamClient struct {
	client *redis.Client
}

// NewClient creates a Redis Stream client.
func NewClient(client *redis.Client) StreamClient {
	return &redisStreamClient{client: client}
}

// NewPublisher creates a publisher (simplified interface).
func NewPublisher(client *redis.Client) Publisher {
	return &redisStreamClient{client: client}
}

// ============ Publisher interface implementation ============

// Publish publishes a message to the given stream.
func (c *redisStreamClient) Publish(ctx context.Context, stream string, values map[string]any) (string, error) {
	return c.PublishWithOptions(ctx, stream, values, DefaultPublishOptions())
}

// PublishWithOptions publishes a message with options. The message also
// carries the trace context of ctx, so its consumer continues the same trace
// (see StartConsumerSpan).
func (c *redisStreamClient) PublishWithOptions(ctx context.Context, stream string, values map[string]any, opts *PublishOptions) (string, error) {
	if opts == nil {
		opts = DefaultPublishOptions()
	}

	args := &redis.XAddArgs{
		Stream: stream,
		ID:     opts.ID,
		Values: withTraceContext(ctx, values),
	}

	if opts.MaxLen > 0 {
		args.MaxLen = opts.MaxLen
		args.Approx = true
	}

	msgID, err := c.client.XAdd(ctx, args).Result()
	if err != nil {
		return "", fmt.Errorf("failed to publish to stream %s: %w", stream, err)
	}

	return msgID, nil
}

// Close is a no-op; the underlying connection is managed by the caller.
func (c *redisStreamClient) Close() error {
	return nil
}

// ============ StreamClient interface implementation ============

// CreateConsumerGroup creates a consumer group that consumes from the beginning.
func (c *redisStreamClient) CreateConsumerGroup(ctx context.Context, stream, group string) error {
	err := c.client.XGroupCreateMkStream(ctx, stream, group, "0").Err()
	if err != nil && err.Error() != "BUSYGROUP Consumer Group name already exists" {
		return fmt.Errorf("failed to create consumer group %s for stream %s: %w", group, stream, err)
	}
	return nil
}

// CreateConsumerGroupFromLatest creates a consumer group that only consumes new messages.
func (c *redisStreamClient) CreateConsumerGroupFromLatest(ctx context.Context, stream, group string) error {
	err := c.client.XGroupCreateMkStream(ctx, stream, group, "$").Err()
	if err != nil && err.Error() != "BUSYGROUP Consumer Group name already exists" {
		return fmt.Errorf("failed to create consumer group %s for stream %s: %w", group, stream, err)
	}
	return nil
}

// ReadGroup reads messages via a consumer group.
func (c *redisStreamClient) ReadGroup(ctx context.Context, group, consumer, stream string, count int64, block time.Duration) ([]redis.XStream, error) {
	return c.client.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group:    group,
		Consumer: consumer,
		Streams:  []string{stream, ">"},
		Count:    count,
		Block:    block,
	}).Result()
}

// Ack acknowledges a message.
func (c *redisStreamClient) Ack(ctx context.Context, stream, group, msgID string) error {
	return c.client.XAck(ctx, stream, group, msgID).Err()
}

// Del deletes messages.
func (c *redisStreamClient) Del(ctx context.Context, stream string, ids ...string) error {
	return c.client.XDel(ctx, stream, ids...).Err()
}

// Pending lists pending messages.
func (c *redisStreamClient) Pending(ctx context.Context, stream, group string, count int64) ([]redis.XPendingExt, error) {
	return c.client.XPendingExt(ctx, &redis.XPendingExtArgs{
		Stream: stream,
		Group:  group,
		Start:  "-",
		End:    "+",
		Count:  count,
	}).Result()
}

// Claim claims pending messages that have exceeded the idle timeout.
func (c *redisStreamClient) Claim(ctx context.Context, stream, group, consumer string, minIdle time.Duration, ids ...string) ([]redis.XMessage, error) {
	return c.client.XClaim(ctx, &redis.XClaimArgs{
		Stream:   stream,
		Group:    group,
		Consumer: consumer,
		MinIdle:  minIdle,
		Messages: ids,
	}).Result()
}

// GetClient returns the underlying Redis client.
func (c *redisStreamClient) GetClient() *redis.Client {
	return c.client
}
