package websocket

import (
	"context"
	"net/http"
	"uuid"

	"dexter/pkg/core/logger"
	"dexter/pkg/http/response"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// Handler handles WebSocket requests.
type Handler struct {
	hub *Hub
}

type statsResponse struct {
	ConnectedClients int `json:"connected_clients"`
}

// NewHandler creates a WebSocket handler.
func NewHandler(hub *Hub) *Handler {
	return &Handler{hub: hub}
}

// HandleConnection handles a WebSocket connection (plain net/http handler).
func (h *Handler) HandleConnection(w http.ResponseWriter, r *http.Request) {
	userIDStr := r.URL.Query().Get("user_id")

	// Upgrade to a WebSocket connection
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionContextTakeover,
		OriginPatterns:  []string{"*"},
	})
	if err != nil {
		logger.Ctx(r.Context()).Error("Failed to upgrade WebSocket", zap.Error(err))
		return
	}

	// Validate parameters
	if userIDStr == "" {
		closeConn(conn, websocket.StatusBadGateway, "user_id is required")
		return
	}

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		closeConn(conn, websocket.StatusBadGateway, "invalid user_id")
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	client := NewClient(h.hub, conn, userID, ctx, cancel)

	h.hub.Register <- client

	logger.Ctx(r.Context()).Info("WebSocket connected",
		zap.Stringer("user_id", userID),
		zap.String("channel", client.Channel))

	go client.WritePump()
	go client.ReadPump()
}

// GetStats returns WebSocket connection statistics.
func (h *Handler) GetStats(c *gin.Context) {
	response.OK(c, statsResponse{
		ConnectedClients: h.hub.GetClientCount(),
	})
}
