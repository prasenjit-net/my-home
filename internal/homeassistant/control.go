package homeassistant

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"slices"
	"strings"
)

const maxControlBody = 64 << 10

// Allowlist limits the services a dashboard may call and the entities it may
// act on. A pattern is an exact name, or a prefix ending in *: "light.*"
// matches a domain, and "*" alone matches everything.
type Allowlist struct {
	Actions  []string
	Entities []string
	// Scripts a dashboard may start and stop, whatever Actions and Entities
	// say. A script can do anything, so they are named one by one rather
	// than reached through a pattern for every entity.
	Scripts []string
	// BlockedDeviceClasses are device classes, such as garage and gate,
	// that a dashboard may never act on, even when Entities matches. They
	// guard entities whose names say nothing of what they open.
	BlockedDeviceClasses []string
}

// scriptServices start and stop the scripts named in entity_id.
var scriptServices = map[string]bool{"script.turn_on": true, "script.turn_off": true}

var errNotAllowed = errors.New("not allowed")

func (a Allowlist) Check(action string, entities []string) error {
	if scriptServices[action] && len(entities) > 0 && allMatch(a.Scripts, entities) {
		return nil
	}
	if !matchesAny(a.Actions, action) {
		return fmt.Errorf("%w: dashboards may not call %s", errNotAllowed, action)
	}
	for _, entity := range entities {
		if !matchesAny(a.Entities, entity) {
			return fmt.Errorf("%w: dashboards may not act on %s", errNotAllowed, entity)
		}
	}
	return nil
}

func allMatch(patterns, values []string) bool {
	for _, value := range values {
		if !matchesAny(patterns, value) {
			return false
		}
	}
	return true
}

func matchesAny(patterns []string, value string) bool {
	for _, pattern := range patterns {
		pattern = strings.TrimSpace(pattern)
		if prefix, ok := strings.CutSuffix(pattern, "*"); ok && strings.HasPrefix(value, prefix) {
			return true
		}
		if pattern == value {
			return true
		}
	}
	return false
}

// Targets other than entity_id would reach entities the allowlist never sees.
var unsupportedTargets = []string{"target", "area_id", "device_id", "floor_id", "label_id"}

// ControlHandler lets a dashboard call a Home Assistant service on named
// entities. The new state reaches the browser through the stream, not this
// response.
type ControlHandler struct {
	client *Client
	allow  Allowlist
	logger *slog.Logger
}

func NewControlHandler(client *Client, allow Allowlist, logger *slog.Logger) *ControlHandler {
	return &ControlHandler{client: client, allow: allow, logger: logger}
}

// checkDeviceClasses refuses entities whose device class is blocked. Until the
// state cache is synced, a class cannot be checked, so every call waits.
// After it, an entity the cache lacks does not exist in Home Assistant.
func (h *ControlHandler) checkDeviceClasses(entities []string) (int, string) {
	if len(h.allow.BlockedDeviceClasses) == 0 {
		return 0, ""
	}
	if !h.client.Synced() {
		return http.StatusServiceUnavailable, "Home Assistant is still syncing. Try again in a moment."
	}
	for _, entity := range entities {
		state, ok := h.client.State(entity)
		if !ok {
			continue
		}
		class, _ := state.Attributes["device_class"].(string)
		if class != "" && slices.Contains(h.allow.BlockedDeviceClasses, class) {
			return http.StatusForbidden, fmt.Sprintf("dashboards may not act on %s: its device class, %s, is in dashboard.blocked_device_classes", entity, class)
		}
	}
	return 0, ""
}

// CallService handles POST .../services/{domain}/{service}. The body is the
// service data as a JSON object and must name its targets in entity_id.
func (h *ControlHandler) CallService(w http.ResponseWriter, r *http.Request) {
	domain, service := r.PathValue("domain"), r.PathValue("service")
	if !serviceName.MatchString(domain) || !serviceName.MatchString(service) {
		writeError(w, http.StatusNotFound, "unknown service")
		return
	}
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "send the service data as application/json")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxControlBody))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "service data is too large")
		return
	}
	var data map[string]any
	if err := json.Unmarshal(body, &data); err != nil || data == nil {
		writeError(w, http.StatusBadRequest, "service data must be a JSON object")
		return
	}
	for _, key := range unsupportedTargets {
		if _, ok := data[key]; ok {
			writeError(w, http.StatusBadRequest, "name the entities to act on in entity_id; "+key+" is not supported")
			return
		}
	}
	entities, err := entityIDs(data["entity_id"])
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	data["entity_id"] = entities
	action := domain + "." + service
	if err := h.allow.Check(action, entities); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if !h.client.Configured() {
		writeError(w, http.StatusServiceUnavailable, h.client.Status().Error)
		return
	}
	if status, message := h.checkDeviceClasses(entities); status != 0 {
		h.logger.Warn("dashboard service call refused", "service", action, "entities", entities, "reason", message)
		writeError(w, status, message)
		return
	}

	err = h.client.CallService(r.Context(), domain, service, data)
	var callErr *CallError
	switch {
	case err == nil:
		h.logger.Info("dashboard called service", "service", action, "entities", entities)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, `{"ok":true}`+"\n")
	case errors.As(err, &callErr) && !callErr.Definite:
		h.logger.Warn("dashboard service call outcome unknown", "service", action, "error", err)
		writeError(w, http.StatusGatewayTimeout, "Home Assistant did not answer. The change may still happen.")
	case errors.As(err, &callErr) && callErr.Status != 0:
		h.logger.Warn("home assistant refused dashboard service call", "service", action, "status", callErr.Status)
		writeError(w, http.StatusBadGateway, fmt.Sprintf("Home Assistant refused %s (HTTP %d).", action, callErr.Status))
	default:
		h.logger.Warn("dashboard service call failed", "service", action, "error", err)
		writeError(w, http.StatusBadGateway, "Could not reach Home Assistant.")
	}
}

// entityIDs accepts one ID, a comma-separated list, or an array of IDs.
func entityIDs(value any) ([]string, error) {
	var raw []string
	switch value := value.(type) {
	case string:
		raw = strings.Split(value, ",")
	case []any:
		for _, item := range value {
			id, ok := item.(string)
			if !ok {
				return nil, errors.New("entity_id must be a string or a list of strings")
			}
			raw = append(raw, id)
		}
	case nil:
		return nil, errors.New("name the entities to act on in entity_id")
	default:
		return nil, errors.New("entity_id must be a string or a list of strings")
	}
	ids := make([]string, 0, len(raw))
	for _, id := range raw {
		id = strings.TrimSpace(id)
		if !entityIDPattern.MatchString(id) {
			return nil, fmt.Errorf("%q is not an entity ID", id)
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, errors.New("name the entities to act on in entity_id")
	}
	return ids, nil
}
