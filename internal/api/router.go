package api

import (
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/prasenjit-net/my-home/internal/agent"
	"github.com/prasenjit-net/my-home/internal/config"
	"github.com/prasenjit-net/my-home/internal/homeassistant"
	"github.com/prasenjit-net/my-home/internal/tasks"
	"github.com/prasenjit-net/my-home/internal/version"
	"github.com/prasenjit-net/my-home/internal/voice"
)

// Dependencies are long-lived components built once by server.App.
type Dependencies struct {
	Home  *homeassistant.Client
	Tasks *tasks.Service
}

func NewRouter(cfg config.Config, logger *slog.Logger, build version.Info, deps Dependencies) http.Handler {
	if deps.Home == nil {
		deps.Home = homeassistant.NewClient("", "", logger)
	}
	r := chi.NewRouter()
	homeAssistant := homeassistant.NewHandler(deps.Home, logger)
	r.Get("/home-assistant/status", homeAssistant.Status)
	r.Get("/home-assistant/light-events", homeAssistant.Stream)
	r.Post("/home-assistant/office-desk-light/toggle", homeAssistant.ToggleOfficeDeskLight)
	agentHandler := agent.New(os.Getenv("OPENAI_API_KEY"), os.Getenv("OPENAI_MODEL"), os.Getenv("AGENT_MCP_SERVERS"), cfg.App.Name, build.Version, deps.Tasks, logger)
	r.Route("/agent", agentHandler.Mount)
	voiceHandler := voice.New(os.Getenv("GEMINI_API_KEY"), agentHandler, logger)
	r.Get("/voice/status", voiceHandler.Status)
	r.Get("/voice/conversation", voiceHandler.Conversation)
	mountTasks(r, deps.Tasks)
	r.Group(func(r chi.Router) {
		r.Use(middleware.Timeout(30 * time.Second))

		h := NewHandler(cfg, build)
		r.Get("/health", h.Health)
		r.Get("/example", h.Example)
		r.Get("/meta", h.Meta)
		r.Get("/", func(w http.ResponseWriter, r *http.Request) {
			respondJSON(w, http.StatusOK, map[string]any{
				"service": cfg.App.Name,
				"message": "API ready",
				"routes":  []string{"/api/health", "/api/example", "/api/meta", "/api/voice/status", "/api/voice/conversation", "/api/home-assistant/status", "/api/home-assistant/light-events", "/api/home-assistant/office-desk-light/toggle", "/api/agent/status", "/api/agent/sessions", "/api/tasks", "/api/tasks/problems", "/api/runs/{id}"},
			})
		})
	})

	logger.Debug("api router initialized")
	return r
}
