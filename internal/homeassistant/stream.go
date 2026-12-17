package homeassistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const lightSubscriptionID = 1

var (
	errAuthRejected         = errors.New("home assistant authentication rejected")
	errSubscriptionRejected = errors.New("home assistant state_changed subscription rejected")
)

type upstreamMessage struct {
	ID      int    `json:"id"`
	Type    string `json:"type"`
	Success bool   `json:"success"`
	Event   *struct {
		Type      string `json:"event_type"`
		TimeFired string `json:"time_fired"`
		Data      struct {
			EntityID string          `json:"entity_id"`
			OldState json.RawMessage `json:"old_state"`
			NewState json.RawMessage `json:"new_state"`
		} `json:"data"`
	} `json:"event"`
}

type lightChange struct {
	EntityID  string      `json:"entityId"`
	Name      string      `json:"name"`
	TimeFired string      `json:"timeFired"`
	Previous  *lightState `json:"previous"`
	Current   *lightState `json:"current"`
}

type lightState struct {
	State      string   `json:"state"`
	Brightness *float64 `json:"brightness"`
}

func (h *Handler) subscribe(ctx context.Context) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, h.endpoint.String(), &websocket.DialOptions{HTTPClient: h.client})
	if err != nil {
		return nil, fmt.Errorf("connect to home assistant: %w", err)
	}
	conn.SetReadLimit(2 << 20)
	if err := authenticateAndSubscribe(ctx, conn, h.accessToken); err != nil {
		_ = conn.CloseNow()
		return nil, err
	}
	return conn, nil
}

func authenticateAndSubscribe(ctx context.Context, conn *websocket.Conn, token string) error {
	var message upstreamMessage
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
	case "auth_invalid":
		return errAuthRejected
	default:
		return errors.New("unexpected home assistant authentication result")
	}

	if err := wsjson.Write(ctx, conn, struct {
		ID        int    `json:"id"`
		Type      string `json:"type"`
		EventType string `json:"event_type"`
	}{lightSubscriptionID, "subscribe_events", "state_changed"}); err != nil {
		return fmt.Errorf("send home assistant subscription: %w", err)
	}
	message = upstreamMessage{}
	if err := wsjson.Read(ctx, conn, &message); err != nil {
		return fmt.Errorf("read home assistant subscription result: %w", err)
	}
	if message.Type != "result" || message.ID != lightSubscriptionID || !message.Success {
		return errSubscriptionRejected
	}
	return nil
}

func (m upstreamMessage) lightChange() *lightChange {
	event := m.Event
	if m.Type != "event" || m.ID != lightSubscriptionID || event == nil || event.Type != "state_changed" {
		return nil
	}
	domain, id, ok := strings.Cut(event.Data.EntityID, ".")
	if !ok || domain != "light" || id == "" {
		return nil
	}
	previous, oldName := decodeLightState(event.Data.OldState)
	current, newName := decodeLightState(event.Data.NewState)
	if previous == nil && current == nil {
		return nil
	}
	name := newName
	if name == "" {
		name = oldName
	}
	if name == "" {
		name = event.Data.EntityID
	}
	return &lightChange{
		EntityID: event.Data.EntityID, Name: name, TimeFired: event.TimeFired,
		Previous: previous, Current: current,
	}
}

func decodeLightState(raw json.RawMessage) (*lightState, string) {
	var state struct {
		State      string `json:"state"`
		Attributes struct {
			Name       string   `json:"friendly_name"`
			Brightness *float64 `json:"brightness"`
		} `json:"attributes"`
	}
	if err := json.Unmarshal(raw, &state); err != nil || state.State == "" {
		return nil, ""
	}
	brightness := state.Attributes.Brightness
	if brightness != nil && (*brightness < 0 || *brightness > 255) {
		brightness = nil
	}
	return &lightState{State: state.State, Brightness: brightness}, state.Attributes.Name
}
