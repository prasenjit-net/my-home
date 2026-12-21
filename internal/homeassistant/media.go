package homeassistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

const (
	pictureTimeout   = 10 * time.Second
	maxPictureBytes  = 16 << 20
	historyTimeout   = 15 * time.Second
	maxHistoryBytes  = 32 << 20
	maxHistoryPoints = 240
	defaultHistory   = 24 * time.Hour
	maxHistory       = 7 * 24 * time.Hour
)

var errNoPicture = errors.New("the entity has no picture Home Assistant serves")

// root is Home Assistant's base URL, for paths such as entity_picture that
// are relative to it rather than to /api.
func (c *Client) root() url.URL {
	root := *c.restBase
	// The REST base ends in an api segment: "api" when the configured URL has
	// no path, "/prefix/api" when it does.
	trimmed := strings.TrimSuffix(root.Path, "/")
	if trimmed == "api" {
		trimmed = ""
	}
	root.Path = strings.TrimSuffix(trimmed, "/api")
	root.RawPath = ""
	return root
}

// Picture fetches an entity's entity_picture, such as a camera snapshot or
// album art, from Home Assistant. Those paths need Home Assistant's
// authentication, so a browser cannot load them itself. The caller closes
// the response body.
func (c *Client) Picture(ctx context.Context, entityID string) (*http.Response, error) {
	if c.setupError != "" {
		return nil, errors.New(c.setupError)
	}
	state, ok := c.State(entityID)
	if !ok {
		return nil, errNoPicture
	}
	picture, _ := state.Attributes["entity_picture"].(string)
	ref, err := url.Parse(picture)
	if picture == "" || err != nil || ref.Scheme != "" || ref.Host != "" || !strings.HasPrefix(path.Clean(ref.Path), "/api/") {
		return nil, errNoPicture
	}
	root := c.root()
	target := root.JoinPath(path.Clean(ref.Path))
	target.RawQuery = ref.RawQuery
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.accessToken)
	response, err := c.http.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("home assistant returned HTTP %d for the picture", response.StatusCode)
	}
	return response, nil
}

// Point is a numeric state at a moment.
type Point struct {
	At    time.Time
	Value float64
}

// History returns an entity's numeric states between start and end, oldest
// first, including the state already in effect at start. States that are not
// numbers, such as unavailable, are left out.
func (c *Client) History(ctx context.Context, entityID string, start, end time.Time) ([]Point, error) {
	if c.setupError != "" {
		return nil, errors.New(c.setupError)
	}
	if !entityIDPattern.MatchString(entityID) {
		return nil, fmt.Errorf("%q is not an entity ID", entityID)
	}
	target := c.restBase.JoinPath("history", "period", start.UTC().Format(time.RFC3339))
	query := url.Values{"filter_entity_id": {entityID}, "end_time": {end.UTC().Format(time.RFC3339)}}
	// Flags without values, as Home Assistant expects them.
	target.RawQuery = query.Encode() + "&minimal_response&no_attributes"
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
		State       string    `json:"state"`
		LastChanged time.Time `json:"last_changed"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxHistoryBytes)).Decode(&series); err != nil {
		return nil, fmt.Errorf("decode Home Assistant history: %w", err)
	}
	var points []Point
	for _, states := range series {
		for _, state := range states {
			value, err := strconv.ParseFloat(strings.TrimSpace(state.State), 64)
			if err != nil {
				continue
			}
			at := state.LastChanged
			if at.Before(start) {
				at = start
			}
			points = append(points, Point{At: at, Value: value})
		}
	}
	return points, nil
}

// downsample averages points into at most n equal stretches of time, so a
// sensor that reports every second still draws a small line.
func downsample(points []Point, start, end time.Time, n int) []Point {
	if len(points) <= n || !end.After(start) {
		return points
	}
	width := end.Sub(start) / time.Duration(n)
	var out []Point
	var sum float64
	var count int
	bucket := -1
	flush := func() {
		if count > 0 {
			out = append(out, Point{At: start.Add(width*time.Duration(bucket) + width/2), Value: sum / float64(count)})
		}
	}
	for _, point := range points {
		index := min(int(point.At.Sub(start)/width), n-1)
		if index != bucket {
			flush()
			bucket, sum, count = index, 0, 0
		}
		sum += point.Value
		count++
	}
	flush()
	return out
}

// MediaHandler serves what dashboards show besides states: entity pictures,
// such as camera snapshots, history for trend lines, and weather forecasts.
type MediaHandler struct {
	client    *Client
	pictures  []string
	logger    *slog.Logger
	now       func() time.Time
	forecasts forecastCache
}

// NewMediaHandler serves pictures only of entities matching one of
// pictures, patterns like those of Allowlist.
func NewMediaHandler(client *Client, pictures []string, logger *slog.Logger) *MediaHandler {
	return &MediaHandler{client: client, pictures: pictures, logger: logger, now: time.Now}
}

// Picture handles GET .../entities/{entity_id}/picture.
func (h *MediaHandler) Picture(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("entity_id")
	if !entityIDPattern.MatchString(id) {
		writeError(w, http.StatusNotFound, "unknown entity")
		return
	}
	if !matchesAny(h.pictures, id) {
		writeError(w, http.StatusForbidden, "dashboards may not show pictures of "+id)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), pictureTimeout)
	defer cancel()
	response, err := h.client.Picture(ctx, id)
	if errors.Is(err, errNoPicture) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		h.logger.Debug("entity picture failed", "entity", id, "error", err)
		writeError(w, http.StatusBadGateway, "Could not get the picture from Home Assistant.")
		return
	}
	defer response.Body.Close()
	contentType := response.Header.Get("Content-Type")
	if mediaType, _, err := mime.ParseMediaType(contentType); err != nil || !strings.HasPrefix(mediaType, "image/") {
		writeError(w, http.StatusBadGateway, "Home Assistant did not send an image.")
		return
	}
	w.Header().Set("Content-Type", contentType)
	// Snapshots change from one request to the next, and pictures of a home
	// belong in no shared cache.
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(w, io.LimitReader(response.Body, maxPictureBytes))
}

// History handles GET .../entities/{entity_id}/history?hours=24 with the
// entity's numeric values, averaged into at most 240 points, as
// {"points": [[unix milliseconds, value], ...]}.
func (h *MediaHandler) History(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("entity_id")
	if !entityIDPattern.MatchString(id) {
		writeError(w, http.StatusNotFound, "unknown entity")
		return
	}
	period := defaultHistory
	if raw := r.URL.Query().Get("hours"); raw != "" {
		hours, err := strconv.Atoi(raw)
		if err != nil || hours < 1 || time.Duration(hours)*time.Hour > maxHistory {
			writeError(w, http.StatusBadRequest, "hours must be a whole number from 1 to 168")
			return
		}
		period = time.Duration(hours) * time.Hour
	}
	end := h.now()
	start := end.Add(-period)
	ctx, cancel := context.WithTimeout(r.Context(), historyTimeout)
	defer cancel()
	points, err := h.client.History(ctx, id, start, end)
	if err != nil {
		h.logger.Debug("entity history failed", "entity", id, "error", err)
		writeError(w, http.StatusBadGateway, "Could not get the history from Home Assistant.")
		return
	}
	points = downsample(points, start, end, maxHistoryPoints)
	pairs := make([][2]float64, len(points))
	for i, point := range points {
		pairs[i] = [2]float64{float64(point.At.UnixMilli()), point.Value}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=60")
	_ = json.NewEncoder(w).Encode(map[string]any{"points": pairs})
}
