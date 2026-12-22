// Package hatest provides a fake Home Assistant server with the WebSocket
// subscription, get_states, and REST service calls used by my-home.
package hatest

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const Token = "fake-home-assistant-token"

// Call is a service call received through the REST API.
type Call struct {
	Domain  string
	Service string
	Data    map[string]any
}

type Server struct {
	*httptest.Server
	t testing.TB

	mu              sync.Mutex
	serviceStatus   int
	domainStatus    map[string]int
	serviceDelay    time.Duration
	holdStates      bool
	temperatureUnit string
	tokenAdmin      bool
	states          map[string]state
	clock           time.Time
	calls           []Call
	conns           map[*websocket.Conn]int
	connections     int
	release         chan struct{}
	changed         chan struct{}
	history         map[string][]HistoryState
	historyQueries  []string
	forecasts       map[string][]map[string]any
}

// HistoryState is one recorded state, as the history API returns it.
type HistoryState struct {
	State string
	At    time.Time
	// Attributes, when set, come back with the state.
	Attributes map[string]any
}

// Picture is the body the fake serves for every camera_proxy request.
var Picture = []byte("\xff\xd8fake-jpeg")

type state struct {
	EntityID    string         `json:"entity_id"`
	State       string         `json:"state"`
	Attributes  map[string]any `json:"attributes"`
	LastChanged string         `json:"last_changed"`
	LastUpdated string         `json:"last_updated"`
}

func New(t testing.TB) *Server {
	s := &Server{
		t: t, states: make(map[string]state), conns: make(map[*websocket.Conn]int),
		clock: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), release: make(chan struct{}), changed: make(chan struct{}),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/websocket", s.websocket)
	mux.HandleFunc("POST /api/services/{domain}/{service}", s.service)
	mux.HandleFunc("GET /api/services", s.services)
	mux.HandleFunc("GET /api/camera_proxy/{entity}", s.cameraProxy)
	mux.HandleFunc("GET /api/history/period/{start}", s.historyPeriod)
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// The caller holds s.mu.
func (s *Server) tick() string {
	s.clock = s.clock.Add(time.Millisecond)
	return s.clock.Format(time.RFC3339Nano)
}

// The caller holds s.mu.
func (s *Server) notifyLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// SetState changes an entity and sends state_changed to every connection.
func (s *Server) SetState(entityID, value string, attributes map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setLocked(entityID, value, attributes)
}

// The caller holds s.mu.
func (s *Server) setLocked(entityID, value string, attributes map[string]any) {
	old, existed := s.states[entityID]
	now := s.tick()
	next := state{EntityID: entityID, State: value, Attributes: maps.Clone(attributes), LastChanged: now, LastUpdated: now}
	if next.Attributes == nil {
		next.Attributes = map[string]any{}
	}
	if existed && old.State == value {
		next.LastChanged = old.LastChanged
	}
	s.states[entityID] = next
	event := map[string]any{
		"event_type": "state_changed", "time_fired": now,
		"context": map[string]string{"id": "ctx-" + now},
		"data":    map[string]any{"entity_id": entityID, "old_state": nil, "new_state": next},
	}
	if existed {
		event["data"].(map[string]any)["old_state"] = old
	}
	for conn, id := range s.conns {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = wsjson.Write(ctx, conn, map[string]any{"id": id, "type": "event", "event": event})
		cancel()
	}
}

// SetStateQuietly changes an entity without sending an event, as if the
// change happened while the client was disconnected.
func (s *Server) SetStateQuietly(entityID, value string, attributes map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	conns := s.conns
	s.conns = map[*websocket.Conn]int{}
	s.setLocked(entityID, value, attributes)
	s.conns = conns
}

// State returns the current value of an entity.
func (s *Server) State(entityID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.states[entityID].State
}

func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Call(nil), s.calls...)
}

// Connections counts successful subscriptions since the server started.
func (s *Server) Connections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connections
}

// Drop closes every open WebSocket connection.
func (s *Server) Drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for conn := range s.conns {
		_ = conn.CloseNow()
	}
	s.conns = map[*websocket.Conn]int{}
}

func (s *Server) ReleaseStates() {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.release)
	s.release = make(chan struct{})
	s.holdStates = false
}

