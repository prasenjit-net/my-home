package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// eventHome adds an event source and a temperature unit to fakeHome.
type eventHome struct {
	*fakeHome
	mu          sync.Mutex
	subscribers []chan StateEvent
	unit        string
}

func newEventHome(states map[string]string) *eventHome {
	return &eventHome{fakeHome: newFakeHome(states), unit: "°C"}
}

func (h *eventHome) TemperatureUnit() string { return h.unit }

func (h *eventHome) SubscribeStates(buffer int) (<-chan StateEvent, func()) {
	ch := make(chan StateEvent, buffer)
	h.mu.Lock()
	h.subscribers = append(h.subscribers, ch)
	h.mu.Unlock()
	return ch, func() {}
}

func (h *eventHome) subscribed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subscribers) > 0
}

// change updates the cache, then delivers the event, as the client does.
func (h *eventHome) change(id, state, context string) StateEvent {
	old, _ := h.Entity(id)
	h.fakeHome.mu.Lock()
	next := EntityState{State: state, Attributes: map[string]any{}, LastChanged: time.Now(), LastUpdated: time.Now()}
	h.fakeHome.states[id] = next
	h.fakeHome.mu.Unlock()
	event := StateEvent{EntityID: id, Old: &old, New: &next, ContextID: context}
	h.mu.Lock()
	for _, ch := range h.subscribers {
		ch <- event
	}
	h.mu.Unlock()
	return event
}

func (h *eventHome) CallService(ctx context.Context, service string, targets []string, data map[string]any) error {
	if service == "climate.set_temperature" {
		h.fakeHome.mu.Lock()
		h.fakeHome.calls = append(h.fakeHome.calls, service+" "+strings.Join(targets, ","))
		for _, target := range targets {
			state := h.fakeHome.states[target]
			attributes := map[string]any{}
			for key, value := range state.Attributes {
				attributes[key] = value
			}
			attributes["temperature"] = data["temperature"]
			state.Attributes = attributes
			h.fakeHome.states[target] = state
		}
		h.fakeHome.mu.Unlock()
		return nil
	}
	return h.fakeHome.CallService(ctx, service, targets, data)
}

const motionTask = `{
  "schema_version": 1,
  "name": "Light the occupied office on motion",
  "triggers": [{"id":"motion","type":"ha_state_changed","entity_id":"binary_sensor.office_motion","from":"off","to":"on"}],
  "inputs": [{"id":"occupied","type":"ha_state","entity_id":"binary_sensor.office_occupancy","value_type":"string"}],
  "condition": {"op":"eq","input":"occupied","value":"on"},
  "actions": [{"id":"on","type":"ha_service","service":"light.turn_on","targets":["light.office_desk_light"]}],
  "stop": {"max_runs": 2}
}`

