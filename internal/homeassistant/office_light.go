package homeassistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

const officeDeskLight = "light.office_desk_light"

var officeLightOrigins = http.NewCrossOriginProtection()

func (h *Handler) ToggleOfficeDeskLight(w http.ResponseWriter, r *http.Request) {
	if err := officeLightOrigins.Check(r); err != nil {
		toggleError(w, http.StatusForbidden, "Open the Light Events page on the same server to control the light.")
		return
	}
	if h.setupError != "" {
		toggleError(w, http.StatusServiceUnavailable, h.setupError)
		return
	}

	// The validated WebSocket URL ends in /api/websocket. Use the same API base for the REST action.
	endpoint := h.endpoint.JoinPath("..", "services", "light", "toggle")
	if endpoint.Scheme == "wss" {
		endpoint.Scheme = "https"
	} else {
		endpoint.Scheme = "http"
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	body := strings.NewReader(`{"entity_id":"` + officeDeskLight + `"}`)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), body)
	if err != nil {
		h.logger.Warn("could not prepare home assistant light toggle", "error", err)
		toggleError(w, http.StatusBadGateway, "Could not prepare the Home Assistant toggle.")
		return
	}
	request.Header.Set("Authorization", "Bearer "+h.accessToken)
	request.Header.Set("Content-Type", "application/json")

	response, err := h.client.Do(request)
	if err != nil {
		h.logger.Warn("home assistant light toggle failed", "error", err)
		if errors.Is(err, context.DeadlineExceeded) {
			toggleError(w, http.StatusGatewayTimeout, "The toggle timed out. Check the light before trying again.")
			return
		}
		toggleError(w, http.StatusBadGateway, "Could not confirm the toggle. Check the light before trying again.")
		return
	}
	defer response.Body.Close()
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	h.logger.Warn("home assistant rejected light toggle", "status", response.StatusCode)
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		toggleError(w, http.StatusBadGateway, "Home Assistant denied the toggle. Check that the token can control the office desk light.")
		return
	}
	toggleError(w, http.StatusBadGateway, "Home Assistant could not toggle the office desk light. Check that the entity is available.")
}

func toggleError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
