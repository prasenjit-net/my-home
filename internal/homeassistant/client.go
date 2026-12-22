package homeassistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const (
	subscriptionID   = 1
	getStatesID      = 2
	getConfigID      = 3
	currentUserID    = 4
	maxBufferedEvent = 4096
	pingInterval     = 30 * time.Second
	serviceTimeout   = 8 * time.Second
	maxBackoff       = 30 * time.Second
)

var (
	errAuthRejected         = errors.New("home assistant authentication rejected")
	errSubscriptionRejected = errors.New("home assistant state_changed subscription rejected")
	errStatesRejected       = errors.New("home assistant get_states request rejected")
	serviceName             = regexp.MustCompile(`^[a-z0-9_]+$`)
)

// State is one entity as Home Assistant reports it.
type State struct {
	EntityID    string         `json:"entity_id"`
	State       string         `json:"state"`
	Attributes  map[string]any `json:"attributes"`
	LastChanged time.Time      `json:"last_changed"`
	LastUpdated time.Time      `json:"last_updated"`
}

// Status describes the shared connection. Synced is true only after the state
// snapshot that followed the latest subscription has been applied.
type Status struct {
	Configured  bool       `json:"configured"`
	Connected   bool       `json:"connected"`
	Synced      bool       `json:"synced"`
	Error       string     `json:"error,omitempty"`
	ConnectedAt *time.Time `json:"connected_at,omitempty"`
	Entities    int        `json:"entities"`
	// TokenUser names the Home Assistant user HOME_ASSISTANT_TOKEN belongs
	// to, and TokenIsAdmin whether that user is an administrator, once
	// Home Assistant has said. A token for a non-admin user cannot change
	// Home Assistant's own configuration if it leaks.
	TokenUser    string `json:"token_user,omitempty"`
	TokenIsAdmin *bool  `json:"token_is_admin,omitempty"`
}

// Event is delivered to subscribers: either a state change, or a change in the
// connection status.
type Event struct {
	Type      string // "state_changed" or "status"
	EntityID  string
	OldState  *State
	NewState  *State
	TimeFired string
	ContextID string
	Status    Status
}

// CallError reports a failed service call. Definite errors mean Home
// Assistant did not apply the call: it was never sent, or it was refused.
// Other failures may or may not have taken effect.
type CallError struct {
	Definite bool
	Status   int
	Err      error
}

func (e *CallError) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("home assistant returned HTTP %d", e.Status)
	}
	return e.Err.Error()
}

func (e *CallError) Unwrap() error { return e.Err }

// Client owns the single upstream connection, the state cache, and service
// calls. It has no HTTP handler dependencies.
type Client struct {
	endpoint *url.URL
	restBase *url.URL
	// supervisor is set when the token is the add-on's Supervisor token,
	// which is not a user's long-lived token.
	supervisor  bool
	accessToken string
	setupError  string
	logger      *slog.Logger
	http        *http.Client

	mu          sync.RWMutex
	states      map[string]State
	connected   bool
	synced      bool
	connectedAt *time.Time
	lastErr     error
	tempUnit    string
	tokenUser   string
	tokenAdmin  *bool
	subscribers map[uint64]chan Event
	nextSub     uint64
}

func NewClient(baseURL, accessToken string, logger *slog.Logger) *Client {
	c := &Client{
		accessToken: strings.TrimSpace(accessToken),
		logger:      logger,
		http: &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		states:      make(map[string]State),
		subscribers: make(map[uint64]chan Event),
	}
	switch {
	case strings.TrimSpace(baseURL) == "" || c.accessToken == "":
		c.setupError = "Set HOME_ASSISTANT_URL and HOME_ASSISTANT_TOKEN in the server’s .env file, then restart it."
	default:
		endpoint, err := websocketEndpoint(baseURL)
		if err != nil {
			c.setupError = err.Error()
			break
		}
		c.endpoint = endpoint
		rest := *endpoint
		rest.Path = strings.TrimSuffix(rest.Path, "/websocket")
		if rest.Scheme == "wss" {
			rest.Scheme = "https"
		} else {
			rest.Scheme = "http"
		}
		c.restBase = &rest
	}
	return c
}

// UseSupervisor tells the client its token is a Home Assistant add-on's
// Supervisor token: messages then do not ask for HOME_ASSISTANT_TOKEN, and
// the warning about an administrator's token is skipped, because the
// Supervisor's user is not one a person could swap for a non-admin.
func (c *Client) UseSupervisor() {
	c.mu.Lock()
	c.supervisor = true
	c.mu.Unlock()
}

