package homeassistant

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestWebsocketEndpoint(t *testing.T) {
	for _, tc := range []struct {
		base, want string
	}{
		{"http://homeassistant.local:8123/", "ws://homeassistant.local:8123/api/websocket"},
		{"https://home.example/ha", "wss://home.example/ha/api/websocket"},
		{"ws://192.168.1.10:8123/api/websocket/", "ws://192.168.1.10:8123/api/websocket"},
		{"homeassistant.local:8123", ""},
		{"http://user:password@homeassistant.local:8123", ""},
		{"http://homeassistant.local:8123?token=secret", ""},
	} {
		endpoint, err := websocketEndpoint(tc.base)
		var actual string
		if endpoint != nil {
			actual = endpoint.String()
		}
		if actual != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("websocketEndpoint(%q) = %q, %v; want %q", tc.base, actual, err, tc.want)
		}
	}
}

func TestLightStreamFiltersHomeAssistantEvents(t *testing.T) {
	const token = "test-long-lived-token"
	const timestamp = "2026-12-16T22:00:00.123456+00:00"
	upstreamClosed := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/websocket" {
			t.Errorf("unexpected Home Assistant URL: %s", r.URL.Path)
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept Home Assistant socket: %v", err)
			return
		}
		defer conn.CloseNow()
		defer close(upstreamClosed)

		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := wsjson.Write(ctx, conn, map[string]string{"type": "auth_required"}); err != nil {
			t.Errorf("send auth challenge: %v", err)
			return
		}
		var auth map[string]string
		if err := wsjson.Read(ctx, conn, &auth); err != nil || auth["type"] != "auth" || auth["access_token"] != token {
			t.Errorf("invalid auth message or read failure: %v", err)
			return
		}
		if err := wsjson.Write(ctx, conn, map[string]string{"type": "auth_ok"}); err != nil {
			t.Errorf("send auth result: %v", err)
			return
		}
		var subscription struct {
			ID        int    `json:"id"`
			Type      string `json:"type"`
			EventType string `json:"event_type"`
		}
		if err := wsjson.Read(ctx, conn, &subscription); err != nil {
			t.Errorf("read subscription: %v", err)
			return
		}
		if subscription.ID != lightSubscriptionID || subscription.Type != "subscribe_events" || subscription.EventType != "state_changed" {
			t.Errorf("incorrect subscription: %#v", subscription)
		}
		for _, message := range []string{
			`{"id":1,"type":"result","success":true}`,
			`{"id":1,"type":"event","event":{"event_type":"state_changed","data":{"entity_id":"sensor.temperature","new_state":{"state":"22.5"}}}}`,
			`{"id":1,"type":"event","event":{"event_type":"state_changed","data":{"entity_id":"lightmeter.kitchen","new_state":{"state":"on"}}}}`,
			`{"id":2,"type":"event","event":{"event_type":"state_changed","data":{"entity_id":"light.wrong_subscription","new_state":{"state":"on"}}}}`,
			`{"id":1,"type":"event","event":{"event_type":"call_service","data":{"entity_id":"light.wrong_event","new_state":{"state":"on"}}}}`,
			`{"id":1,"type":"event","event":{"event_type":"state_changed","time_fired":"` + timestamp + `","data":{"entity_id":"light.kitchen","old_state":{"state":"on","attributes":{"brightness":64}},"new_state":{"state":"on","attributes":{"friendly_name":"Kitchen","brightness":128}}}}}`,
			`{"id":1,"type":"event","event":{"event_type":"state_changed","time_fired":"` + timestamp + `","data":{"entity_id":"light.kitchen","old_state":{"state":"on","attributes":{"friendly_name":"Kitchen","brightness":128}},"new_state":null}}}`,
		} {
			if err := wsjson.Write(ctx, conn, json.RawMessage(message)); err != nil {
				t.Errorf("send Home Assistant event: %v", err)
				return
			}
		}
		if _, _, err := conn.Read(ctx); ctx.Err() != nil {
			t.Errorf("Home Assistant connection stayed open after browser disconnected: %v", err)
		}
	}))
	defer upstream.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := New(upstream.URL, token, logger)
	web := httptest.NewServer(http.HandlerFunc(handler.Stream))
	defer web.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	socket, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(web.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.CloseNow()

	var ready, first, second streamMessage
	if err := wsjson.Read(ctx, socket, &ready); err != nil || ready.Type != "ready" {
		t.Fatalf("ready = %#v, %v", ready, err)
	}
	if err := wsjson.Read(ctx, socket, &first); err != nil {
		t.Fatal(err)
	}
	change := first.Light
	if first.Type != "light" || change == nil || change.EntityID != "light.kitchen" ||
		change.Name != "Kitchen" || change.TimeFired != timestamp || change.Previous == nil || change.Current == nil {
		t.Fatalf("unexpected light event: %#v", change)
	}
	if change.Previous.State != "on" || change.Current.State != "on" ||
		change.Previous.Brightness == nil || *change.Previous.Brightness != 64 ||
		change.Current.Brightness == nil || *change.Current.Brightness != 128 {
		t.Errorf("expected a brightness-only update, got %#v", change)
	}
	if err := wsjson.Read(ctx, socket, &second); err != nil {
		t.Fatal(err)
	}
	if change := second.Light; second.Type != "light" || change == nil || change.Name != "Kitchen" ||
		change.Previous == nil || change.Current != nil {
		t.Errorf("unexpected removal event: %#v", change)
	}
	_ = socket.Close(websocket.StatusNormalClosure, "")
	select {
	case <-upstreamClosed:
	case <-ctx.Done():
		t.Fatal("Home Assistant connection was not closed when the browser disconnected")
	}
}

func TestStreamRequiresSetup(t *testing.T) {
	handler := New("", "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	status := httptest.NewRecorder()
	handler.Status(status, httptest.NewRequest(http.MethodGet, "/api/home-assistant/status", nil))
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"configured":false`) {
		t.Errorf("unexpected unconfigured status: %d %s", status.Code, status.Body.String())
	}
	stream := httptest.NewRecorder()
	handler.Stream(stream, httptest.NewRequest(http.MethodGet, "/api/home-assistant/light-events", nil))
	if stream.Code != http.StatusServiceUnavailable {
		t.Errorf("stream status = %d, want 503", stream.Code)
	}
}
