package websocket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"uuid"

	"dexter/pkg/core/logger"
	"dexter/services/api/internal/domain/notification"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"go.uber.org/zap"
)

// NewHub creates a new Hub instance.
func NewHub() *Hub {
	return &Hub{
		clients:        make(map[uuid.UUID]*Client),
		Register:       make(chan *Client),
		Unregister:     make(chan *Client),
		ChannelMessage: make(chan *ChannelMessage, 256),
	}
}

// Run starts the Hub's event loop.
func (h *Hub) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			logger.Ctx(ctx).Info("WebSocket Hub shutting down...")
			h.closeAllConnections(ctx)
			return

		case client := <-h.Register:
			h.mu.Lock()
			if oldClient, exists := h.clients[client.UserID]; exists {
				oldClient.cancel()
				oldClient.closeOnce.Do(func() {
					close(oldClient.Send)
				})
				closeConn(oldClient.Conn, websocket.StatusNormalClosure, "new connection")
				logger.Ctx(ctx).Info("Replaced old WebSocket connection",
					zap.Stringer("user_id", client.UserID),
					zap.String("channel", oldClient.Channel))
			}
			h.clients[client.UserID] = client
			h.mu.Unlock()
			logger.Ctx(ctx).Info("WebSocket client registered",
				zap.Stringer("user_id", client.UserID),
				zap.String("channel", client.Channel),
				zap.Int("total_clients", len(h.clients)))

		case client := <-h.Unregister:
			h.mu.Lock()
			if _, ok := h.clients[client.UserID]; ok {
				delete(h.clients, client.UserID)
				client.cancel()
				client.closeOnce.Do(func() {
					close(client.Send)
				})
				logger.Ctx(ctx).Info("WebSocket client unregistered",
					zap.Stringer("user_id", client.UserID),
					zap.Int("total_clients", len(h.clients)))
			}
			h.mu.Unlock()

		case cm := <-h.ChannelMessage:
			h.sendToChannel(ctx, cm)
		}
	}
}

func (h *Hub) sendToChannel(ctx context.Context, cm *ChannelMessage) {
	// Write lock: slow clients are evicted from the map below.
	h.mu.Lock()
	defer h.mu.Unlock()

	// The global channel is everyone's: a client only ever subscribes to its
	// own channel, so a broadcast would otherwise match nobody.
	everyone := cm.Channel == notification.ChannelGlobal

	sent := false
	for _, client := range h.clients {
		if everyone || client.Channel == cm.Channel {
			select {
			case client.Send <- h.marshalMessage(ctx, cm.Message):
				logger.Ctx(ctx).Debug("WebSocket message sent",
					zap.String("channel", cm.Channel),
					zap.Stringer("user_id", client.UserID),
					zap.String("type", cm.Message.Type))
				sent = true
			default:
				client.cancel()
				client.closeOnce.Do(func() {
					close(client.Send)
				})
				delete(h.clients, client.UserID)
				logger.Ctx(ctx).Warn("Client buffer full, disconnected",
					zap.String("channel", cm.Channel))
			}
		}
	}
	if !sent {
		logger.Ctx(ctx).Debug("No client found for channel",
			zap.String("channel", cm.Channel),
			zap.String("type", cm.Message.Type))
	}
}

// SendToUser sends a message to a specific user.
func (h *Hub) SendToUser(userID uuid.UUID, msgType string, data any) {
	channel := fmt.Sprintf("%s:%s", notification.ChannelUser, userID)
	message := &Message{
		Channel:   channel,
		Type:      msgType,
		Data:      data,
		CreatedAt: time.Now().Unix(),
	}

	h.ChannelMessage <- &ChannelMessage{
		Channel: channel,
		Message: message,
	}
}

