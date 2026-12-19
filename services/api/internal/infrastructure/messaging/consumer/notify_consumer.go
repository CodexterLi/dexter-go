package consumer

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
	"uuid"

	"dexter/pkg/core/logger"
	"dexter/pkg/infra/stream"
	"dexter/services/api/internal/infrastructure/messaging"

	"go.opentelemetry.io/otel/codes"
	"go.uber.org/zap"
)

// NotifyConsumer consumes notification messages from the stream.
type NotifyConsumer struct {
	client       stream.StreamClient
	consumerName string
	streamKey    string
	groupName    string
}

// NewNotifyConsumer creates a notification consumer.
func NewNotifyConsumer(client stream.StreamClient, consumerName, streamKey, groupName string) *NotifyConsumer {
	return &NotifyConsumer{
		client:       client,
		consumerName: consumerName,
		streamKey:    streamKey,
		groupName:    groupName,
	}
}

// Start begins consuming messages. It blocks until the context is cancelled.
func (c *NotifyConsumer) Start(ctx context.Context, handler func(*messaging.Message)) error {
	// 1. Initialize the consumer group
	if err := c.client.CreateConsumerGroupFromLatest(ctx, c.streamKey, c.groupName); err != nil {
		logger.Error("Failed to create consumer group", zap.Error(err))
	}

	logger.Info("Notification consumer started",
		zap.String("stream", c.streamKey),
		zap.String("group", c.groupName),
		zap.String("consumer", c.consumerName))

	// 2. Consume in a loop
	for {
		select {
		case <-ctx.Done():
			logger.Info("Notification consumer stopped")
			return ctx.Err()
		default:
			c.consumeOnce(ctx, handler)
		}
	}
}

func (c *NotifyConsumer) consumeOnce(ctx context.Context, handler func(*messaging.Message)) {
	streams, err := c.client.ReadGroup(ctx, c.groupName, c.consumerName, c.streamKey, 1, 5*time.Second)
	if err != nil {
		// A cancelled context is a normal shutdown, not a read failure.
		if ctx.Err() == nil && err.Error() != "redis: nil" {
			logger.Error("Failed to read from stream", zap.Error(err))
			time.Sleep(time.Second)
		}
		return
	}

	if len(streams) == 0 || len(streams[0].Messages) == 0 {
		return
	}

	msg := streams[0].Messages[0]

	// Handling one message is one span, in the trace of whoever published it.
	ctx, span := stream.StartConsumerSpan(ctx, c.streamKey, msg)
	defer span.End()

	// 3. Parse the notification
	message, err := c.parseMessage(msg.Values)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "malformed notification")
		logger.Ctx(ctx).Error("Failed to parse notification", zap.Error(err), zap.String("msg_id", msg.ID))
		_ = c.client.Ack(ctx, c.streamKey, c.groupName, msg.ID)
		return
	}

	// 4. Handle the notification (push via WebSocket)
	logger.Ctx(ctx).Debug(logger.BuildLogBox("Stream Message: Notification", map[string]any{
		"channel": message.Channel,
		"msg_id":  msg.ID,
		"stream":  c.streamKey,
		"type":    message.Type,
		"user_id": message.UserID,
	}, logger.WithLogBoxStatus(true)))

	handler(message)

	// 5. Ack and delete the message
	_ = c.client.Ack(ctx, c.streamKey, c.groupName, msg.ID)
	_ = c.client.Del(ctx, c.streamKey, msg.ID)
}

func (c *NotifyConsumer) parseMessage(values map[string]any) (*messaging.Message, error) {
	msg := &messaging.Message{}

	if v, ok := values["type"].(string); ok {
		msg.Type = v
	}
	if v, ok := values["channel"].(string); ok {
		msg.Channel = v
	}
	if v, ok := values["user_id"].(string); ok && v != "" {
		// Delivery is routed by channel, so a malformed user ID only leaves the
		// informational field empty instead of dropping the message.
		msg.UserID, _ = uuid.Parse(v)
	}
	if v, ok := values["created_at"].(string); ok {
		msg.CreatedAt, _ = strconv.ParseInt(v, 10, 64)
	}
	if v, ok := values["data"].(string); ok {
		var data any
		if err := json.Unmarshal([]byte(v), &data); err != nil {
			return nil, fmt.Errorf("unmarshal data: %w", err)
		}
		msg.Data = data
	}

	return msg, nil
}