func (c *Client) Configured() bool { return c.setupError == "" }

func (c *Client) Status() Status {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.statusLocked()
}

func (c *Client) statusLocked() Status {
	status := Status{
		Configured: c.setupError == "", Connected: c.connected, Synced: c.synced,
		ConnectedAt: c.connectedAt, Entities: len(c.states), Error: c.setupError,
		TokenUser: c.tokenUser, TokenIsAdmin: c.tokenAdmin,
	}
	if status.Error == "" && !c.connected && c.lastErr != nil {
		status.Error = describe(c.lastErr)
		if c.supervisor && errors.Is(c.lastErr, errAuthRejected) {
			status.Error = "The Supervisor rejected the add-on's token. Restart the add-on."
		}
	}
	return status
}

func describe(err error) string {
	switch {
	case errors.Is(err, errAuthRejected):
		return "Home Assistant rejected the token. Check HOME_ASSISTANT_TOKEN."
	case errors.Is(err, errSubscriptionRejected), errors.Is(err, errStatesRejected):
		return "Home Assistant refused the subscription. Check that the token can read state changes."
	default:
		return "Could not connect to Home Assistant. Check its URL and that the server can reach it."
	}
}

// Synced reports whether cached values can be vouched for.
func (c *Client) Synced() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.synced
}

// TemperatureUnit is the unit Home Assistant uses for climate temperatures,
// such as °C, or empty before the configuration has been read.
func (c *Client) TemperatureUnit() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.tempUnit
}

// State returns a copy of a cached entity.
func (c *Client) State(entityID string) (State, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	state, ok := c.states[entityID]
	if ok {
		state.Attributes = maps.Clone(state.Attributes)
	}
	return state, ok
}

// States returns copies of every cached entity, sorted by entity ID.
func (c *Client) States() []State {
	c.mu.RLock()
	states := make([]State, 0, len(c.states))
	for _, state := range c.states {
		state.Attributes = maps.Clone(state.Attributes)
		states = append(states, state)
	}
	c.mu.RUnlock()
	slices.SortFunc(states, func(a, b State) int { return strings.Compare(a.EntityID, b.EntityID) })
	return states
}

// Subscribe registers for events. A subscriber that falls more than buffer
// events behind has its channel closed rather than slowing the connection.
func (c *Client) Subscribe(buffer int) (<-chan Event, func()) {
	if buffer < 1 {
		buffer = 1
	}
	ch := make(chan Event, buffer)
	c.mu.Lock()
	id := c.nextSub
	c.nextSub++
	c.subscribers[id] = ch
	c.mu.Unlock()
	return ch, func() {
		c.mu.Lock()
		if existing, ok := c.subscribers[id]; ok {
			delete(c.subscribers, id)
			close(existing)
		}
		c.mu.Unlock()
	}
}

// The caller holds c.mu for writing.
func (c *Client) broadcastLocked(event Event) {
	for id, ch := range c.subscribers {
		select {
		case ch <- event:
		default:
			delete(c.subscribers, id)
			close(ch)
		}
	}
}

func (c *Client) setStatus(update func()) {
	c.mu.Lock()
	update()
	c.broadcastLocked(Event{Type: "status", Status: c.statusLocked()})
	c.mu.Unlock()
}

