package api

import (
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/prasenjit-net/my-home/internal/config"
	"github.com/prasenjit-net/my-home/internal/version"
	"github.com/prasenjit-net/my-home/internal/voice"
)

func NewRouter(cfg config.Config, logger *slog.Logger, build version.Info) http.Handler {
	r := chi.NewRouter()
	voiceHandler := voice.New(os.Getenv("GEMINI_API_KEY"), logger)
	r.Get("/voice/status", voiceHandler.Status)
	r.Get("/voice/turn", voiceHandler.Turn)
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
				"routes":  []string{"/api/health", "/api/example", "/api/meta", "/api/voice/status", "/api/voice/turn"},
			})
		})
	})

	logger.Debug("api router initialized")
	return r
}
