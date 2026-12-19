// Package messaging holds the wire contracts shared by the messaging
// publishers and consumers (Redis Stream payload encoding).
package messaging

import "uuid"

// Message is the notification message wire contract carried over the
// Redis Stream between publishers and consumers.
type Message struct {
	Type      string    `json:"type"`
	Channel   string    `json:"channel"`
	UserID    uuid.UUID `json:"user_id,omitzero"` // zero for channel-wide messages
	Data      any       `json:"data"`
	CreatedAt int64     `json:"created_at"`
}
