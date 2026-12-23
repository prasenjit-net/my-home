package homeassistant

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	streamBuffer       = 1024
	maxStreamEntities  = 1000
	defaultHeartbeat   = 25 * time.Second
	streamRetryMillis  = 2000
	streamContentType  = "text/event-stream"
	streamEntitiesHelp = "entities must be a comma-separated list of entity IDs, such as light.kitchen,sensor.hall_temperature"
)

var entityIDPattern = regexp.MustCompile(`^[a-z0-9_]+\.[a-z0-9_]+$`)

// StreamOptions configure the browser stream.
type StreamOptions struct {
	// Build identifies the running build. A browser that sees it change
	// across a reconnect knows the server was redeployed.
	Build string
	// Heartbeat is how often an idle stream sends a comment, so proxies and
	// tablets do not drop the connection. Zero means 25 seconds.
	Heartbeat time.Duration
	// Done is closed when the server begins shutting down. An open stream
	// never goes idle, so without it a graceful shutdown waits it out.
	Done <-chan struct{}
}

// StreamHandler sends entity states to a browser as Server-Sent Events.
//
// The stream starts with a snapshot event holding the build, the connection
// status, and every requested entity. It then sends a state event for each
// change and a status event when the Home Assistant connection changes. After
// Home Assistant reconnects, it sends a fresh snapshot, because changes made
// while disconnected arrive only in the resync and never as state_changed
// events. A browser that receives a snapshot replaces everything it holds.
//
// A browser that falls too far behind is disconnected rather than slowing
// the shared connection. It reconnects and starts again from a snapshot.
type StreamHandler struct {
	client *Client
	logger *slog.Logger
	opts   StreamOptions
}

func NewStreamHandler(client *Client, logger *slog.Logger, opts StreamOptions) *StreamHandler {
	if opts.Heartbeat <= 0 {
		opts.Heartbeat = defaultHeartbeat
	}
	return &StreamHandler{client: client, logger: logger, opts: opts}
}

// Snapshot is the first event of a stream, and is sent again after Home
// Assistant resyncs.
type Snapshot struct {
	Build  string  `json:"build"`
	Status Status  `json:"status"`
	States []State `json:"states"`
}

// StateChange carries an entity's new state, or a nil State when the entity
// was removed.
type StateChange struct {
	EntityID string `json:"entity_id"`
	State    *State `json:"state"`
}

func (h *StreamHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	filter, err := parseEntityFilter(r.URL.Query().Get("entities"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	control := http.NewResponseController(w)
	// The server's write timeout would end the stream mid-way.
	if err := control.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		writeError(w, http.StatusInternalServerError, "streaming is not available")
		return
	}

	// Subscribe before reading states so no change falls between them.
	events, unsubscribe := h.client.Subscribe(streamBuffer)
	defer unsubscribe()

	header := w.Header()
	header.Set("Content-Type", streamContentType)
	header.Set("Cache-Control", "no-store")
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	s := &stream{w: w, control: control, filter: filter}
	if _, err := fmt.Fprintf(w, "retry: %d\n\n", streamRetryMillis); err != nil {
		return
	}
	status := h.client.Status()
	if err := s.snapshot(h.opts.Build, status, h.client.States()); err != nil {
		return
	}
	synced := status.Synced

	heartbeat := time.NewTicker(h.opts.Heartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-h.opts.Done:
			return
		case <-heartbeat.C:
			err = s.comment("ping")
		case event, ok := <-events:
			if !ok {
				h.logger.Debug("home stream fell behind; closing it so the browser resyncs")
				return
			}
			switch event.Type {
			case "status":
				if event.Status.Synced && !synced {
					err = s.snapshot(h.opts.Build, event.Status, h.client.States())
				} else {
					err = s.send("status", event.Status)
				}
				synced = event.Status.Synced
			case "state_changed":
				err = s.change(event)
			}
		}
		if err != nil {
			return
		}
	}
}

// entityFilter holds the entities a stream follows. A dashboard names the
// ones it shows, so a stream never carries every entity.
type entityFilter map[string]bool

func (f entityFilter) has(entityID string) bool { return f[entityID] }

func parseEntityFilter(raw string) (entityFilter, error) {
	filter := entityFilter{}
	for _, part := range strings.Split(raw, ",") {
		id := strings.TrimSpace(part)
		if id == "" {
			continue
		}
		if !entityIDPattern.MatchString(id) {
			return nil, errors.New(streamEntitiesHelp)
		}
		filter[id] = true
	}
	if len(filter) == 0 {
		return nil, errors.New(streamEntitiesHelp)
	}
	if len(filter) > maxStreamEntities {
		return nil, fmt.Errorf("a stream can follow at most %d entities", maxStreamEntities)
	}
	return filter, nil
}

type stream struct {
	w       http.ResponseWriter
	control *http.ResponseController
	filter  entityFilter
	// sent holds the last_updated of each entity the browser has, so an
	// event that was queued before a snapshot cannot move it backwards.
	sent map[string]time.Time
}

func (s *stream) snapshot(build string, status Status, all []State) error {
	states := make([]State, 0, len(all))
	s.sent = make(map[string]time.Time, len(all))
	for _, state := range all {
		if s.filter.has(state.EntityID) {
			states = append(states, state)
			s.sent[state.EntityID] = state.LastUpdated
		}
	}
	return s.send("snapshot", Snapshot{Build: build, Status: status, States: states})
}

func (s *stream) change(event Event) error {
	id := event.EntityID
	if !s.filter.has(id) {
		return nil
	}
	last, known := s.sent[id]
	if event.NewState == nil || event.NewState.State == "" {
		fired, _ := time.Parse(time.RFC3339Nano, event.TimeFired)
		if known && !fired.IsZero() && last.After(fired) {
			return nil
		}
		delete(s.sent, id)
		return s.send("state", StateChange{EntityID: id})
	}
	if known && event.NewState.LastUpdated.Before(last) {
		return nil
	}
	// The event is shared with other subscribers: copy before changing it.
	state := *event.NewState
	state.EntityID = id
	s.sent[id] = state.LastUpdated
	return s.send("state", StateChange{EntityID: id, State: &state})
}

func (s *stream) send(name string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	// JSON escapes newlines, so the payload fits on one data line.
	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", name, data); err != nil {
		return err
	}
	return s.control.Flush()
}

func (s *stream) comment(text string) error {
	if _, err := fmt.Fprintf(s.w, ": %s\n\n", text); err != nil {
		return err
	}
	return s.control.Flush()
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
