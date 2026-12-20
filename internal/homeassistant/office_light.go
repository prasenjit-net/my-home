package homeassistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

const officeDeskLight = "light.office_desk_light"

var officeLightOrigins = http.NewCrossOriginProtection()

func (h *Handler) ToggleOfficeDeskLight(w http.ResponseWriter, r *http.Request) {
	if err := officeLightOrigins.Check(r); err != nil {
		toggleError(w, http.StatusForbidden, "Open the Light Events page on the same server to control the light.")
		return
	}
	if h.client.setupError != "" {
		toggleError(w, http.StatusServiceUnavailable, h.client.setupError)
		return
	}

	err := h.client.CallService(r.Context(), "light", "toggle", map[string]any{"entity_id": officeDeskLight})
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	h.logger.Warn("home assistant light toggle failed", "error", err)
	var callErr *CallError
	errors.As(err, &callErr)
	switch {
	case callErr != nil && (callErr.Status == http.StatusUnauthorized || callErr.Status == http.StatusForbidden):
		toggleError(w, http.StatusBadGateway, "Home Assistant denied the toggle. Check that the token can control the office desk light.")
	case callErr != nil && callErr.Status != 0:
		toggleError(w, http.StatusBadGateway, "Home Assistant could not toggle the office desk light. Check that the entity is available.")
	case errors.Is(err, context.DeadlineExceeded):
		toggleError(w, http.StatusGatewayTimeout, "The toggle timed out. Check the light before trying again.")
	default:
		toggleError(w, http.StatusBadGateway, "Could not confirm the toggle. Check the light before trying again.")
	}
}

func toggleError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
