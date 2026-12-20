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
	agent     agent
	modelName string
	setupErr  string
	origins   *http.CrossOriginProtection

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

func New(key, modelName, mcpConfig, appName, buildVersion string, taskService *tasks.Service, logger *slog.Logger) *Handler {
	key = strings.TrimSpace(key)
	modelName = strings.TrimSpace(modelName)
	if modelName == "" {
		modelName = defaultModel
	}
	servers, err := parseMCPServers(mcpConfig)
	instructions := agentInstructions
	if taskService != nil {
		instructions += taskInstructions
	}
	h := &Handler{
		modelName: modelName, origins: http.NewCrossOriginProtection(), sessions: make(map[string]*session),
		agent: agent{
			model: &openAIModel{
				key: key, model: modelName, endpoint: responsesEndpoint(os.Getenv("OPENAI_BASE_URL")), instructions: instructions,
				http: &http.Client{CheckRedirect: rejectRedirect},
			},
			native: nativeTools(appName, buildVersion, taskService), mcp: servers, logger: logger,
		},
	}
	if key == "" {
		h.setupErr = "Set OPENAI_API_KEY in the server’s .env file and restart it."
	} else if err != nil {
		h.setupErr = err.Error()
	}
	return h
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
		Model       string   `json:"model"`
		NativeTools []string `json:"nativeTools"`
		MCPServers  []string `json:"mcpServers"`
		Error       string   `json:"error,omitempty"`
	}
	result := status{Configured: h.setupErr == "", Model: h.modelName, Error: h.setupErr, MCPServers: []string{}}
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
	text := strings.TrimSpace(payload.Message)
	if text == "" || utf8.RuneCountInString(text) > messageLimit {
		writeError(w, http.StatusBadRequest, "Messages must be between 1 and 4,000 characters.")
		return
	}

	id := chi.URLParam(r, "id")
	h.mu.Lock()
	s := h.findSession(id, readOwner(r))
	switch {
	case s == nil:
		h.mu.Unlock()
		sessionNotFound(w)
		return
	case s.cancel != nil:
		h.mu.Unlock()
		writeError(w, http.StatusConflict, "This session is already answering a message.")
		return
	case len(s.messages)/2 >= maxTurns:
		h.mu.Unlock()
		writeError(w, http.StatusConflict, "This session has reached 20 turns. Close it and start a new session.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), turnTimeout)
	s.cancel = cancel
	previous := append([]conversationItem(nil), s.history...)
	ctx = withTurn(ctx, turn{owner: s.owner, session: id, sequence: len(s.messages) / 2})
	h.mu.Unlock()
	defer cancel()

	// The server-wide deadline is tuned for short requests. A tool turn may
	// make multiple upstream calls, so this route gets its own write deadline.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(turnTimeout + 5*time.Second))
	history, reply, err := h.agent.run(ctx, previous, text)
	if err == nil {
		err = ctx.Err()
	}

	h.mu.Lock()
	if h.sessions[id] != s {
		h.mu.Unlock()
		sessionNotFound(w)
		return
	}
	s.cancel = nil
	s.expires = time.Now().Add(sessionTTL)
	if err != nil {
		status, message := turnError(err)
		if history != nil {
			// A change was committed before the failure: keep the exchange so
			// the next turn knows, and name the change in the error.
			s.history = history
			s.messages = append(s.messages, chatMessage{Role: "user", Text: text}, reply)
			message += " " + reply.Text
		}
		h.mu.Unlock()
		h.agent.logger.Warn("agent turn failed", "error", err, "committed", history != nil)
		writeError(w, status, message)
		return
	}
	s.history = history
	s.messages = append(s.messages, chatMessage{Role: "user", Text: text}, reply)
	view := sessionView{ID: id, Messages: append([]chatMessage{}, s.messages...)}
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, view)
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

func sessionNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "This agent session has closed or expired.")
}

func turnError(err error) (int, string) {
	var provider *openAIStatusError
	providerError := errors.As(err, &provider)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "The agent timed out. Try a shorter request."
	case errors.Is(err, errHistoryLimit):
		return http.StatusConflict, "This session has reached its context limit. Start a new session."
	case errors.Is(err, errToolLimit):
		return http.StatusUnprocessableEntity, "The agent reached its tool-call limit for this turn."
	case providerError && (provider.code == "model_not_found" || provider.status == http.StatusNotFound && provider.code == ""):
		return http.StatusBadGateway, "OpenAI could not access " + provider.model + ". Set OPENAI_MODEL to a model available to your API project and restart my-home."
	case providerError && (provider.status == http.StatusUnauthorized || provider.status == http.StatusForbidden):
		return http.StatusBadGateway, "OpenAI denied the request. Check the API key and model access."
	case providerError && provider.status == http.StatusTooManyRequests:
		return http.StatusTooManyRequests, "OpenAI is rate-limiting requests or the API project is out of quota."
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
