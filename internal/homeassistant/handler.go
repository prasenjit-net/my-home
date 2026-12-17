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

type Handler struct {
	endpoint    *url.URL
	accessToken string
	setupError  string
	logger      *slog.Logger
	client      *http.Client
}

type streamMessage struct {
	Type  string       `json:"type"`
	Light *lightChange `json:"light,omitempty"`
	Error string       `json:"error,omitempty"`
}

func New(baseURL, accessToken string, logger *slog.Logger) *Handler {
	h := &Handler{
		accessToken: strings.TrimSpace(accessToken),
		logger:      logger,
		client: &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	switch {
	case strings.TrimSpace(baseURL) == "" || h.accessToken == "":
		h.setupError = "Set HOME_ASSISTANT_URL and HOME_ASSISTANT_TOKEN in the server’s .env file, then restart it."
	default:
		endpoint, err := websocketEndpoint(baseURL)
		if err != nil {
			h.setupError = err.Error()
		} else {
			h.endpoint = endpoint
		}
	}
	return h
}

func (h *Handler) Status(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Configured bool   `json:"configured"`
		Error      string `json:"error,omitempty"`
	}{h.setupError == "", h.setupError})
}

func (h *Handler) Stream(w http.ResponseWriter, r *http.Request) {
	if h.setupError != "" {
		http.Error(w, h.setupError, http.StatusServiceUnavailable)
		return
	}

	browser, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer browser.CloseNow()
	ctx := browser.CloseRead(r.Context())

	upstream, err := h.subscribe(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		h.logger.Warn("home assistant subscription failed", "error", err)
		message := "Could not subscribe to Home Assistant. Check its URL and that the server can reach it."
		switch {
		case errors.Is(err, errAuthRejected):
			message = "Home Assistant rejected the token. Check HOME_ASSISTANT_TOKEN."
		case errors.Is(err, errSubscriptionRejected):
			message = "Home Assistant refused the subscription. Check that the token can read state changes."
		}
		_ = sendToBrowser(ctx, browser, streamMessage{Type: "error", Error: message})
		_ = browser.Close(websocket.StatusInternalError, "")
		return
	}
	defer upstream.CloseNow()

	if err := sendToBrowser(ctx, browser, streamMessage{Type: "ready"}); err != nil {
		return
	}

	for {
		var message upstreamMessage
		if err := wsjson.Read(ctx, upstream, &message); err != nil {
			if ctx.Err() == nil {
				h.logger.Warn("home assistant stream ended", "error", err)
				_ = sendToBrowser(ctx, browser, streamMessage{Type: "error", Error: "The Home Assistant connection ended. Start the stream to reconnect."})
				_ = browser.Close(websocket.StatusGoingAway, "")
			}
			return
		}
		if change := message.lightChange(); change != nil {
			if err := sendToBrowser(ctx, browser, streamMessage{Type: "light", Light: change}); err != nil {
				return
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
