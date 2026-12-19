package homeassistant

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// readyWait bounds how long a browser stream waits for the shared connection.
var readyWait = 10 * time.Second

// Handler serves the Light Events page from the shared client.
type Handler struct {
	client *Client
	logger *slog.Logger
}

type streamMessage struct {
	Type  string       `json:"type"`
	Light *lightChange `json:"light,omitempty"`
	Error string       `json:"error,omitempty"`
}

func NewHandler(client *Client, logger *slog.Logger) *Handler {
	return &Handler{client: client, logger: logger}
}

func (h *Handler) Status(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(h.client.Status())
}

func (h *Handler) Stream(w http.ResponseWriter, r *http.Request) {
	if h.client.setupError != "" {
		http.Error(w, h.client.setupError, http.StatusServiceUnavailable)
		return
	}

	browser, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer browser.CloseNow()
	ctx := browser.CloseRead(r.Context())

	events, unsubscribe := h.client.Subscribe(256)
	defer unsubscribe()

	if status := h.client.Status(); !status.Connected {
		timer := time.NewTimer(readyWait)
		defer timer.Stop()
	wait:
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				message := h.client.Status().Error
				if message == "" {
					message = "Could not subscribe to Home Assistant. Check its URL and that the server can reach it."
				}
				_ = sendToBrowser(ctx, browser, streamMessage{Type: "error", Error: message})
				_ = browser.Close(websocket.StatusInternalError, "")
				return
			case event, ok := <-events:
				if !ok {
					return
				}
				if event.Type == "status" && event.Status.Connected {
					break wait
				}
			}
		}
	}
	if err := sendToBrowser(ctx, browser, streamMessage{Type: "ready"}); err != nil {
		return
	}

	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				_ = sendToBrowser(ctx, browser, streamMessage{Type: "error", Error: "The light feed fell behind. Start the stream to reconnect."})
				_ = browser.Close(websocket.StatusGoingAway, "")
				return
			}
			if event.Type == "status" && !event.Status.Connected {
				_ = sendToBrowser(ctx, browser, streamMessage{Type: "error", Error: "The Home Assistant connection ended. Start the stream to reconnect."})
				_ = browser.Close(websocket.StatusGoingAway, "")
				return
			}
			if change := lightChangeFrom(event); change != nil {
				if err := sendToBrowser(ctx, browser, streamMessage{Type: "light", Light: change}); err != nil {
					return
				}
			}
		}
	}
}

func sendToBrowser(ctx context.Context, browser *websocket.Conn, msg streamMessage) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return wsjson.Write(ctx, browser, msg)
}

func websocketEndpoint(baseURL string) (*url.URL, error) {
	endpoint, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil ||
		endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" {
		return nil, errors.New("HOME_ASSISTANT_URL must be a Home Assistant URL without credentials, a query, or a fragment")
	}
	switch endpoint.Scheme {
	case "http":
		endpoint.Scheme = "ws"
	case "https":
		endpoint.Scheme = "wss"
	case "ws", "wss":
	default:
		return nil, errors.New("HOME_ASSISTANT_URL must use http, https, ws, or wss")
	}
	path := strings.TrimRight(endpoint.Path, "/")
	if !strings.HasSuffix(path, "/api/websocket") {
		endpoint = endpoint.JoinPath("api", "websocket")
	} else {
		endpoint.Path = path
		endpoint.RawPath = ""
	}
	return endpoint, nil
}
