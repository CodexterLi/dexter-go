package websocket

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"uuid"

	"dexter/services/api/internal/domain/notification"
)

// startHub runs a Hub inside the current synctest bubble and stops it when the
// test ends. It deliberately does not derive from t.Context(): that context is
// cancelled before cleanups run, which would stop the Hub while clients
// registered by connect are still waiting to be unregistered.
func startHub(t *testing.T) *Hub {
	t.Helper()

	hub := NewHub()
	ctx, cancel := context.WithCancel(context.Background())
	go hub.Run(ctx)
	t.Cleanup(cancel)
	return hub
}

// connect registers a client without a network connection: these tests drive
// the Hub's routing, which only touches the client's Send channel. The client
// is unregistered before the Hub stops so the Hub never closes the nil Conn.
func connect(t *testing.T, hub *Hub, userID uuid.UUID) *Client {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	client := NewClient(hub, nil, userID, ctx, cancel)
	hub.Register <- client
	synctest.Wait()

	t.Cleanup(func() {
		hub.Unregister <- client
		synctest.Wait()
	})
	return client
}

// receive returns the next queued message without blocking.
func receive(t *testing.T, client *Client) (map[string]any, bool) {
	t.Helper()

	select {
	case raw, ok := <-client.Send:
		if !ok {
			t.Fatal("Send channel is closed")
		}
		var msg map[string]any
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatalf("decode message %q: %v", raw, err)
		}
		return msg, true
	default:
		return nil, false
	}
}

func TestHub_SendToUser_DeliversOnlyToTargetUser(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := startHub(t)
		alice := connect(t, hub, uuid.NewV7())
		bob := connect(t, hub, uuid.NewV7())

		hub.SendToUser(alice.UserID, notification.TypePaymentSuccess, map[string]string{"order_id": "42"})
		synctest.Wait()

		msg, ok := receive(t, alice)
		if !ok {
			t.Fatal("target user received nothing")
		}
		if msg["type"] != notification.TypePaymentSuccess {
			t.Errorf("type = %v, want %q", msg["type"], notification.TypePaymentSuccess)
		}
		if want := notification.ChannelUser + ":" + alice.UserID.String(); msg["channel"] != want {
			t.Errorf("channel = %v, want %q", msg["channel"], want)
		}
		if data, _ := msg["data"].(map[string]any); data["order_id"] != "42" {
			t.Errorf("data = %v, want order_id 42", msg["data"])
		}
		if _, present := msg["user_id"]; present {
			t.Errorf("user_id = %v, want the unset field omitted", msg["user_id"])
		}

		if extra, ok := receive(t, bob); ok {
			t.Fatalf("another user received the message: %v", extra)
		}
	})
}

func TestHub_BroadcastToAll_ReachesEveryClient(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := startHub(t)
		clients := []*Client{
			connect(t, hub, uuid.NewV7()),
			connect(t, hub, uuid.NewV7()),
			connect(t, hub, uuid.NewV7()),
		}

		hub.BroadcastToAll(notification.TypeSystemMaintenance, "back in five minutes")

		for i, client := range clients {
			msg, ok := receive(t, client)
			if !ok {
				t.Fatalf("client %d received nothing", i)
			}
			if msg["channel"] != notification.ChannelGlobal {
				t.Errorf("client %d channel = %v, want %q", i, msg["channel"], notification.ChannelGlobal)
			}
			if msg["data"] != "back in five minutes" {
				t.Errorf("client %d data = %v", i, msg["data"])
			}
		}
	})
}

// TestHub_SendToChannel_GlobalReachesEveryClient guards the broadcasts that
// come in over the notification stream. The consumer hands every message to
// SendToChannel, and one for the global channel used to reach nobody, because
// each client is subscribed to its own channel only.
func TestHub_SendToChannel_GlobalReachesEveryClient(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := startHub(t)
		clients := []*Client{
			connect(t, hub, uuid.NewV7()),
			connect(t, hub, uuid.NewV7()),
		}

		hub.SendToChannel(notification.ChannelGlobal, notification.TypeSystemMaintenance, "back in five minutes")
		synctest.Wait()

		for i, client := range clients {
			msg, ok := receive(t, client)
			if !ok {
				t.Fatalf("client %d received nothing", i)
			}
			if msg["channel"] != notification.ChannelGlobal {
				t.Errorf("client %d channel = %v, want %q", i, msg["channel"], notification.ChannelGlobal)
			}
			if msg["data"] != "back in five minutes" {
				t.Errorf("client %d data = %v", i, msg["data"])
			}
		}
	})
}

func TestHub_Unregister_ReleasesClient(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := startHub(t)
		ctx, cancel := context.WithCancel(context.Background())
		client := NewClient(hub, nil, uuid.NewV7(), ctx, cancel)

		hub.Register <- client
		synctest.Wait()
		if got := hub.GetClientCount(); got != 1 {
			t.Fatalf("GetClientCount() after register = %d, want 1", got)
		}

		hub.Unregister <- client
		synctest.Wait()

		if got := hub.GetClientCount(); got != 0 {
			t.Fatalf("GetClientCount() after unregister = %d, want 0", got)
		}
		if _, open := <-client.Send; open {
			t.Error("Send channel is still open after unregister")
		}
		if client.ctx.Err() == nil {
			t.Error("client context is still live after unregister")
		}
	})
}
