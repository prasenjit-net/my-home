package api

import (
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/prasenjit-net/my-home/internal/agent"
	"github.com/prasenjit-net/my-home/internal/auth"
	"github.com/prasenjit-net/my-home/internal/backup"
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
	// Auth signs people in. Every route but /api/auth/login and
	// /api/auth/me needs a session, and refuses all requests while Auth
	// is nil.
	Auth *auth.Service
	// Backups backs up and restores the database, for admins.
	Backups *backup.Manager
	// Stopping is closed when the server begins shutting down, which ends
	// long-lived streams so the shutdown does not wait for them.
	Stopping <-chan struct{}
	// Settings, when set, serves /api/settings to admins.
	Settings *SettingsOptions
	// AddOn is set when my-home runs as a Home Assistant add-on. Home
	// Assistant's backups of the add-on hold all its data, so there are no
	// backup or restore routes of its own: two ways to restore would
	// overwrite each other.
	AddOn bool
}

func NewRouter(cfg config.Config, logger *slog.Logger, build version.Info, deps Dependencies) http.Handler {
	if deps.Home == nil {
		deps.Home = homeassistant.NewClient("", "", logger)
	}
	r := chi.NewRouter()
	// No API response belongs in a shared cache such as Cloudflare's: a
	// handler that may be cached says so itself, as private.
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			next.ServeHTTP(w, r)
		})
	})
	// Refuse writes from other sites' pages on every route, sign-in included.
	r.Use(http.NewCrossOriginProtection().Handler)
	authHandler := auth.NewHandler(deps.Auth, logger)
	r.Route("/auth", authHandler.Mount)
	// Browsers fetch a web app manifest without cookies, and it holds only
	// what its query names, so it needs no session.
	r.Get("/dashboards/manifest", dashboardManifest)
	r.Group(func(r chi.Router) {
		r.Use(authHandler.RequireUser)
		r.Route("/users", authHandler.MountUsers)
		if deps.Settings != nil {
			r.Route("/settings", func(r chi.Router) {
				r.Use(authHandler.RequireAdmin)
				mountSettings(r, *deps.Settings, logger)
			})
		}
		if !deps.AddOn {
			r.Route("/admin", func(r chi.Router) {
				r.Use(authHandler.RequireAdmin)
				backup.NewHandler(deps.Backups, deps.Auth, logger).Mount(r)
			})
		}
		mountProtected(r, cfg, logger, build, deps)
	})
	logger.Debug("api router initialized")
	return r
}

func mountProtected(r chi.Router, cfg config.Config, logger *slog.Logger, build version.Info, deps Dependencies) {
	homeAssistant := homeassistant.NewHandler(deps.Home, logger)
	r.Get("/home-assistant/status", homeAssistant.Status)
	stream := homeassistant.NewStreamHandler(deps.Home, logger, homeassistant.StreamOptions{
		Build: build.Version + " " + build.Commit + " " + build.BuildDate, Done: deps.Stopping,
	})
	r.Get("/home/stream", stream.ServeHTTP)
	control := homeassistant.NewControlHandler(deps.Home, homeassistant.Allowlist{
		Actions: cfg.Dashboard.AllowedActions, Entities: cfg.Dashboard.AllowedEntities, Scripts: cfg.Dashboard.AllowedScripts,
		BlockedDeviceClasses: cfg.Dashboard.BlockedDeviceClasses,
	}, logger)
	// Refuse calls from other sites' pages: a device switch is worth forging.
	r.With(http.NewCrossOriginProtection().Handler).Post("/home/services/{domain}/{service}", control.CallService)
	media := homeassistant.NewMediaHandler(deps.Home, cfg.Dashboard.AllowedPictures, logger)
	r.Get("/home/entities/{entity_id}/picture", media.Picture)
	r.Get("/home/entities/{entity_id}/history", media.History)
	r.Get("/home/entities/{entity_id}/forecast", media.Forecast)
	r.Get("/home/activity", media.Activity)
	agentHandler := agent.New(agent.Options{
		Provider: cfg.Agent.Provider, Model: cfg.Agent.Model, MCPServers: os.Getenv("AGENT_MCP_SERVERS"),
		AppName: cfg.App.Name, Version: build.Version, Tasks: deps.Tasks, Logger: logger,
	})
	r.Route("/agent", agentHandler.Mount)
	voiceHandler := voice.New(os.Getenv("GEMINI_API_KEY"), agentHandler, logger)
	r.Get("/voice/status", voiceHandler.Status)
	r.Get("/voice/conversation", voiceHandler.Conversation)
	mountTasks(r, deps.Tasks, deps.Auth)
	r.Group(func(r chi.Router) {
		r.Use(middleware.Timeout(30 * time.Second))

		h := NewHandler(cfg, build)
		h.addOn = deps.AddOn
		r.Get("/health", h.Health)
		r.Get("/example", h.Example)
		r.Get("/meta", h.Meta)
		r.Get("/", func(w http.ResponseWriter, r *http.Request) {
			respondJSON(w, http.StatusOK, map[string]any{
				"service": cfg.App.Name,
				"message": "API ready",
				"routes":  []string{"/api/health", "/api/example", "/api/meta", "/api/voice/status", "/api/voice/conversation", "/api/home-assistant/status", "/api/home/stream", "/api/home/services/{domain}/{service}", "/api/dashboards/manifest", "/api/home/entities/{entity_id}/picture", "/api/home/entities/{entity_id}/history", "/api/home/entities/{entity_id}/forecast", "/api/home/activity", "/api/auth/me", "/api/auth/login", "/api/auth/sessions", "/api/users", "/api/settings", "/api/admin/backup", "/api/admin/restore", "/api/agent/status", "/api/agent/sessions", "/api/tasks", "/api/tasks/problems", "/api/runs/{id}"},
			})
		})
	})
}