// SendToChannel sends a message to the clients subscribed to the given
// channel. The global channel reaches every client: it is how a broadcast
// published to the notification stream arrives.
func (h *Hub) SendToChannel(channel, msgType string, data any) {
	message := &Message{
		Channel:   channel,
		Type:      msgType,
		Data:      data,
		CreatedAt: time.Now().Unix(),
	}

	h.ChannelMessage <- &ChannelMessage{
		Channel: channel,
		Message: message,
	}
}

// BroadcastToAll broadcasts a message to every online user.
func (h *Hub) BroadcastToAll(msgType string, data any) {
	message := &Message{
		Channel:   notification.ChannelGlobal,
		Type:      msgType,
		Data:      data,
		CreatedAt: time.Now().Unix(),
	}

	h.mu.RLock()
	defer h.mu.RUnlock()

	for _, client := range h.clients {
		select {
		case client.Send <- h.marshalMessage(client.ctx, message):
		default:
			logger.Ctx(client.ctx).Warn("Broadcast failed, client buffer full",
				zap.Stringer("user_id", client.UserID))
		}
	}
}

// GetClientCount returns the number of currently connected clients.
func (h *Hub) GetClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

func (h *Hub) closeAllConnections(ctx context.Context) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for _, client := range h.clients {
		client.cancel()
		client.closeOnce.Do(func() {
			close(client.Send)
		})
		closeConn(client.Conn, websocket.StatusNormalClosure, "server shutdown")
	}
	h.clients = make(map[uuid.UUID]*Client)
	logger.Ctx(ctx).Info("All WebSocket connections closed")
}

func (h *Hub) marshalMessage(ctx context.Context, message *Message) []byte {
	data, err := json.Marshal(message)
	if err != nil {
		logger.Ctx(ctx).Error("Failed to marshal message", zap.Error(err))
		return []byte{}
	}
	return data
}

// ReadPump reads messages from the client connection.
func (c *Client) ReadPump() {
	defer func() {
		c.Hub.Unregister <- c
		closeConn(c.Conn, websocket.StatusNormalClosure, "client disconnected")
	}()

	c.Conn.SetReadLimit(maxMessageSize)

	for {
		select {
		case <-c.ctx.Done():
			return
		default:
			ctx, cancel := context.WithTimeout(c.ctx, readTimeout)
			_, _, err := c.Conn.Read(ctx)
			cancel()

			if err != nil {
				closeStatus := websocket.CloseStatus(err)
				if closeStatus == websocket.StatusNormalClosure || closeStatus == websocket.StatusGoingAway {
					logger.Ctx(c.ctx).Info("WebSocket client disconnected normally",
						zap.Stringer("user_id", c.UserID))
				} else if !errors.Is(c.ctx.Err(), context.Canceled) {
					logger.Ctx(c.ctx).Debug("WebSocket read error",
						zap.Error(err),
						zap.Stringer("user_id", c.UserID))
				}
				return
			}
		}
	}
}

// WritePump writes messages to the client connection.
func (c *Client) WritePump() {
	ticker := time.NewTicker(pingInterval)
	defer func() {
		ticker.Stop()
		closeConn(c.Conn, websocket.StatusNormalClosure, "write pump closed")
	}()

	for {
		select {
		case <-c.ctx.Done():
			return

		case message, ok := <-c.Send:
			if !ok {
				return
			}

			ctx, cancel := context.WithTimeout(c.ctx, writeTimeout)
			err := wsjson.Write(ctx, c.Conn, json.RawMessage(message))
			cancel()

			if err != nil {
				logger.Ctx(c.ctx).Error("Failed to write message",
					zap.Error(err),
					zap.Stringer("user_id", c.UserID))
				return
			}

		case <-ticker.C:
			ctx, cancel := context.WithTimeout(c.ctx, writeTimeout)
			err := c.Conn.Ping(ctx)
			cancel()

			if err != nil {
				logger.Ctx(c.ctx).Debug("Failed to send ping",
					zap.Error(err),
					zap.Stringer("user_id", c.UserID))
				return
			}
		}
	}
}