// Run maintains the connection until ctx ends, reconnecting with backoff.
func (c *Client) Run(ctx context.Context) {
	if c.setupError != "" {
		return
	}
	backoff := time.Second
	for {
		started := time.Now()
		err := c.session(ctx)
		c.setStatus(func() {
			c.connected, c.synced, c.connectedAt = false, false, nil
			if ctx.Err() == nil {
				c.lastErr = err
			}
		})
		if ctx.Err() != nil {
			return
		}
		c.logger.Warn("home assistant connection ended", "error", err, "retry_in", backoff.String())
		if time.Since(started) > maxBackoff {
			backoff = time.Second
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

type wsMessage struct {
	ID      int             `json:"id"`
	Type    string          `json:"type"`
	Success bool            `json:"success"`
	Result  json.RawMessage `json:"result"`
	Event   *wsEvent        `json:"event"`
}

type wsEvent struct {
	EventType string `json:"event_type"`
	TimeFired string `json:"time_fired"`
	Context   struct {
		ID string `json:"id"`
	} `json:"context"`
	Data struct {
		EntityID string `json:"entity_id"`
		OldState *State `json:"old_state"`
		NewState *State `json:"new_state"`
	} `json:"data"`
}

func (c *Client) session(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	dialCtx, dialCancel := context.WithTimeout(ctx, 10*time.Second)
	conn, _, err := websocket.Dial(dialCtx, c.endpoint.String(), &websocket.DialOptions{HTTPClient: c.http})
	if err != nil {
		dialCancel()
		return fmt.Errorf("connect to home assistant: %w", err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(32 << 20)
	err = authenticate(dialCtx, conn, c.accessToken)
	if err == nil {
		// Subscribe before reading states so no change falls between them.
		err = wsjson.Write(dialCtx, conn, map[string]any{"id": subscriptionID, "type": "subscribe_events", "event_type": "state_changed"})
	}
	if err == nil {
		err = wsjson.Write(dialCtx, conn, map[string]any{"id": getStatesID, "type": "get_states"})
	}
	if err == nil {
		err = wsjson.Write(dialCtx, conn, map[string]any{"id": getConfigID, "type": "get_config"})
	}
	if err == nil {
		err = wsjson.Write(dialCtx, conn, map[string]any{"id": currentUserID, "type": "auth/current_user"})
	}
	dialCancel()
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	c.setStatus(func() { c.connected, c.synced, c.connectedAt, c.lastErr = true, false, &now, nil })

	go func() {
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pingCtx, pingCancel := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Ping(pingCtx)
				pingCancel()
				if err != nil {
					c.logger.Warn("home assistant ping failed", "error", err)
					_ = conn.CloseNow()
					return
				}
			}
		}
	}()

	subscribed, synced := false, false
	var buffered []wsEvent
	for {
		var message wsMessage
		if err := wsjson.Read(ctx, conn, &message); err != nil {
			return err
		}
		switch {
		case message.Type == "result" && message.ID == subscriptionID:
			if !message.Success {
				return errSubscriptionRejected
			}
			subscribed = true
		case message.Type == "result" && message.ID == getStatesID:
			if !message.Success || !subscribed {
				return errStatesRejected
			}
			var states []State
			if err := json.Unmarshal(message.Result, &states); err != nil {
				return fmt.Errorf("decode home assistant states: %w", err)
			}
			c.applySnapshot(states, buffered)
			buffered, synced = nil, true
		case message.Type == "result" && message.ID == getConfigID:
			var config struct {
				UnitSystem struct {
					Temperature string `json:"temperature"`
				} `json:"unit_system"`
			}
			if message.Success && json.Unmarshal(message.Result, &config) == nil {
				c.mu.Lock()
				c.tempUnit = config.UnitSystem.Temperature
				c.mu.Unlock()
			}
		case message.Type == "result" && message.ID == currentUserID:
			c.noteTokenUser(message)
		case message.Type == "event" && message.ID == subscriptionID && message.Event != nil &&
			message.Event.EventType == "state_changed" && message.Event.Data.EntityID != "":
			if !synced {
				if len(buffered) >= maxBufferedEvent {
					return errors.New("home assistant sent too many events before the state snapshot")
				}
				buffered = append(buffered, *message.Event)
				continue
			}
			c.applyEvent(*message.Event)
		}
	}
}

// noteTokenUser records whose token my-home holds, and warns when it is an
// administrator's: a leaked admin token could change Home Assistant itself,
// not only the devices it controls.
func (c *Client) noteTokenUser(message wsMessage) {
	var user struct {
		Name    string `json:"name"`
		IsAdmin bool   `json:"is_admin"`
		IsOwner bool   `json:"is_owner"`
	}
	if !message.Success || json.Unmarshal(message.Result, &user) != nil {
		return
	}
	admin := user.IsAdmin || user.IsOwner
	c.mu.Lock()
	warn := c.tokenAdmin == nil || *c.tokenAdmin != admin
	c.tokenUser, c.tokenAdmin = user.Name, &admin
	quiet := c.supervisor
	c.mu.Unlock()
	if admin && warn && !quiet {
		c.logger.Warn("HOME_ASSISTANT_TOKEN belongs to a Home Assistant administrator; create a non-admin user for my-home and use its token instead",
			"user", user.Name)
	}
}

func (c *Client) applySnapshot(states []State, buffered []wsEvent) {
	c.mu.Lock()
	c.states = make(map[string]State, len(states))
	for _, state := range states {
		if state.EntityID != "" {
			c.states[state.EntityID] = state
		}
	}
	// Events that raced the snapshot only replace older cached values. They are
	// not broadcast: a resync never synthesizes transitions.
	for _, event := range buffered {
		current, ok := c.states[event.Data.EntityID]
		if event.Data.NewState == nil {
			if ok && !current.LastUpdated.After(eventTime(event)) {
				delete(c.states, event.Data.EntityID)
			}
			continue
		}
		if !ok || event.Data.NewState.LastUpdated.After(current.LastUpdated) {
			state := *event.Data.NewState
			state.EntityID = event.Data.EntityID
			c.states[event.Data.EntityID] = state
		}
	}
	c.synced = true
	c.broadcastLocked(Event{Type: "status", Status: c.statusLocked()})
	c.mu.Unlock()
}

func eventTime(event wsEvent) time.Time {
	fired, _ := time.Parse(time.RFC3339Nano, event.TimeFired)
	return fired
}

func (c *Client) applyEvent(event wsEvent) {
	id := event.Data.EntityID
	c.mu.Lock()
	if event.Data.NewState == nil || event.Data.NewState.State == "" {
		delete(c.states, id)
	} else {
		state := *event.Data.NewState
		state.EntityID = id
		c.states[id] = state
	}
	c.broadcastLocked(Event{
		Type: "state_changed", EntityID: id, OldState: event.Data.OldState, NewState: event.Data.NewState,
		TimeFired: event.TimeFired, ContextID: event.Context.ID,
	})
	c.mu.Unlock()
}

func authenticate(ctx context.Context, conn *websocket.Conn, token string) error {
	var message wsMessage
	if err := wsjson.Read(ctx, conn, &message); err != nil {
		return fmt.Errorf("read home assistant greeting: %w", err)
	}
	if message.Type != "auth_required" {
		return errors.New("unexpected home assistant greeting")
	}
	if err := wsjson.Write(ctx, conn, map[string]string{"type": "auth", "access_token": token}); err != nil {
		return fmt.Errorf("send home assistant authentication: %w", err)
	}
	if err := wsjson.Read(ctx, conn, &message); err != nil {
		return fmt.Errorf("read home assistant authentication result: %w", err)
	}
	switch message.Type {
	case "auth_ok":
		return nil
	case "auth_invalid":
		return errAuthRejected
	default:
		return errors.New("unexpected home assistant authentication result")
	}
}

// CallService posts a service call through the REST API. A transport failure
// after the request may have been sent is reported as not definite.
func (c *Client) CallService(ctx context.Context, domain, service string, data map[string]any) error {
	if c.setupError != "" {
		return &CallError{Definite: true, Err: errors.New(c.setupError)}
	}
	if !serviceName.MatchString(domain) || !serviceName.MatchString(service) {
		return &CallError{Definite: true, Err: fmt.Errorf("invalid service %s.%s", domain, service)}
	}
	body, err := json.Marshal(data)
	if err != nil {
		return &CallError{Definite: true, Err: err}
	}
	ctx, cancel := context.WithTimeout(ctx, serviceTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.restBase.JoinPath("services", domain, service).String(), bytes.NewReader(body))
	if err != nil {
		return &CallError{Definite: true, Err: err}
	}
	request.Header.Set("Authorization", "Bearer "+c.accessToken)
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return &CallError{Definite: notSent(err), Err: err}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return &CallError{Definite: true, Status: response.StatusCode, Err: fmt.Errorf("HTTP %d", response.StatusCode)}
	}
	return nil
}

// Services lists the service names Home Assistant offers, by domain.
func (c *Client) Services(ctx context.Context) (map[string][]string, error) {
	if c.setupError != "" {
		return nil, errors.New(c.setupError)
	}
	ctx, cancel := context.WithTimeout(ctx, serviceTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.restBase.JoinPath("services").String(), nil)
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
		return nil, fmt.Errorf("list Home Assistant services: HTTP %d", response.StatusCode)
	}
	var domains []struct {
		Domain   string                     `json:"domain"`
		Services map[string]json.RawMessage `json:"services"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&domains); err != nil {
		return nil, fmt.Errorf("decode Home Assistant services: %w", err)
	}
	services := make(map[string][]string, len(domains))
	for _, domain := range domains {
		for name := range domain.Services {
			services[domain.Domain] = append(services[domain.Domain], name)
		}
		slices.Sort(services[domain.Domain])
	}
	return services, nil
}

func notSent(err error) bool {
	var dnsErr *net.DNSError
	var opErr *net.OpError
	return errors.As(err, &dnsErr) || (errors.As(err, &opErr) && opErr.Op == "dial")
}
