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
	payload["entity_id"] = targets
	h.mu.Lock()
	defer h.mu.Unlock()
	err := h.client.CallService(ctx, domain, name, payload)
	var callErr *homeassistant.CallError
	if errors.As(err, &callErr) && callErr.Definite {
		return fmt.Errorf("%w: %v", tasks.ErrActionRejected, err)
	}
	return err
}