// WaitConnections waits until at least n subscriptions have been accepted.
func (s *Server) WaitConnections(ctx context.Context, n int) bool {
	for {
		s.mu.Lock()
		done, changed := s.connections >= n, s.changed
		s.mu.Unlock()
		if done {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-changed:
		}
	}
}

// WaitCalls waits until at least n service calls have been received.
func (s *Server) WaitCalls(ctx context.Context, n int) bool {
	for {
		s.mu.Lock()
		done, changed := len(s.calls) >= n, s.changed
		s.mu.Unlock()
		if done {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-changed:
		}
	}
}

func (s *Server) websocket(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)
	ctx := r.Context()
	if wsjson.Write(ctx, conn, map[string]string{"type": "auth_required"}) != nil {
		return
	}
	var auth map[string]string
	if wsjson.Read(ctx, conn, &auth) != nil {
		return
	}
	if auth["type"] != "auth" || auth["access_token"] != Token {
		_ = wsjson.Write(ctx, conn, map[string]string{"type": "auth_invalid"})
		return
	}
	if wsjson.Write(ctx, conn, map[string]string{"type": "auth_ok"}) != nil {
		return
	}
	for {
		var message struct {
			ID        int    `json:"id"`
			Type      string `json:"type"`
			EventType string `json:"event_type"`
		}
		if wsjson.Read(ctx, conn, &message) != nil {
			s.mu.Lock()
			delete(s.conns, conn)
			s.mu.Unlock()
			return
		}
		switch message.Type {
		case "subscribe_events":
			s.mu.Lock()
			success := message.EventType == "state_changed"
			if success {
				s.conns[conn] = message.ID
				s.connections++
				s.notifyLocked()
			}
			_ = wsjson.Write(ctx, conn, map[string]any{"id": message.ID, "type": "result", "success": success})
			s.mu.Unlock()
		case "auth/current_user":
			s.mu.Lock()
			admin := s.tokenAdmin
			s.mu.Unlock()
			_ = wsjson.Write(ctx, conn, map[string]any{"id": message.ID, "type": "result", "success": true,
				"result": map[string]any{"id": "user-1", "name": "my-home", "is_owner": false, "is_admin": admin}})
		case "get_config":
			s.mu.Lock()
			unit := s.temperatureUnit
			if unit == "" {
				unit = "°C"
			}
			_ = wsjson.Write(ctx, conn, map[string]any{"id": message.ID, "type": "result", "success": true,
				"result": map[string]any{"unit_system": map[string]string{"temperature": unit}}})
			s.mu.Unlock()
		case "get_states":
			s.mu.Lock()
			hold, release := s.holdStates, s.release
			s.mu.Unlock()
			if hold {
				select {
				case <-release:
				case <-ctx.Done():
					return
				}
			}
			s.mu.Lock()
			states := make([]state, 0, len(s.states))
			for _, value := range s.states {
				states = append(states, value)
			}
			_ = wsjson.Write(ctx, conn, map[string]any{"id": message.ID, "type": "result", "success": true, "result": states})
			s.mu.Unlock()
		}
	}
}

// services lists the services the fake supports, including two notify
// services for problem notifications.
func (s *Server) services(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+Token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	empty := map[string]any{}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode([]map[string]any{
		{"domain": "light", "services": map[string]any{"turn_on": empty, "turn_off": empty, "toggle": empty}},
		{"domain": "climate", "services": map[string]any{"set_temperature": empty}},
		{"domain": "notify", "services": map[string]any{"persistent_notification": empty, "mobile_app_test_phone": empty}},
	})
}

