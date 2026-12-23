package homeassistant

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

const (
	pictureTimeout  = 10 * time.Second
	maxPictureBytes = 16 << 20
	// The activity feed reads Home Assistant's history.
	historyTimeout  = 15 * time.Second
	maxHistoryBytes = 32 << 20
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

// Picture fetches an entity's entity_picture, such as a camera snapshot,
// from Home Assistant. Those paths need Home Assistant's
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

// MediaHandler serves what dashboards show besides states: entity pictures,
// such as camera snapshots, weather forecasts, and recent activity.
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
