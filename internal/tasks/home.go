package tasks

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrActionRejected wraps a failure that Home Assistant definitely did not
	// apply: the call was not sent, or it was refused. Any other dispatch error
	// is treated as uncertain.
	ErrActionRejected = errors.New("home assistant did not apply the action")
	ErrNotAllowed     = errors.New("action or target is outside the task allowlist")
)

// EntityState is a cached Home Assistant entity.
type EntityState struct {
	State       string
	Attributes  map[string]any
	LastChanged time.Time
	LastUpdated time.Time
}

// Home is the runtime's view of Home Assistant: the state cache and the
// service call path.
type Home interface {
	Entity(entityID string) (EntityState, bool)
	Synced() bool
	CallService(ctx context.Context, service string, targets []string, data map[string]any) error
}

// Capture copies the cached values of inputs into a snapshot. A value the
// cache cannot vouch for is recorded as unavailable with a reason.
func Capture(home Home, inputs []Input, now time.Time) Snapshot {
	snapshot := make(Snapshot, len(inputs))
	if len(inputs) == 0 {
		return snapshot
	}
	synced := home != nil && home.Synced()
	captured := now.UTC()
	for _, input := range inputs {
		observation := Observation{CapturedAt: &captured}
		var entity EntityState
		var ok bool
		if home != nil {
			entity, ok = home.Entity(input.EntityID)
		}
		switch {
		case !synced:
			observation.Reason = "stale"
		case !ok:
			observation.Reason = "missing"
		default:
			changed, updated := entity.LastChanged.UTC(), entity.LastUpdated.UTC()
			observation.LastChanged, observation.LastUpdated = &changed, &updated
			observation.Value, observation.Reason = typedValue(input, entity)
			observation.Available = observation.Reason == ""
			if !observation.Available {
				observation.Value = nil
			}
		}
		snapshot[input.ID] = observation
	}
	return snapshot
}

func typedValue(input Input, entity EntityState) (any, string) {
	if entity.State == "unavailable" || entity.State == "unknown" {
		return nil, entity.State
	}
	raw := any(entity.State)
	if input.Type == "ha_attribute" {
		value, ok := entity.Attributes[input.Attribute]
		if !ok || value == nil {
			return nil, "missing_attribute"
		}
		raw = value
	} else if input.Unit != "" {
		if unit, _ := entity.Attributes["unit_of_measurement"].(string); unit != "" && unit != input.Unit {
			return nil, "unit_mismatch"
		}
	}
	switch input.ValueType {
	case "string":
		if value, ok := raw.(string); ok {
			return value, ""
		}
	case "number":
		switch value := raw.(type) {
		case float64:
			return value, ""
		case int:
			return float64(value), ""
		case string:
			if number, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil && kind(number) == "number" {
				return number, ""
			}
		}
	case "boolean":
		switch value := raw.(type) {
		case bool:
			return value, ""
		case string:
			switch value {
			case "on", "true":
				return true, ""
			case "off", "false":
				return false, ""
			}
		}
	}
	return nil, "type_mismatch"
}

// Allowlist restricts which services and entities tasks can use. Entity
// patterns are exact IDs or domain.*. Notification patterns are exact notify
// services or a prefix ending in *, such as notify.mobile_app_*.
type Allowlist struct {
	Actions       []string
	Entities      []string
	Notifications []string
}

// NotificationAllowed reports whether a task may send problem notifications
// through service.
func (a Allowlist) NotificationAllowed(service string) bool {
	for _, pattern := range a.Notifications {
		if prefix, ok := strings.CutSuffix(pattern, "*"); ok && strings.HasPrefix(service, prefix) && strings.HasPrefix(prefix, "notify.") {
			return true
		}
		if pattern == service {
			return true
		}
	}
	return false
}

func (a Allowlist) Check(service string, targets []string) error {
	allowed := false
	for _, action := range a.Actions {
		allowed = allowed || action == service
	}
	if !allowed {
		return fmt.Errorf("%w: service %s", ErrNotAllowed, service)
	}
	for _, target := range targets {
		if !a.entityAllowed(target) {
			return fmt.Errorf("%w: entity %s", ErrNotAllowed, target)
		}
	}
	return nil
}

func (a Allowlist) entityAllowed(entityID string) bool {
	for _, pattern := range a.Entities {
		if pattern == entityID {
			return true
		}
		if domain, ok := strings.CutSuffix(pattern, ".*"); ok && strings.HasPrefix(entityID, domain+".") {
			return true
		}
	}
	return false
}

// CheckDefinition applies the allowlist to every service step.
func (a Allowlist) CheckDefinition(definition Definition) error {
	var walk func([]Step) error
	walk = func(steps []Step) error {
		for _, step := range steps {
			if step.Type == "ha_service" {
				if err := a.Check(step.Service, step.Targets); err != nil {
					return fmt.Errorf("step %s: %w", step.ID, err)
				}
			}
			for _, nested := range step.children() {
				if err := walk(nested); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(definition.Actions)
}

// intendedState is the state a target reaches when a step succeeds, used to
// reconcile an interrupted dispatch. Steps without one cannot be reconciled.
func intendedState(service string) (string, bool) {
	switch service {
	case "light.turn_on":
		return "on", true
	case "light.turn_off":
		return "off", true
	}
	return "", false
}