func createDefinition(t *testing.T, store *Store, source, key string, now time.Time) Task {
	t.Helper()
	definition, err := ParseDefinition([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	task, err := store.Create(t.Context(), Creation{Definition: definition, OwnerID: "o", SessionID: "s", OperationKey: key}, now, DefaultLateGrace, nil)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func outcomes(t *testing.T, store *Store, taskID string) string {
	t.Helper()
	views, err := store.Occurrences(t.Context(), taskID, 100)
	if err != nil {
		t.Fatal(err)
	}
	var parts []string
	for i := len(views) - 1; i >= 0; i-- {
		parts = append(parts, views[i].Outcome)
	}
	return strings.Join(parts, " ")
}

func finishAll(t *testing.T, store *Store, now time.Time) {
	t.Helper()
	for {
		run, err := store.Claim(t.Context(), "boot", now)
		if err != nil {
			return
		}
		if err := store.Finish(t.Context(), run.ID, "succeeded", "ok", nil, True, nil, now); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIntervalRunLimitAndDowntimeSkip(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	source := strings.Replace(officeDefinition, `{"id":"timer","type":"timed_once","after":"1m"}`, `{"id":"hourly","type":"interval","every":"1h"}`, 1)
	source = strings.Replace(source, `"schema_version": 1`, `"schema_version": 1,"stop":{"max_runs":3}`, 1)
	task := createDefinition(t, store, source, "hourly", taskTestTime)
	clock := &testClock{now: taskTestTime}
	runtime := newTestRuntime(t, store, newFakeHome(map[string]string{"light.office_desk_light": "on"}), clock)

	clock.Advance(time.Hour)
	runtime.schedule(ctx)
	finishAll(t, store, clock.Now())
	// Down for five hours, from 1h until 6h: the occurrence planned at 2h is
	// missed, the cursor skips to the first occurrence that can still run
	// (6h, due now), and the hours in between never catch up.
	clock.Advance(5 * time.Hour)
	runtime.schedule(ctx)
	if got := outcomes(t, store, task.ID); got != "admitted missed planned" {
		t.Fatalf("after downtime: %s", got)
	}
	due, _ := store.Due(ctx, clock.Now().Add(time.Hour), 10)
	if len(due) != 1 || !due[0].DueAt.Equal(taskTestTime.Add(6*time.Hour)) {
		t.Fatalf("next occurrence = %+v", due)
	}
	runtime.schedule(ctx)
	// A slow run does not move the cadence: finish it 40 minutes late.
	finishAll(t, store, clock.Now().Add(40*time.Minute))
	clock.Advance(time.Hour)
	if due, _ := store.Due(ctx, clock.Now(), 10); len(due) != 1 || !due[0].DueAt.Equal(taskTestTime.Add(7*time.Hour)) {
		t.Fatalf("cadence moved: %+v", due)
	}
	runtime.schedule(ctx)
	finishAll(t, store, clock.Now())
	current, _ := store.Task(ctx, task.ID)
	if got := outcomes(t, store, task.ID); got != "admitted missed admitted admitted" || current.State != "completed" || current.StateReason != "max_runs" {
		t.Fatalf("after limit: %s, task %+v", got, current)
	}
}

func TestGatedEventsCountOnlyAdmittedRuns(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	task := createDefinition(t, store, motionTask, "motion", taskTestTime)
	home := newEventHome(map[string]string{"binary_sensor.office_motion": "off", "binary_sensor.office_occupancy": "off", "light.office_desk_light": "off"})
	clock := &testClock{now: taskTestTime}
	runtime := newTestRuntime(t, store, home, clock)
	index := runtime.loadEventIndex(ctx)
	if len(index["binary_sensor.office_motion"]) != 1 {
		t.Fatalf("index = %+v", index)
	}
	deliver := func(state, context string) StateEvent {
		event := home.change("binary_sensor.office_motion", state, context)
		for _, watch := range runtime.loadEventIndex(ctx)[event.EntityID] {
			runtime.admitEvent(ctx, watch, event)
		}
		return event
	}

	deliver("on", "c1")  // empty office: suppressed, no budget used
	deliver("off", "c2") // wrong transition: not an occurrence
	home.set("binary_sensor.office_occupancy", "on")
	repeat := deliver("on", "c3")
	runtime.admitEvent(ctx, eventWatch{task: EventTask{TaskID: task.ID, Revision: 1, Definition: task.Definition}, trigger: task.Definition.Triggers[0]}, repeat)
	deliver("off", "c4")
	deliver("on", "c5") // a run is still queued: single overlap suppresses it
	finishAll(t, store, clock.Now())
	deliver("off", "c6")
	deliver("on", "c7")
	if got := outcomes(t, store, task.ID); got != "gate_false admitted overlap admitted" {
		t.Fatalf("outcomes = %s", got)
	}
	current, _ := store.Task(ctx, task.ID)
	if current.State != "draining" || current.StateReason != "max_runs" {
		t.Fatalf("task = %+v", current)
	}
	finishAll(t, store, clock.Now())
	if current, _ := store.Task(ctx, task.ID); current.State != "completed" {
		t.Fatalf("task after drain = %+v", current)
	}
	if index := runtime.loadEventIndex(ctx); len(index) != 0 {
		t.Fatalf("finished task still indexed: %+v", index)
	}
}

func TestQueuedOverlapCooldownAndSerializedClaims(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	source := strings.Replace(motionTask, `"stop": {"max_runs": 2}`, `"stop": {"never": true}, "execution": {"overlap":"queued","max_queued":2}`, 1)
	source = strings.Replace(source, `"to":"on"`, `"to":"on","cooldown":"10m"`, 1)
	task := createDefinition(t, store, source, "queued", taskTestTime)
	occupied := Snapshot{"occupied": {Available: true, Value: "on"}}
	admit := func(key string, at time.Time) string {
		result, err := store.AdmitEvent(ctx, EventOccurrence{TaskID: task.ID, Revision: 1, TriggerID: "motion", Key: key}, at, occupied)
		if err != nil {
			t.Fatal(err)
		}
		return result.Outcome
	}
	minute := func(n int) time.Time { return taskTestTime.Add(time.Duration(n) * time.Minute) }
	got := []string{
		admit("a", minute(0)), admit("b", minute(5)), // cooldown counts from the last admitted run
		admit("c", minute(11)), admit("d", minute(22)), // two queued fill max_queued
		admit("e", minute(20)), admit("e", minute(21)),
	}
	if strings.Join(got, " ") != "admitted cooldown admitted overlap cooldown duplicate" {
		t.Fatalf("outcomes = %v", got)
	}
	now := taskTestTime.Add(time.Hour)
	first, err := store.Claim(ctx, "boot", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim(ctx, "boot", now); err == nil {
		t.Fatal("claimed a second run of the same task while one is running")
	}
	if err := store.Finish(ctx, first.ID, "succeeded", "ok", nil, True, nil, now); err != nil {
		t.Fatal(err)
	}
	if second, err := store.Claim(ctx, "boot", now); err != nil || second.ID == first.ID {
		t.Fatalf("queued run did not start next: %+v, %v", second, err)
	}
}

func TestExclusiveCutoffAndMixedTriggers(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	cutoff := taskTestTime.Add(2 * time.Hour)
	source := strings.Replace(officeDefinition, `{"id":"timer","type":"timed_once","after":"1m"}`,
		`{"id":"now","type":"immediate"},{"id":"hourly","type":"interval","every":"1h"}`, 1)
	source = strings.Replace(source, `"schema_version": 1`, `"schema_version": 1,"stop":{"until":"`+cutoff.Format(time.RFC3339)+`"}`, 1)
	definition, err := ParseDefinition([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	on := Snapshot{"desk": {Available: true, Value: "on"}}
	task, err := store.Create(ctx, Creation{Definition: definition, OwnerID: "o", SessionID: "s", OperationKey: "mixed"}, taskTestTime, DefaultLateGrace, on)
	if err != nil || task.State != "active" {
		t.Fatalf("create = %+v, %v", task, err)
	}
	finishAll(t, store, taskTestTime)
	due, _ := store.Due(ctx, taskTestTime.Add(time.Hour), 10)
	if _, err := store.AdmitClock(ctx, due[0].ID, taskTestTime.Add(time.Hour), DefaultLateGrace, on); err != nil {
		t.Fatal(err)
	}
	// The run admitted at 1h is still queued when the cutoff passes: it
	// expires, and the occurrence due exactly at the cutoff is never planned.
	if err := store.ApplyCutoffs(ctx, cutoff); err != nil {
		t.Fatal(err)
	}
	current, _ := store.Task(ctx, task.ID)
	if got := outcomes(t, store, task.ID); got != "admitted admitted" || current.State != "completed" || current.StateReason != "cutoff" {
		t.Fatalf("outcomes %s, task %+v", got, current)
	}
	views, _ := store.Occurrences(ctx, task.ID, 10)
	if views[0].RunState != "expired" || views[1].RunState != "succeeded" {
		t.Fatalf("runs = %+v", views)
	}
	summary, _ := store.TaskSummary(ctx, task.ID)
	if summary.Cutoff == nil || !summary.Cutoff.Equal(cutoff) {
		t.Fatalf("summary cutoff = %v", summary.Cutoff)
	}
}

func TestRuntimeEventLoopChooseAndClimate(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	source := strings.Replace(motionTask, `"actions": [{"id":"on","type":"ha_service","service":"light.turn_on","targets":["light.office_desk_light"]}]`,
		`"actions":[{"id":"pick","type":"choose","choices":[
			{"condition":{"op":"trigger","value":"other"},"sequence":[{"id":"lamp","type":"ha_service","service":"light.turn_on","targets":["light.office_desk_light"]}]},
			{"condition":{"op":"trigger","value":"motion"},"sequence":[{"id":"warm","type":"ha_service","service":"climate.set_temperature","targets":["climate.office"],"parameters":{"temperature":69.8},"units":{"temperature":"°F"}}]}]}]`, 1)
	source = strings.Replace(source, `"triggers": [`, `"triggers": [{"id":"other","type":"ha_state_changed","entity_id":"binary_sensor.door"},`, 1)
	task := createDefinition(t, store, source, "climate", taskTestTime)
	home := newEventHome(map[string]string{"binary_sensor.office_motion": "off", "binary_sensor.office_occupancy": "on"})
	home.fakeHome.states["climate.office"] = EntityState{State: "heat", Attributes: map[string]any{"min_temp": 7.0, "max_temp": 30.0, "temperature": 18.0}}
	clock := &testClock{now: taskTestTime}
	runtime := newTestRuntime(t, store, home, clock)
	runtime.opts.Allow = Allowlist{Actions: []string{"light.turn_on", "climate.set_temperature"}, Entities: []string{"light.*", "climate.*"}}
	if err := runtime.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer runtime.Stop(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for !home.subscribed() {
		if time.Now().After(deadline) {
			t.Fatal("runtime did not subscribe to events")
		}
		time.Sleep(5 * time.Millisecond)
	}
	home.change("binary_sensor.office_motion", "on", "c1")
	for {
		views, _ := store.Occurrences(ctx, task.ID, 10)
		if len(views) == 1 && views[0].RunState == "succeeded" {
			run, err := store.RunDetail(ctx, views[0].RunID)
			if err != nil {
				t.Fatal(err)
			}
			var request stepRequest
			_ = json.Unmarshal(run.Attempts[0].Request, &request)
			if request.Data["temperature"] != 21.0 || !strings.Contains(string(run.Attempts[0].Observed), `"matches":true`) {
				t.Fatalf("climate attempt = %+v", run.Attempts[0])
			}
			if run.Trace[2].Kind != "branch" || run.Trace[2].Result != "choice 1" || run.Snapshot[TriggerKey].Value != "motion" {
				t.Fatalf("trace = %+v", run.Trace)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("event run did not succeed: %+v", views)
		}
		time.Sleep(5 * time.Millisecond)
	}

	// A requested temperature outside the device range is not dispatched.
	step := Step{ID: "hot", Type: "ha_service", Service: "climate.set_temperature", Targets: []string{"climate.office"},
		Parameters: map[string]any{"temperature": 95.0}, Units: map[string]string{"temperature": "°F"}}
	if _, err := runtime.serviceData(step); err == nil || !strings.Contains(err.Error(), "outside climate.office's range") {
		t.Fatalf("range check: %v", err)
	}
	home.unit = ""
	if _, err := runtime.serviceData(step); err == nil {
		t.Fatal("converted without knowing the Home Assistant unit")
	}
}

func TestMigrationFromVersionThreeKeepsHistory(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "tasks.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateTo(ctx, db, 3); err != nil {
		t.Fatal(err)
	}
	definition := strings.ReplaceAll(strings.Join(strings.Fields(officeDefinition), " "), "'", "''")
	_, err = db.ExecContext(ctx, `BEGIN;
		INSERT INTO tasks (id, state, current_revision, created_at, owner_id, created_as_draft, activated_at, state_changed_at)
			VALUES ('old', 'completed', 1, '2026-12-01T00:00:00.000000000Z', 'o', 0, '2026-12-01T00:00:00.000000000Z', '2026-12-01T00:01:00.000000000Z');
		INSERT INTO task_revisions (task_id, revision, definition, author_session, operation_key)
			VALUES ('old', 1, '`+definition+`', 's', 'k');
		INSERT INTO occurrences (task_id, revision, trigger_id, occurrence_key, due_at, expires_at, outcome, snapshot, decided_at)
			VALUES ('old', 1, 'timer', 'once', '2026-12-01T00:01:00.000000000Z', '2026-12-01T00:16:00.000000000Z', 'admitted', '{}', '2026-12-01T00:01:00.000000000Z');
		INSERT INTO runs (id, occurrence_id, state, outcome, completed_at) VALUES ('r1', 1, 'succeeded', 'ok', '2026-12-01T00:01:01.000000000Z');
		INSERT INTO step_attempts (run_id, step_id, attempt, started_at, request) VALUES ('r1', 'off', 1, '2026-12-01T00:01:00.000000000Z', '{}');
		COMMIT;`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()

	store := openTestStore(t, path)
	defer store.Close()
	views, err := store.Occurrences(ctx, "old", 10)
	if err != nil || len(views) != 1 || views[0].RunState != "succeeded" || views[0].ExpiresAt == nil {
		t.Fatalf("history after migration = %+v, %v", views, err)
	}
	if run, err := store.RunDetail(ctx, "r1"); err != nil || len(run.Attempts) != 1 {
		t.Fatalf("run after migration = %+v, %v", run, err)
	}
	// Revision history is backfilled from the task's creation.
	if history, err := store.Revisions(ctx, "old"); err != nil || len(history) != 1 || history[0].CreatedAt == nil || history[0].OwnerID != "o" {
		t.Fatalf("revision history after migration = %+v, %v", history, err)
	}
	// The rebuilt table accepts the new outcomes and keeps its constraints.
	if _, err := store.writer.ExecContext(ctx, `INSERT INTO occurrences (task_id, revision, trigger_id, occurrence_key, due_at, outcome, trigger_data)
		VALUES ('old', 1, 'timer', 'e1', '2026-12-02T00:00:00.000000000Z', 'cooldown', '{"to":"on"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.writer.ExecContext(ctx, `INSERT INTO occurrences (task_id, revision, trigger_id, occurrence_key, due_at, outcome)
		VALUES ('missing', 1, 'timer', 'e2', '2026-12-02T00:00:00.000000000Z', 'overlap')`); err == nil {
		t.Fatal("foreign keys were not restored after the migration")
	}
}

func TestPreviewChecksRecurringAndClimateTasks(t *testing.T) {
	ctx := t.Context()
	home := newEventHome(map[string]string{"binary_sensor.office_motion": "off", "binary_sensor.office_occupancy": "on", "light.office_desk_light": "off"})
	home.fakeHome.states["climate.office"] = EntityState{State: "heat", Attributes: map[string]any{"min_temp": 7.0, "max_temp": 30.0}}
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	clock := &testClock{now: taskTestTime}
	service, err := NewService(ServiceOptions{Store: store, Home: home, Now: clock.Now, SyncWait: 10 * time.Millisecond,
		Allow: Allowlist{Actions: []string{"light.turn_on", "climate.set_temperature"}, Entities: []string{"light.*", "climate.*"}}})
	if err != nil {
		t.Fatal(err)
	}

	preview := service.Preview(ctx, []byte(motionTask), "s", false)
	if !preview.OK || preview.NextOccurrence != nil || !strings.Contains(preview.Summary, "Waits for its trigger") ||
		!strings.Contains(strings.Join(preview.Warnings, " "), "toward the limit of 2 runs") {
		t.Fatalf("event preview = %+v", preview)
	}

	climate := strings.Replace(motionTask, `{"id":"on","type":"ha_service","service":"light.turn_on","targets":["light.office_desk_light"]}`,
		`{"id":"pick","type":"choose","choices":[{"condition":{"op":"trigger","value":"motion"},"sequence":[
			{"id":"heat","type":"ha_service","service":"climate.set_temperature","targets":["climate.office"],"parameters":{"temperature":95},"units":{"temperature":"°F"}},
			{"id":"lamp","type":"ha_service","service":"light.turn_on","targets":["light.nowhere"]}]}]}`, 1)
	preview = service.Preview(ctx, []byte(climate), "s", false)
	var paths []string
	for _, issue := range preview.Errors {
		paths = append(paths, issue.Path+": "+issue.Message)
	}
	got := strings.Join(paths, "\n")
	if preview.OK || !strings.Contains(got, "actions[0].choices[0].sequence[0].parameters: ") ||
		!strings.Contains(got, "actions[0].choices[0].sequence[1].targets[0]: light.nowhere") {
		t.Fatalf("climate preview errors:\n%s", got)
	}
	fixed := strings.Replace(climate, `"temperature":95`, `"temperature":70`, 1)
	fixed = strings.Replace(fixed, "light.nowhere", "light.office_desk_light", 1)
	if preview := service.Preview(ctx, []byte(fixed), "s", false); !preview.OK ||
		!strings.Contains(preview.Summary, "climate.set_temperature on climate.office temperature=70°F") {
		t.Fatalf("fixed preview = %+v", preview)
	}
	if !strings.Contains(strings.Join(service.Capabilities(t.Context()).Triggers, " "), "ha_state_changed") {
		t.Fatal("capabilities omit event triggers")
	}
}
