package websocket

import (
	"context"
	"fmt"
	"sync"
	"time"
	"uuid"

	"dexter/services/api/internal/domain/notification"

	"github.com/coder/websocket"
)

// Client represents a connected WebSocket client.
type Client struct {
	Hub       *Hub
	Conn      *websocket.Conn
	UserID    uuid.UUID
	Channel   string
	Send      chan []byte
	ctx       context.Context
	cancel    context.CancelFunc
	closeOnce sync.Once
}

// NewClient creates a new WebSocket client.
func NewClient(hub *Hub, conn *websocket.Conn, userID uuid.UUID, ctx context.Context, cancel context.CancelFunc) *Client {
	return &Client{
		Hub:     hub,
		Conn:    conn,
		UserID:  userID,
		Channel: fmt.Sprintf("%s:%s", notification.ChannelUser, userID),
		Send:    make(chan []byte, 256),
		ctx:     ctx,
		cancel:  cancel,
	}
}

// Hub manages all active WebSocket connections.
type Hub struct {
	clients        map[uuid.UUID]*Client
	Register       chan *Client
	Unregister     chan *Client
	ChannelMessage chan *ChannelMessage
	mu             sync.RWMutex
}

// Message is the wire contract for messages pushed to WebSocket clients.
type Message struct {
	Type      string    `json:"type"`
	Channel   string    `json:"channel"`
	UserID    uuid.UUID `json:"user_id,omitzero"` // omitted for channel-wide messages
	Data      any       `json:"data"`
	CreatedAt int64     `json:"created_at"`
}

// ChannelMessage is a message targeted at a specific channel.
type ChannelMessage struct {
	Channel string
	Message *Message
}

// WebSocket configuration constants
const (
	writeTimeout   = 10 * time.Second
	readTimeout    = 300 * time.Second
	pingInterval   = 30 * time.Second
	maxMessageSize = 32768
)

// closeConn closes a connection on a best-effort basis. The peer may already be
// gone by the time we tear the connection down, in which case the close error
// carries nothing actionable, so it is intentionally discarded.
func closeConn(conn *websocket.Conn, code websocket.StatusCode, reason string) {
	_ = conn.Close(code, reason)
}
