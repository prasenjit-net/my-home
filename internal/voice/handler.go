// Package voice runs spoken conversations with the agent: the browser
// detects when the user starts and stops speaking, Gemini transcribes each
// utterance, the agent answers it, and Gemini reads the answer back.
package voice

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/prasenjit-net/my-home/internal/agent"
	"github.com/prasenjit-net/my-home/internal/auth"
)

const (
	maxUtteranceSeconds = 30
	// The browser ends an utterance after this much silence.
	silenceMilliseconds = 1100
	idleTimeout         = 3 * time.Minute
	maxConversation     = 30 * time.Minute
)

// Agent answers spoken messages in an agent session.
type Agent interface {
	SetupError() string
	HasSession(owner, id string) bool
	Reply(ctx context.Context, owner, id, text string) (agent.Message, error)
}

type Handler struct {
	apiKey string
	agent  Agent
	logger *slog.Logger

	liveURL string
	ttsURL  string
	client  *http.Client
}

type browserEvent struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

func New(apiKey string, assistant Agent, logger *slog.Logger) *Handler {
	return &Handler{
		apiKey:  strings.TrimSpace(apiKey),
		agent:   assistant,
		logger:  logger,
		liveURL: liveEndpoint,
		ttsURL:  ttsEndpoint,
		client: &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (h *Handler) setupError() string {
	if h.apiKey == "" {
		return "Set GEMINI_API_KEY in the server’s .env file and restart it."
	}
	if message := h.agent.SetupError(); message != "" {
		return "The agent is not set up. " + message
	}
	return ""
}

func (h *Handler) Status(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	problem := h.setupError()
	_ = json.NewEncoder(w).Encode(struct {
		Configured          bool   `json:"configured"`
		Error               string `json:"error,omitempty"`
		MaxUtteranceSeconds int    `json:"maxUtteranceSeconds"`
		SilenceMilliseconds int    `json:"silenceMilliseconds"`
		IdleSeconds         int    `json:"idleSeconds"`
	}{problem == "", problem, maxUtteranceSeconds, silenceMilliseconds, int(idleTimeout / time.Second)})
}

// Conversation upgrades to a WebSocket that carries a whole spoken
// conversation in the agent session named by the session query parameter.
func (h *Handler) Conversation(w http.ResponseWriter, r *http.Request) {
	if problem := h.setupError(); problem != "" {
		http.Error(w, problem, http.StatusServiceUnavailable)
		return
	}
	user, _ := auth.UserFrom(r.Context())
	owner, session := user.ID, r.URL.Query().Get("session")
	if !h.agent.HasSession(owner, session) {
		http.Error(w, "Start an agent session before talking to it.", http.StatusNotFound)
		return
	}

	browser, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer browser.CloseNow()
	browser.SetReadLimit(64 << 10)

	ctx, cancel := context.WithTimeout(r.Context(), maxConversation)
	defer cancel()
	c := &conversation{Handler: h, browser: browser, owner: owner, session: session}
	err = c.run(ctx)

	ending := ""
	switch {
	case err == nil, websocket.CloseStatus(err) != -1, errors.Is(err, context.Canceled):
	case errors.Is(err, context.DeadlineExceeded):
		ending = "The conversation reached its 30-minute limit. Start it again to keep talking."
	default:
		h.logger.Warn("voice conversation failed", "error", err)
		ending = "The voice conversation stopped unexpectedly. Check the server logs or start it again."
	}
	if ending != "" {
		writeCtx, stop := context.WithTimeout(context.WithoutCancel(r.Context()), time.Second)
		defer stop()
		_ = wsjson.Write(writeCtx, browser, browserEvent{Type: "closed", Text: ending})
	}
	_ = browser.Close(websocket.StatusNormalClosure, "")
}
