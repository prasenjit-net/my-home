package tasks

import (
	"context"
	"errors"
	"time"
)

// StateEvent is a live Home Assistant state change. A source delivers only
// changes it observed while connected: a resync after reconnecting never
// produces events, so changes during a gap are not treated as transitions.
type StateEvent struct {
	EntityID  string
	Old, New  *EntityState
	ContextID string
	TimeFired string
}

// EventSource is implemented by Home adapters that deliver state changes.
type EventSource interface {
	// SubscribeStates delivers events until cancel is called. The channel
	// closes if the subscriber falls too far behind.
	SubscribeStates(buffer int) (<-chan StateEvent, func())
}

const eventIndexRefresh = 5 * time.Second

type eventWatch struct {
	task    EventTask
	trigger Trigger
}

// events admits matching state changes for active tasks. The index of which
// tasks watch which entities reloads periodically and after Wake.
func (r *Runtime) events(ctx context.Context, source EventSource) {
	index := r.loadEventIndex(ctx)
	refresh := time.NewTicker(eventIndexRefresh)
	defer refresh.Stop()
	for ctx.Err() == nil {
		events, cancel := source.SubscribeStates(1024)
		r.consume(ctx, events, &eventIndex{triggers: index, waiting: r.loadWaiting(ctx)}, refresh.C)
		cancel()
		if ctx.Err() == nil {
			r.opts.Logger.Warn("task event subscription fell behind; events in the gap were not admitted")
		}
	}
}

// eventIndex routes state changes to the triggers that watch them and to
// runs waiting on them.
type eventIndex struct {
	triggers map[string][]eventWatch
	waiting  map[string]bool
}

func (r *Runtime) consume(ctx context.Context, events <-chan StateEvent, index *eventIndex, tick <-chan time.Time) {
	reload := func() {
		index.triggers, index.waiting = r.loadEventIndex(ctx), r.loadWaiting(ctx)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			reload()
		case <-r.refresh:
			reload()
		case event, ok := <-events:
			if !ok {
				return
			}
			for _, watch := range index.triggers[event.EntityID] {
				r.admitEvent(ctx, watch, event)
			}
			if index.waiting[event.EntityID] {
				r.wakeWaiting(ctx, event.EntityID)
			}
		}
	}
}

func (r *Runtime) loadWaiting(ctx context.Context) map[string]bool {
	waiting, err := r.opts.Store.WaitingEntities(ctx)
	if err != nil {
		if ctx.Err() == nil {
			r.opts.Logger.Error("load waiting task runs", "error", err)
		}
		return map[string]bool{}
	}
	return waiting
}

// wakeWaiting makes runs waiting on an entity claimable, so a wait_for step
// rechecks its condition as soon as the state cache has the change.
func (r *Runtime) wakeWaiting(ctx context.Context, entityID string) {
	woke, err := r.opts.Store.WakeWaiting(ctx, entityID, r.now())
	if err != nil {
		if ctx.Err() == nil {
			r.opts.Logger.Error("wake waiting task runs", "entity_id", entityID, "error", err)
		}
		return
	}
	if woke {
		r.signalWorkers()
	}
}

func (r *Runtime) loadEventIndex(ctx context.Context) map[string][]eventWatch {
	tasks, err := r.opts.Store.EventTasks(ctx)
	if err != nil {
		if ctx.Err() == nil {
			r.opts.Logger.Error("load event-triggered tasks", "error", err)
		}
		return map[string][]eventWatch{}
	}
	index := make(map[string][]eventWatch)
	for _, task := range tasks {
		for _, trigger := range task.Definition.Triggers {
			if trigger.Type == "ha_state_changed" {
				index[trigger.EntityID] = append(index[trigger.EntityID], eventWatch{task: task, trigger: trigger})
			}
		}
	}
	return index
}

// Matches reports whether an event satisfies a state trigger. Only a change
// of the state value counts: an attribute-only update never matches.
func (t Trigger) Matches(event StateEvent) bool {
	if t.Type != "ha_state_changed" || event.EntityID != t.EntityID || event.Old == nil || event.New == nil {
		return false
	}
	return event.Old.State != event.New.State && t.From.matches(event.Old.State) && t.To.matches(event.New.State)
}

// EventKey identifies a state change. Home Assistant shares a context ID
// across every event caused by one action, so the entity and update time are
// part of the key.
func EventKey(event StateEvent) string {
	updated := ""
	if event.New != nil {
		updated = event.New.LastUpdated.UTC().Format(time.RFC3339Nano)
	}
	return event.ContextID + "|" + event.EntityID + "|" + updated
}

func (r *Runtime) admitEvent(ctx context.Context, watch eventWatch, event StateEvent) {
	if !watch.trigger.Matches(event) {
		return
	}
	now := r.now()
	snapshot := Capture(r.opts.Home, watch.task.Definition.Inputs, now)
	result, err := r.opts.Store.AdmitEvent(ctx, EventOccurrence{
		TaskID: watch.task.TaskID, Revision: watch.task.Revision, TriggerID: watch.trigger.ID, Key: EventKey(event),
		Data: map[string]any{
			"entity_id": event.EntityID, "from": event.Old.State, "to": event.New.State,
			"context_id": event.ContextID, "time_fired": event.TimeFired,
		},
	}, now, snapshot)
	switch {
	case errors.Is(err, ErrTaskState):
		return
	case err != nil:
		if ctx.Err() == nil {
			r.opts.Logger.Error("admit task event", "task_id", watch.task.TaskID, "error", err)
		}
		return
	}
	r.opts.Logger.Info("task event", "task_id", watch.task.TaskID, "trigger_id", watch.trigger.ID,
		"entity_id", event.EntityID, "outcome", result.Outcome, "run_id", result.RunID)
	if result.RunID != "" {
		r.signalWorkers()
	}
	if result.Outcome != "duplicate" {
		select {
		case r.refresh <- struct{}{}:
		default:
		}
	}
}
