package websocket

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"dexter/services/api/internal/domain/notification"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// TestHandler_HandleConnection_PushesNotification is an end-to-end test of the
// WebSocket path: upgrade, registration, server push and disconnect. It runs
// in a synctest bubble against httptest.NewTestServer's in-memory network, so
// it needs no real sockets, ports or sleeps.
func TestHandler_HandleConnection_PushesNotification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := NewHub()
		hubCtx, stopHub := context.WithCancel(t.Context())
		defer stopHub()
		go hub.Run(hubCtx)

		server := httptest.NewTestServer(t, http.HandlerFunc(NewHandler(hub).HandleConnection))
		userID := uuid.NewV7()

		// 1. Connect: the handler upgrades the request and registers the client.
		conn, _, err := websocket.Dial(t.Context(), "ws://example.com/ws?user_id="+userID.String(),
			&websocket.DialOptions{HTTPClient: server.Client()})
		if err != nil {
			t.Fatalf("Dial() error = %v", err)
		}
		synctest.Wait()
		if got := hub.GetClientCount(); got != 1 {
			t.Fatalf("GetClientCount() after connect = %d, want 1", got)
		}

		// 2. Push: a message addressed to the user arrives on the socket.
		hub.SendToUser(userID, notification.TypePaymentSuccess, map[string]string{"order_id": "42"})

		readCtx, cancelRead := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancelRead()
		var got Message
		if err := wsjson.Read(readCtx, conn, &got); err != nil {
			t.Fatalf("read pushed message: %v", err)
		}
		if got.Type != notification.TypePaymentSuccess {
			t.Errorf("Type = %q, want %q", got.Type, notification.TypePaymentSuccess)
		}
		if want := notification.ChannelUser + ":" + userID.String(); got.Channel != want {
			t.Errorf("Channel = %q, want %q", got.Channel, want)
		}

		// 3. Disconnect: closing the socket unregisters the client.
		if err := conn.Close(websocket.StatusNormalClosure, "done"); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
		synctest.Wait()
		if got := hub.GetClientCount(); got != 0 {
			t.Fatalf("GetClientCount() after disconnect = %d, want 0", got)
		}
	})
}

func TestHandler_HandleConnection_RejectsInvalidUserID(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{name: "missing user_id", query: ""},
		{name: "legacy integer user_id", query: "?user_id=123"},
		{name: "malformed user_id", query: "?user_id=not-a-uuid"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				hub := NewHub()
				hubCtx, stopHub := context.WithCancel(t.Context())
				defer stopHub()
				go hub.Run(hubCtx)

				server := httptest.NewTestServer(t, http.HandlerFunc(NewHandler(hub).HandleConnection))

				conn, _, err := websocket.Dial(t.Context(), "ws://example.com/ws"+tt.query,
					&websocket.DialOptions{HTTPClient: server.Client()})
				if err != nil {
					t.Fatalf("Dial() error = %v", err)
				}
				defer conn.CloseNow() //nolint:errcheck // best-effort cleanup of an already rejected socket

				// The server closes the socket right after the upgrade.
				readCtx, cancelRead := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancelRead()
				if _, _, err := conn.Read(readCtx); websocket.CloseStatus(err) == -1 {
					t.Fatalf("Read() error = %v, want a close frame from the server", err)
				}

				synctest.Wait()
				if got := hub.GetClientCount(); got != 0 {
					t.Fatalf("GetClientCount() = %d, want 0", got)
				}
			})
		})
	}
}
