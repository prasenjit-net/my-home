package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/prasenjit-net/my-home/internal/agent"
	"github.com/prasenjit-net/my-home/internal/setup"
)

const maxSettingsBody = 64 << 10

// SettingsOptions lets admins read and change my-home's saved settings.
type SettingsOptions struct {
	// Target is where config.yaml and .env are.
	Target setup.Target
	// AddOn hides and protects what a Home Assistant add-on fixes: Home
	// Assistant's address and token, and the listen address and port.
	AddOn bool
	// Restart restarts the app so a saved change takes effect. Nil means
	// the process cannot restart itself, and the page says to restart it.
	Restart func()
}

type settingsHandler struct {
	opts   SettingsOptions
	logger *slog.Logger
	mu     sync.Mutex
}

// mountSettings serves /api/settings. Mount it behind RequireAdmin: it
// changes what the whole server does and which keys it holds.
func mountSettings(r chi.Router, opts SettingsOptions, logger *slog.Logger) {
	h := &settingsHandler{opts: opts, logger: logger}
	r.Get("/", h.get)
	r.Put("/", h.put)
}

type settingsResponse struct {
	AddOn      bool                 `json:"addon"`
	CanRestart bool                 `json:"can_restart"`
	Values     setup.Values         `json:"values"`
	Secrets    setup.Secrets        `json:"secrets"`
	Providers  []agent.ProviderInfo `json:"providers"`
}

func (h *settingsHandler) get(w http.ResponseWriter, _ *http.Request) {
	values, secrets, err := setup.Current(h.opts.Target)
	if err != nil {
		h.logger.Error("read settings", "error", err)
		respondError(w, http.StatusInternalServerError, "Could not read the settings.")
		return
	}
	respondJSON(w, http.StatusOK, settingsResponse{
		AddOn: h.opts.AddOn, CanRestart: h.opts.Restart != nil,
		Values: values, Secrets: secrets, Providers: agent.Providers(),
	})
}

func (h *settingsHandler) put(w http.ResponseWriter, r *http.Request) {
	var update setup.Update
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSettingsBody)).Decode(&update); err != nil {
		respondError(w, http.StatusBadRequest, "The settings could not be read.")
		return
	}
	h.mu.Lock()
	fields, err := setup.Save(h.opts.Target, update, h.opts.AddOn)
	h.mu.Unlock()
	switch {
	case err != nil:
		h.logger.Error("save settings", "error", err)
		respondError(w, http.StatusInternalServerError, "Could not save the settings.")
		return
	case len(fields) > 0:
		respondJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "Some settings need another look.", "fields": fields})
		return
	}
	h.logger.Info("settings saved", "restart", h.opts.Restart != nil)
	respondJSON(w, http.StatusOK, map[string]any{"ok": true, "restarting": h.opts.Restart != nil})
	if h.opts.Restart != nil {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		// After the response, so the page hears that it saved.
		go func() {
			time.Sleep(300 * time.Millisecond)
			h.opts.Restart()
		}()
	}
}
