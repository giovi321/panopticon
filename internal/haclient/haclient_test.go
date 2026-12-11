package haclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const token = "llat-haclient-0123456789"

// server answers auth, then runs script on each command.
func server(t *testing.T, script func(c *websocket.Conn, cmd map[string]any)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		c.WriteJSON(map[string]any{"type": "auth_required"})
		var auth map[string]any
		if c.ReadJSON(&auth) != nil {
			return
		}
		if auth["access_token"] != token {
			c.WriteJSON(map[string]any{"type": "auth_invalid", "message": "bad " + auth["access_token"].(string)})
			return
		}
		c.WriteJSON(map[string]any{"type": "auth_ok", "ha_version": "2026.12.1"})
		for {
			var cmd map[string]any
			if c.ReadJSON(&cmd) != nil {
				return
			}
			script(c, cmd)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCallsSubscriptionsAndBatches(t *testing.T) {
	srv := server(t, func(c *websocket.Conn, cmd map[string]any) {
		id := cmd["id"]
		switch cmd["type"] {
		case "ping":
			c.WriteJSON(map[string]any{"id": id, "type": "pong"})
		case "subscribe_events":
			// A coalesced batch: the result and an event in one frame.
			c.WriteJSON([]map[string]any{{"id": id, "type": "result", "success": true}, {"id": id, "type": "event", "event": map[string]any{"n": 1}}})
		case "config/area_registry/list":
			c.WriteJSON(map[string]any{"id": id, "type": "result", "success": true, "result": []map[string]any{{"area_id": "rack", "name": "Rack"}}})
		default:
			c.WriteJSON(map[string]any{"id": id, "type": "result", "success": false, "error": map[string]string{"code": "unauthorized", "message": "Unauthorized"}})
		}
	})
	cl, err := New(Options{URL: srv.URL, Token: token, Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	conn, err := cl.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if conn.Version() != "2026.12.1" {
		t.Fatalf("version %q", conn.Version())
	}
	if err := conn.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	areas, err := conn.Areas(ctx)
	if err != nil || len(areas) != 1 || areas[0].Name != "Rack" {
		t.Fatalf("areas %v %v", areas, err)
	}
	if _, err := conn.Devices(ctx); !Unauthorized(err) {
		t.Fatalf("devices: %v", err)
	}
	sub, err := conn.Subscribe(ctx, "subscribe_events", map[string]any{"event_type": "state_changed"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-conn.Events():
		if ev.Sub != sub || !strings.Contains(string(ev.Data), `"n":1`) {
			t.Fatalf("event %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event")
	}
}

func TestMessageCapAndRefusedToken(t *testing.T) {
	srv := server(t, func(c *websocket.Conn, cmd map[string]any) {
		c.WriteJSON(map[string]any{"id": cmd["id"], "type": "result", "success": true, "result": strings.Repeat("x", 4096)})
	})
	cl, _ := New(Options{URL: srv.URL, Token: token, Timeout: 2 * time.Second, MaxMessage: 1024})
	conn, err := cl.Connect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.States(context.Background()); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("oversized message: %v", err)
	}
	select {
	case <-conn.Done():
	case <-time.After(time.Second):
		t.Fatal("connection kept after an oversized message")
	}

	bad, _ := New(Options{URL: srv.URL, Token: "wrong-" + token, Timeout: 2 * time.Second})
	_, err = bad.Connect(context.Background())
	if err == nil || strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), "refused the token") {
		t.Fatalf("refused token: %v", err)
	}
}
