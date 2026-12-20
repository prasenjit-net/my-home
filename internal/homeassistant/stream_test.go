package homeassistant

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/prasenjit-net/my-home/internal/homeassistant/hatest"
)

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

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

// startClient runs a client against the fake until the test ends.
func startClient(t *testing.T, fake *hatest.Server) *Client {
	t.Helper()
	client := NewClient(fake.URL, hatest.Token, quietLogger())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		client.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return client
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLightStreamFiltersSharedFeed(t *testing.T) {
	fake := hatest.New(t)
	fake.SetState("light.kitchen", "on", map[string]any{"brightness": 64.0})
	client := startClient(t, fake)
	waitFor(t, "initial sync", client.Synced)

	web := httptest.NewServer(http.HandlerFunc(NewHandler(client, quietLogger()).Stream))
	defer web.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	socket, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(web.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.CloseNow()

	var ready streamMessage
	if err := wsjson.Read(ctx, socket, &ready); err != nil || ready.Type != "ready" {
		t.Fatalf("ready = %#v, %v", ready, err)
	}
	fake.SetState("sensor.temperature", "22.5", nil)
	fake.SetState("lightmeter.kitchen", "on", nil)
	fake.SetState("light.kitchen", "on", map[string]any{"friendly_name": "Kitchen", "brightness": 128.0})

	var first streamMessage
	if err := wsjson.Read(ctx, socket, &first); err != nil {
		t.Fatal(err)
	}
	change := first.Light
	if first.Type != "light" || change == nil || change.EntityID != "light.kitchen" || change.Name != "Kitchen" ||
		change.TimeFired == "" || change.Previous == nil || change.Current == nil {
		t.Fatalf("unexpected light event: %#v", first)
	}
	if change.Previous.Brightness == nil || *change.Previous.Brightness != 64 ||
		change.Current.Brightness == nil || *change.Current.Brightness != 128 {
		t.Errorf("expected a brightness-only update, got %#v", change)
	}

	// The browser stream ends with an error when the shared connection drops,
	// but the shared connection itself reconnects.
	connections := fake.Connections()
	fake.Drop()
	var ended streamMessage
	if err := wsjson.Read(ctx, socket, &ended); err != nil || ended.Type != "error" {
		t.Fatalf("drop = %#v, %v", ended, err)
	}
	if !fake.WaitConnections(ctx, connections+1) {
		t.Fatal("client did not reconnect")
	}
	waitFor(t, "resync", client.Synced)
	if len(fake.Calls()) != 0 {
		t.Fatal("stream made service calls")
	}
}

func TestStreamRequiresSetup(t *testing.T) {
	handler := NewHandler(NewClient("", "", quietLogger()), quietLogger())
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

func TestStreamReportsRejectedToken(t *testing.T) {
	fake := hatest.New(t)
	client := NewClient(fake.URL, "wrong-token", quietLogger())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go client.Run(ctx)
	waitFor(t, "auth failure", func() bool { return client.Status().Error != "" })
	if got := client.Status().Error; !strings.Contains(got, "rejected the token") {
		t.Fatalf("status error = %q", got)
	}

	previous := readyWait
	readyWait = 50 * time.Millisecond
	defer func() { readyWait = previous }()
	web := httptest.NewServer(http.HandlerFunc(NewHandler(client, quietLogger()).Stream))
	defer web.Close()
	socket, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(web.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.CloseNow()
	var message streamMessage
	if err := wsjson.Read(ctx, socket, &message); err != nil || message.Type != "error" || !strings.Contains(message.Error, "token") {
		t.Fatalf("message = %#v, %v", message, err)
	}
}
