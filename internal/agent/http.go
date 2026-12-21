package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/prasenjit-net/my-home/internal/tasks"
)

const (
	sessionTTL   = 30 * time.Minute
	turnTimeout  = 75 * time.Second
	maxSessions  = 32
	maxTurns     = 20
	messageLimit = 4000
	ownerCookie  = "my_home_agent"
)

type Handler struct {
	agent        agent
	providerName string
	modelName    string
	setupErr     string
	origins      *http.CrossOriginProtection

	mu       sync.Mutex
	sessions map[string]*session
}

type session struct {
	owner    string
	expires  time.Time
	cancel   context.CancelFunc
	history  []conversationItem
	messages []chatMessage
}

type sessionView struct {
	ID       string        `json:"id"`
	Messages []chatMessage `json:"messages"`
}

// Options configures the agent.
type Options struct {
	// Provider is the model API: "openai" (the default) or "anthropic".
	Provider string
	// Model and Key override the provider's MODEL and API_KEY environment
	// variables, such as ANTHROPIC_MODEL and ANTHROPIC_API_KEY.
	Model, Key string
	// MCPServers is a JSON array of MCP servers, as in AGENT_MCP_SERVERS.
	MCPServers       string
	AppName, Version string
	Tasks            *tasks.Service
	Logger           *slog.Logger
}

func New(options Options) *Handler {
	name := strings.ToLower(strings.TrimSpace(options.Provider))
	if name == "" {
		name = "openai"
	}
	instructions := agentInstructions
	if options.Tasks != nil {
		instructions += taskInstructions
	}
	h := &Handler{
		origins: http.NewCrossOriginProtection(), sessions: make(map[string]*session),
		agent: agent{native: nativeTools(options.AppName, options.Version, options.Tasks), logger: options.Logger},
	}

	chosen, known := providers[name]
	if !known {
		h.providerName, h.modelName = name, ""
		h.agent.model = unavailableModel{}
		h.setupErr = "agent.provider must be " + providerNames() + ", not “" + options.Provider + "”. Fix config.yaml and restart my-home."
		return h
	}
	key := firstSet(options.Key, chosen.keyEnv, "")
	h.providerName = chosen.label
	h.modelName = firstSet(options.Model, chosen.modelEnv, chosen.defaultModel)
	h.agent.model = chosen.build(key, h.modelName, os.Getenv(chosen.baseEnv), instructions)
	servers, err := parseMCPServers(options.MCPServers)
	h.agent.mcp = servers
	if key == "" {
		h.setupErr = "Set " + chosen.keyEnv + " in the server’s .env file and restart it."
	} else if err != nil {
		h.setupErr = err.Error()
	}
	return h
}

// unavailableModel stands in when no provider could be set up. The handler
// refuses turns first, so it is never asked.
type unavailableModel struct{}

func (unavailableModel) complete(context.Context, []conversationItem, []toolDefinition, bool) (completion, error) {
	return completion{}, errors.New("no model provider is configured")
}

func (h *Handler) Mount(router chi.Router) {
	router.Get("/status", h.status)
	router.Get("/sessions/{id}", h.get)
	router.Group(func(router chi.Router) {
		router.Use(h.origins.Handler)
		router.Post("/sessions", h.create)
		router.Post("/sessions/{id}/messages", h.send)
		router.Delete("/sessions/{id}", h.close)
	})
}

func (h *Handler) status(w http.ResponseWriter, _ *http.Request) {
	type status struct {
		Configured  bool     `json:"configured"`
		Provider    string   `json:"provider"`
		Model       string   `json:"model"`
		NativeTools []string `json:"nativeTools"`
		MCPServers  []string `json:"mcpServers"`
		Error       string   `json:"error,omitempty"`
	}
	result := status{Configured: h.setupErr == "", Provider: h.providerName, Model: h.modelName, Error: h.setupErr, MCPServers: []string{}}
	for _, tool := range h.agent.native {
		result.NativeTools = append(result.NativeTools, tool.definition.name)
	}
	for _, server := range h.agent.mcp {
		result.MCPServers = append(result.MCPServers, server.Name)
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	if h.setupErr != "" {
		writeError(w, http.StatusServiceUnavailable, h.setupErr)
		return
	}

	h.mu.Lock()
	now := time.Now()
	for id, session := range h.sessions {
		if session.cancel == nil && !now.Before(session.expires) {
			delete(h.sessions, id)
		}
	}
	if len(h.sessions) >= maxSessions {
		h.mu.Unlock()
		writeError(w, http.StatusServiceUnavailable, "Too many active agent sessions. Close a session and try again.")
		return
	}
	owner := readOwner(r)
	if owner == "" {
		owner = rand.Text()
		http.SetCookie(w, &http.Cookie{
			Name: ownerCookie, Value: owner, Path: "/", HttpOnly: true,
			SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil,
		})
	}
	id := rand.Text()
	h.sessions[id] = &session{owner: owner, expires: now.Add(sessionTTL), messages: []chatMessage{}}
	h.mu.Unlock()
	writeJSON(w, http.StatusCreated, sessionView{ID: id, Messages: []chatMessage{}})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	h.mu.Lock()
	s := h.findSession(id, readOwner(r))
	if s == nil {
		h.mu.Unlock()
		sessionNotFound(w)
		return
	}
	s.expires = time.Now().Add(sessionTTL)
	view := sessionView{ID: id, Messages: append([]chatMessage{}, s.messages...)}
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, view)
}

