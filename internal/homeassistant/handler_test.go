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

func TestStatusReportsSetup(t *testing.T) {
	handler := NewHandler(NewClient("", "", quietLogger()), quietLogger())
	status := httptest.NewRecorder()
	handler.Status(status, httptest.NewRequest(http.MethodGet, "/api/home-assistant/status", nil))
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"configured":false`) {
		t.Errorf("unexpected unconfigured status: %d %s", status.Code, status.Body.String())
	}
}

func TestStatusReportsRejectedToken(t *testing.T) {
	fake := hatest.New(t)
	client := NewClient(fake.URL, "wrong-token", quietLogger())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go client.Run(ctx)
	waitFor(t, "auth failure", func() bool { return client.Status().Error != "" })
	if got := client.Status().Error; !strings.Contains(got, "rejected the token") {
		t.Fatalf("status error = %q", got)
	}
}
