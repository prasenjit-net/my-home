package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/prasenjit-net/my-home/internal/homeassistant"
	"github.com/prasenjit-net/my-home/internal/tasks"
)

// homeAdapter presents the Home Assistant client to the task runtime. It
// serializes service calls so conflicting writes from separate tasks reach
// Home Assistant in a recorded order.
type homeAdapter struct {
	client *homeassistant.Client
	mu     sync.Mutex
}

func (h *homeAdapter) Entity(entityID string) (tasks.EntityState, bool) {
	state, ok := h.client.State(entityID)
	if !ok {
		return tasks.EntityState{}, false
	}
	return tasks.EntityState{
		State: state.State, Attributes: state.Attributes,
		LastChanged: state.LastChanged, LastUpdated: state.LastUpdated,
	}, true
}

func (h *homeAdapter) Synced() bool { return h.client.Synced() }

func (h *homeAdapter) Services(ctx context.Context) (map[string][]string, error) {
	return h.client.Services(ctx)
}

func (h *homeAdapter) TemperatureUnit() string { return h.client.TemperatureUnit() }

// SubscribeStates bridges the client's live state changes to the runtime. The
// client never emits events for a resync, so a reconnect gap produces none.
func (h *homeAdapter) SubscribeStates(buffer int) (<-chan tasks.StateEvent, func()) {
	events, cancel := h.client.Subscribe(buffer)
	out := make(chan tasks.StateEvent, buffer)
	done := make(chan struct{})
	go func() {
		defer close(out)
		for {
			select {
			case <-done:
				return
			case event, ok := <-events:
				if !ok {
					return
				}
				if event.Type != "state_changed" {
					continue
				}
				select {
				case out <- tasks.StateEvent{
					EntityID: event.EntityID, Old: entityState(event.OldState), New: entityState(event.NewState),
					ContextID: event.ContextID, TimeFired: event.TimeFired,
				}:
				case <-done:
					return
				}
			}
		}
	}()
	var once sync.Once
	return out, func() {
		once.Do(func() {
			close(done)
			cancel()
		})
	}
}

func entityState(state *homeassistant.State) *tasks.EntityState {
	if state == nil || state.State == "" {
		return nil
	}
	return &tasks.EntityState{State: state.State, Attributes: state.Attributes, LastChanged: state.LastChanged, LastUpdated: state.LastUpdated}
}

func (h *homeAdapter) Entities() []tasks.HomeEntity {
	states := h.client.States()
	entities := make([]tasks.HomeEntity, 0, len(states))
	for _, state := range states {
		entities = append(entities, tasks.HomeEntity{ID: state.EntityID, EntityState: tasks.EntityState{
			State: state.State, Attributes: state.Attributes, LastChanged: state.LastChanged, LastUpdated: state.LastUpdated,
		}})
	}
	return entities
}

func (h *homeAdapter) CallService(ctx context.Context, service string, targets []string, data map[string]any) error {
	domain, name, ok := strings.Cut(service, ".")
	if !ok {
		return fmt.Errorf("%w: invalid service %q", tasks.ErrActionRejected, service)
	}
	payload := make(map[string]any, len(data)+1)
	for key, value := range data {
		payload[key] = value
	}
	// Notify services take no targets, and reject an entity_id field.
	if len(targets) > 0 {
		payload["entity_id"] = targets
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	err := h.client.CallService(ctx, domain, name, payload)
	var callErr *homeassistant.CallError
	if errors.As(err, &callErr) && callErr.Definite {
		return fmt.Errorf("%w: %v", tasks.ErrActionRejected, err)
	}
	return err
}