func (h *Handler) send(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Message string `json:"message"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 24<<10))
	if decoder.Decode(&payload) != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "Send a JSON message.")
		return
	}

	// The server-wide deadline is tuned for short requests. A tool turn may
	// make multiple upstream calls, so this route gets its own write deadline.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(turnTimeout + 5*time.Second))
	view, _, err := h.answer(r.Context(), readOwner(r), chi.URLParam(r, "id"), payload.Message, false)
	if turnErr, ok := err.(*TurnError); ok {
		writeError(w, turnErr.Status, turnErr.Message)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// TurnError is why a turn was refused or failed: an HTTP status and a
// message that can be shown, or spoken, to the user.
type TurnError struct {
	Status  int
	Message string
}

func (e *TurnError) Error() string { return e.Message }

// answer runs one turn in the owner's session. Every error is a *TurnError.
func (h *Handler) answer(parent context.Context, owner, id, text string, spoken bool) (sessionView, chatMessage, error) {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > messageLimit {
		return sessionView{}, chatMessage{}, &TurnError{http.StatusBadRequest, "Messages must be between 1 and 4,000 characters."}
	}

	h.mu.Lock()
	s := h.findSession(id, owner)
	switch {
	case s == nil:
		h.mu.Unlock()
		return sessionView{}, chatMessage{}, &TurnError{http.StatusNotFound, sessionGone}
	case s.cancel != nil:
		h.mu.Unlock()
		return sessionView{}, chatMessage{}, &TurnError{http.StatusConflict, "This session is already answering a message."}
	case len(s.messages)/2 >= maxTurns:
		h.mu.Unlock()
		return sessionView{}, chatMessage{}, &TurnError{http.StatusConflict, "This session has reached 20 turns. Close it and start a new session."}
	}
	ctx, cancel := context.WithTimeout(parent, turnTimeout)
	s.cancel = cancel
	previous := append([]conversationItem(nil), s.history...)
	ctx = withTurn(ctx, turn{owner: s.owner, session: id, sequence: len(s.messages) / 2})
	h.mu.Unlock()
	defer cancel()

	history, reply, err := h.agent.run(ctx, previous, text, spoken)
	if err == nil {
		err = ctx.Err()
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessions[id] != s {
		return sessionView{}, chatMessage{}, &TurnError{http.StatusNotFound, sessionGone}
	}
	s.cancel = nil
	s.expires = time.Now().Add(sessionTTL)
	asked := chatMessage{Role: "user", Text: text, Spoken: spoken}
	if err != nil {
		status, message := turnError(err)
		if history != nil {
			// A change was committed before the failure: keep the exchange so
			// the next turn knows, and name the change in the error.
			s.history = history
			s.messages = append(s.messages, asked, reply)
			message += " " + reply.Text
		}
		h.agent.logger.Warn("agent turn failed", "error", err, "committed", history != nil, "spoken", spoken)
		return sessionView{}, chatMessage{}, &TurnError{status, message}
	}
	s.history = history
	s.messages = append(s.messages, asked, reply)
	return sessionView{ID: id, Messages: append([]chatMessage{}, s.messages...)}, reply, nil
}

// Message is one entry in an agent session's transcript.
type Message = chatMessage

// SetupError says why the agent cannot answer, or is empty when it can.
func (h *Handler) SetupError() string { return h.setupErr }

// HasSession reports whether the owner holds the open session id.
func (h *Handler) HasSession(owner, id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.findSession(id, owner) != nil
}

// Reply answers a message the owner spoke in their session id. The model is
// asked for a short answer meant to be heard. Every error is a *TurnError.
func (h *Handler) Reply(ctx context.Context, owner, id, text string) (Message, error) {
	_, reply, err := h.answer(ctx, owner, id, text, true)
	return reply, err
}

func (h *Handler) close(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	h.mu.Lock()
	s := h.findSession(id, readOwner(r))
	if s != nil {
		delete(h.sessions, id)
		if s.cancel != nil {
			s.cancel()
		}
	}
	h.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// The caller holds h.mu while looking up or modifying a session.
func (h *Handler) findSession(id, owner string) *session {
	s := h.sessions[id]
	if s == nil || owner == "" || s.owner != owner {
		return nil
	}
	if s.cancel == nil && !time.Now().Before(s.expires) {
		delete(h.sessions, id)
		return nil
	}
	return s
}

func readOwner(r *http.Request) string {
	cookie, err := r.Cookie(ownerCookie)
	if err != nil || len(cookie.Value) < 26 || len(cookie.Value) > 128 {
		return ""
	}
	return cookie.Value
}

const sessionGone = "This agent session has closed or expired."

func sessionNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, sessionGone)
}

func turnError(err error) (int, string) {
	var provider *providerError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "The agent timed out. Try a shorter request."
	case errors.Is(err, errHistoryLimit):
		return http.StatusConflict, "This session has reached its context limit. Start a new session."
	case errors.Is(err, errToolLimit):
		return http.StatusUnprocessableEntity, "The agent reached its tool-call limit for this turn."
	case errors.As(err, &provider):
		return provider.turnError()
	default:
		return http.StatusBadGateway, "The agent could not complete this turn. Check the server logs or try again."
	}
}

// responsesEndpoint honors OPENAI_BASE_URL, as the OpenAI SDKs do, for a
// compatible proxy or a local test server.
func responsesEndpoint(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return openAIResponses
	}
	return base + "/responses"
}

// ReadOwner returns the pseudonymous agent owner ID from the request cookie,
// so other routes can tell "this browser" from "another browser".
func ReadOwner(r *http.Request) string { return readOwner(r) }

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
