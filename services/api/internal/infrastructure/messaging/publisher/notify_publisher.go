package publisher

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"uuid"

	"dexter/pkg/core/logger"
	"dexter/pkg/infra/stream"
	"dexter/services/api/internal/domain/notification"

	"go.uber.org/zap"
)

// NotifyPublisher publishes WebSocket notifications to the stream.
type NotifyPublisher struct {
	publisher stream.Publisher
	streamKey string
}

// NewNotifyPublisher creates a notification publisher.
func NewNotifyPublisher(publisher stream.Publisher, streamKey string) *NotifyPublisher {
	return &NotifyPublisher{
		publisher: publisher,
		streamKey: streamKey,
	}
}

// PublishToUser publishes a notification to a specific user.
func (p *NotifyPublisher) PublishToUser(ctx context.Context, userID uuid.UUID, notifyType string, data any) error {
	channel := fmt.Sprintf("%s:%s", notification.ChannelUser, userID)
	return p.publish(ctx, notifyType, channel, userID.String(), data)
}

// PublishToChannel publishes a notification to a specific channel.
func (p *NotifyPublisher) PublishToChannel(ctx context.Context, channel, notifyType string, data any) error {
	return p.publish(ctx, notifyType, channel, "", data)
}

// BroadcastToAll broadcasts a system-wide message to all users.
func (p *NotifyPublisher) BroadcastToAll(ctx context.Context, notifyType string, data any) error {
	return p.PublishToChannel(ctx, notification.ChannelGlobal, notifyType, data)
}

// publish writes one notification to the stream. userID is the string form of
// the target user's UUID, or empty for channel-wide messages.
func (p *NotifyPublisher) publish(ctx context.Context, notifyType, channel, userID string, data any) error {
	dataJSON, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("marshal notification data: %w", err)
	}

	values := map[string]any{
		"type":       notifyType,
		"channel":    channel,
		"user_id":    userID,
		"data":       string(dataJSON),
		"created_at": time.Now().Unix(),
	}

	publishCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	msgID, err := p.publisher.Publish(publishCtx, p.streamKey, values)
	if err != nil {
		logger.Error("Failed to publish notification",
			zap.Error(err),
			zap.String("type", notifyType),
			zap.String("channel", channel))
		return fmt.Errorf("publish notification: %w", err)
	}

	logger.Debug("Notification published",
		zap.String("msg_id", msgID),
		zap.String("type", notifyType),
		zap.String("channel", channel))

	return nil
}
