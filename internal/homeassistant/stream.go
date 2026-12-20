package homeassistant

import "strings"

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

// lightChangeFrom filters the shared feed down to what the Light Events page
// shows.
func lightChangeFrom(event Event) *lightChange {
	if event.Type != "state_changed" {
		return nil
	}
	domain, id, ok := strings.Cut(event.EntityID, ".")
	if !ok || domain != "light" || id == "" {
		return nil
	}
	previous, oldName := decodeLightState(event.OldState)
	current, newName := decodeLightState(event.NewState)
	if previous == nil && current == nil {
		return nil
	}
	name := newName
	if name == "" {
		name = oldName
	}
	if name == "" {
		name = event.EntityID
	}
	return &lightChange{
		EntityID: event.EntityID, Name: name, TimeFired: event.TimeFired,
		Previous: previous, Current: current,
	}
}

func decodeLightState(state *State) (*lightState, string) {
	if state == nil || state.State == "" {
		return nil, ""
	}
	name, _ := state.Attributes["friendly_name"].(string)
	var brightness *float64
	if value, ok := state.Attributes["brightness"].(float64); ok && value >= 0 && value <= 255 {
		brightness = &value
	}
	return &lightState{State: state.State, Brightness: brightness}, name
}