func (s *Server) service(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+Token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var data map[string]any
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err := json.Unmarshal(body, &data); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	call := Call{Domain: r.PathValue("domain"), Service: r.PathValue("service"), Data: data}
	s.mu.Lock()
	delay := s.serviceDelay
	s.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, call)
	s.notifyLocked()
	_, wantsResponse := r.URL.Query()["return_response"]
	status := s.serviceStatus
	if domain, ok := s.domainStatus[call.Domain]; ok {
		status = domain
	}
	if status != 0 && status != http.StatusOK {
		http.Error(w, "refused", status)
		return
	}
	if call.Domain == "climate" && call.Service == "set_temperature" {
		for _, target := range targets(data["entity_id"]) {
			current := s.states[target]
			attributes := maps.Clone(current.Attributes)
			for _, name := range []string{"temperature", "target_temp_low", "target_temp_high"} {
				if value, ok := data[name]; ok {
					attributes[name] = value
				}
			}
			next := current.State
			if mode, ok := data["hvac_mode"].(string); ok {
				next = mode
			}
			s.setLocked(target, next, attributes)
		}
	}
	if call.Domain == "light" {
		for _, target := range targets(data["entity_id"]) {
			current := s.states[target]
			next := current.State
			switch call.Service {
			case "turn_on":
				next = "on"
			case "turn_off":
				next = "off"
			case "toggle":
				next = map[bool]string{true: "off", false: "on"}[current.State == "on"]
			}
			s.setLocked(target, next, current.Attributes)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if call.Domain == "weather" && call.Service == "get_forecasts" {
		// Home Assistant refuses this service without return_response.
		if !wantsResponse {
			http.Error(w, "service requires responses", http.StatusBadRequest)
			return
		}
		id, _ := data["entity_id"].(string)
		kind, _ := data["type"].(string)
		forecast, ok := s.forecasts[id+" "+kind]
		if !ok {
			forecast = []map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"changed_states":   []any{},
			"service_response": map[string]any{id: map[string]any{"forecast": forecast}},
		})
		return
	}
	_, _ = io.WriteString(w, "[]")
}

// SetForecast sets what weather.get_forecasts returns for an entity and a
// kind of forecast, such as daily.
func (s *Server) SetForecast(entityID, kind string, forecast []map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.forecasts == nil {
		s.forecasts = map[string][]map[string]any{}
	}
	s.forecasts[entityID+" "+kind] = forecast
}

func targets(value any) []string {
	switch value := value.(type) {
	case string:
		return strings.Split(value, ",")
	case []any:
		var ids []string
		for _, item := range value {
			if id, ok := item.(string); ok {
				ids = append(ids, id)
			}
		}
		return ids
	}
	return nil
}

// SetServiceStatus sets the HTTP status returned to service calls. Zero means 200.
func (s *Server) SetServiceStatus(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.serviceStatus = status
}

// SetDomainStatus makes service calls in one domain answer with status,
// overriding SetServiceStatus for that domain.
func (s *Server) SetDomainStatus(domain string, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.domainStatus == nil {
		s.domainStatus = map[string]int{}
	}
	s.domainStatus[domain] = status
}

// SetServiceDelay holds each service call before it is answered.
func (s *Server) SetServiceDelay(delay time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.serviceDelay = delay
}

// HoldStates delays get_states results until ReleaseStates is called.
func (s *Server) HoldStates() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holdStates = true
}

// SetHistory sets what the history API returns for an entity.
func (s *Server) SetHistory(entityID string, states []HistoryState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.history == nil {
		s.history = map[string][]HistoryState{}
	}
	s.history[entityID] = states
}

// HistoryQueries returns the raw query of each history request.
func (s *Server) HistoryQueries() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.historyQueries...)
}

func (s *Server) cameraProxy(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+Token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.URL.Query().Get("token") == "" {
		http.Error(w, "missing token", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	_, _ = w.Write(Picture)
}

func (s *Server) historyPeriod(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+Token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	s.historyQueries = append(s.historyQueries, r.URL.RawQuery)
	// One series for each entity in filter_entity_id, as Home Assistant
	// answers a comma-separated list.
	all := [][]map[string]any{}
	for id := range strings.SplitSeq(r.URL.Query().Get("filter_entity_id"), ",") {
		series := []map[string]any{}
		for _, state := range s.history[id] {
			entry := map[string]any{"entity_id": id, "state": state.State, "last_changed": state.At.Format(time.RFC3339Nano)}
			if state.Attributes != nil {
				entry["attributes"] = state.Attributes
			}
			series = append(series, entry)
		}
		all = append(all, series)
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(all)
}

// SetTokenAdmin sets whether auth/current_user reports the token's user as an
// administrator. The default is a non-admin user.
func (s *Server) SetTokenAdmin(admin bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokenAdmin = admin
}

// SetTemperatureUnit sets the unit reported by get_config. The default is °C.
func (s *Server) SetTemperatureUnit(unit string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.temperatureUnit = unit
}
