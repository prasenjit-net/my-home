package homeassistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	defaultActivity     = 12 * time.Hour
	maxActivity         = 48 * time.Hour
	maxActivityEntities = 40
	maxActivityChanges  = 100
)

// Change is a moment something happened to an entity: a motion sensor
// turning on, a camera's detection, a lock changing.
type Change struct {
	EntityID string    `json:"entity_id"`
	State    string    `json:"state"`
	At       time.Time `json:"at"`
	// EventType is what an event entity reported, such as person or ring.
	EventType string `json:"event_type,omitempty"`
}

// Activity returns what happened to the entities between start and end,
// newest first: each event of an event entity, each time a binary sensor
// turned on, and each change of anything else. Unavailable and unknown
// states, and the states already in effect at start, are left out.
func (c *Client) Activity(ctx context.Context, entityIDs []string, start, end time.Time) ([]Change, error) {
	if c.setupError != "" {
		return nil, errors.New(c.setupError)
	}
	for _, id := range entityIDs {
		if !entityIDPattern.MatchString(id) {
			return nil, fmt.Errorf("%q is not an entity ID", id)
		}
	}
	target := c.restBase.JoinPath("history", "period", start.UTC().Format(time.RFC3339))
	// Attributes are kept: an event entity's event_type is one.
	target.RawQuery = url.Values{"filter_entity_id": {strings.Join(entityIDs, ",")}, "end_time": {end.UTC().Format(time.RFC3339)}}.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.accessToken)
	response, err := c.http.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("home assistant returned HTTP %d for history", response.StatusCode)
	}
	var series [][]struct {
		EntityID    string         `json:"entity_id"`
		State       string         `json:"state"`
		LastChanged time.Time      `json:"last_changed"`
		Attributes  map[string]any `json:"attributes"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxHistoryBytes)).Decode(&series); err != nil {
		return nil, fmt.Errorf("decode Home Assistant history: %w", err)
	}
	// Home Assistant dates the state in effect at the start to the start,
	// to the second.
	from := start.Truncate(time.Second)
	var changes []Change
	for _, states := range series {
		for _, state := range states {
			domain, _, _ := strings.Cut(state.EntityID, ".")
			change := Change{EntityID: state.EntityID, State: state.State, At: state.LastChanged}
			if domain == "event" {
				// An event entity's state is when the event happened.
				if at, err := time.Parse(time.RFC3339Nano, state.State); err == nil {
					change.At = at
				}
				change.EventType, _ = state.Attributes["event_type"].(string)
			}
			switch {
			case state.State == "unavailable" || state.State == "unknown" || !change.At.After(from):
				continue
			case domain == "binary_sensor" && state.State != "on":
				continue
			}
			changes = append(changes, change)
		}
	}
	slices.SortStableFunc(changes, func(a, b Change) int { return b.At.Compare(a.At) })
	return changes[:min(len(changes), maxActivityChanges)], nil
}

// Activity handles GET .../activity?entities=a,b&hours=12 with what happened
// to those entities, newest first, as {"changes": [...]}: for a timeline of
// detections, doorbell rings, and doors.
func (h *MediaHandler) Activity(w http.ResponseWriter, r *http.Request) {
	var ids []string
	for id := range strings.SplitSeq(r.URL.Query().Get("entities"), ",") {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || len(ids) > maxActivityEntities {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("name from 1 to %d entities in entities", maxActivityEntities))
		return
	}
	for _, id := range ids {
		if !entityIDPattern.MatchString(id) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("%q is not an entity ID", id))
			return
		}
	}
	period := defaultActivity
	if raw := r.URL.Query().Get("hours"); raw != "" {
		hours, err := strconv.Atoi(raw)
		if err != nil || hours < 1 || time.Duration(hours)*time.Hour > maxActivity {
			writeError(w, http.StatusBadRequest, "hours must be a whole number from 1 to 48")
			return
		}
		period = time.Duration(hours) * time.Hour
	}
	end := h.now()
	ctx, cancel := context.WithTimeout(r.Context(), historyTimeout)
	defer cancel()
	changes, err := h.client.Activity(ctx, ids, end.Add(-period), end)
	if err != nil {
		h.logger.Debug("activity failed", "error", err)
		writeError(w, http.StatusBadGateway, "Could not get the activity from Home Assistant.")
		return
	}
	if changes == nil {
		changes = []Change{}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=30")
	_ = json.NewEncoder(w).Encode(map[string]any{"changes": changes})
}
