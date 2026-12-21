package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fakeHome is an in-memory state cache. Successful light calls move their
// targets to the intended state.
type fakeHome struct {
	mu      sync.Mutex
	synced  bool
	states  map[string]EntityState
	calls   []string
	err     error
	hold    chan struct{}
	entered chan struct{}
}

func newFakeHome(states map[string]string) *fakeHome {
	home := &fakeHome{synced: true, states: map[string]EntityState{}}
	for id, state := range states {
		home.set(id, state)
	}
	return home
}

func (h *fakeHome) set(id, state string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.states[id] = EntityState{State: state, Attributes: map[string]any{}, LastChanged: taskTestTime, LastUpdated: taskTestTime}
}

func (h *fakeHome) setSynced(synced bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.synced = synced
}

func (h *fakeHome) Entity(id string) (EntityState, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	state, ok := h.states[id]
	return state, ok
}

func (h *fakeHome) Synced() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.synced
}

func (h *fakeHome) CallService(ctx context.Context, service string, targets []string, _ map[string]any) error {
	h.mu.Lock()
	h.calls = append(h.calls, service+" "+strings.Join(targets, ","))
	hold, entered, err := h.hold, h.entered, h.err
	h.mu.Unlock()
	if entered != nil {
		entered <- struct{}{}
	}
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err != nil {
		return err
	}
	if intended, ok := intendedState(service); ok {
		for _, target := range targets {
			h.set(target, intended)
		}
	}
	return nil
}

func (h *fakeHome) callCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.calls)
}

var allowLights = Allowlist{Actions: []string{"light.turn_on", "light.turn_off"}, Entities: []string{"light.*"}}

func newTestRuntime(t *testing.T, store *Store, home Home, clock *testClock) *Runtime {
	t.Helper()
	runtime, err := NewRuntime(RuntimeOptions{
		Store: store, Home: home, Allow: allowLights, Now: clock.Now,
		Poll: 10 * time.Millisecond, Drain: 200 * time.Millisecond, SyncWait: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	return runtime
}

func waitRun(t *testing.T, store *Store, id string, states ...string) Run {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		run, err := store.Run(t.Context(), id)
		if err == nil {
			for _, state := range states {
				if run.State == state {
					return run
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s did not reach %v: %+v, %v", id, states, run, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func runTrace(t *testing.T, store *Store, id string) []TraceEntry {
	t.Helper()
	var raw sql.NullString
	if err := store.reader.QueryRowContext(t.Context(), `SELECT trace FROM runs WHERE id = ?`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var trace []TraceEntry
	if err := json.Unmarshal([]byte(raw.String), &trace); err != nil {
		t.Fatalf("trace %q: %v", raw.String, err)
	}
	return trace
}

func onlyRunID(t *testing.T, store *Store, taskID string) string {
	t.Helper()
	rows, err := store.reader.QueryContext(t.Context(), `
		SELECT r.id FROM runs r JOIN occurrences o ON o.id = r.occurrence_id WHERE o.task_id = ?`, taskID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if len(ids) != 1 {
		t.Fatalf("task %s has runs %v, want exactly one", taskID, ids)
	}
	return ids[0]
}

func TestRuntimeRunsDelayedTaskExactlyOnceAcrossRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "tasks.db")
	store := openTestStore(t, path)
	clock := &testClock{now: taskTestTime}
	home := newFakeHome(map[string]string{"light.office_desk_light": "on"})
	task, err := store.Create(ctx, sampleCreation(t, "delayed", false), clock.Now(), DefaultLateGrace, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Restart before the timer is due: nothing runs early.
	first := newTestRuntime(t, store, home, clock)
	if err := first.Start(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if err := first.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if home.callCount() != 0 {
		t.Fatal("task ran before it was due")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store = openTestStore(t, path)
	defer store.Close()
	clock.Advance(time.Minute)
	second := newTestRuntime(t, store, home, clock)
	if err := second.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer second.Stop(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for {
		current, err := store.Task(ctx, task.ID)
		if err == nil && current.State == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("task did not complete: %+v %v", current, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	run := waitRun(t, store, onlyRunID(t, store, task.ID), "succeeded")
	if run.Gate != True || run.Snapshot["desk"].Value != "on" || run.Snapshot["desk"].CapturedAt == nil {
		t.Fatalf("run snapshot: %+v %+v", run.Gate, run.Snapshot)
	}
	if home.callCount() != 1 {
		t.Fatalf("service calls = %v", home.calls)
	}
	if state, _ := home.Entity("light.office_desk_light"); state.State != "off" {
		t.Fatalf("light state = %q", state.State)
	}
	attempts, err := store.Attempts(ctx, run.ID)
	if err != nil || len(attempts) != 1 || !strings.Contains(string(attempts[0].Observed), `"matches":true`) {
		t.Fatalf("attempts = %+v, %v", attempts, err)
	}
	kinds := []string{}
	for _, entry := range runTrace(t, store, run.ID) {
		kinds = append(kinds, entry.Kind+":"+entry.Result)
	}
	if strings.Join(kinds, " ") != "trigger:timer gate:true dispatch:succeeded" {
		t.Fatalf("trace = %v", kinds)
	}
}

func TestRuntimeOutcomes(t *testing.T) {
	for _, test := range []struct {
		name       string
		allow      Allowlist
		callErr    error
		before     string
		state      string
		outcome    string
		taskState  string
		wantCalled bool
	}{
		{"gate recheck", allowLights, nil, "off", "skipped", "gate_recheck_false", "completed", false},
		{"rejected", allowLights, fmt.Errorf("%w: HTTP 400", ErrActionRejected), "on", "failed", "off: home assistant did not apply the action: HTTP 400", "completed", true},
		{"ambiguous", allowLights, errors.New("connection reset"), "on", "uncertain", "off: outcome uncertain: connection reset", "completed", true},
		{"narrowed allowlist", Allowlist{Actions: []string{"light.turn_on"}, Entities: []string{"light.*"}}, nil, "on", "failed", "off: action or target is outside the task allowlist: service light.turn_off", "blocked", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
			defer store.Close()
			clock := &testClock{now: taskTestTime}
			home := newFakeHome(map[string]string{"light.office_desk_light": "on"})
			home.err = test.callErr
			task, err := store.Create(ctx, sampleCreation(t, "outcome", true), clock.Now(), DefaultLateGrace,
				Snapshot{"desk": {Available: true, Value: "on"}})
			if err != nil {
				t.Fatal(err)
			}
			home.set("light.office_desk_light", test.before)
			runtime := newTestRuntime(t, store, home, clock)
			runtime.opts.Allow = test.allow
			run, err := store.Claim(ctx, runtime.BootID(), clock.Now())
			if err != nil {
				t.Fatal(err)
			}
			runtime.execute(ctx, run, false)
			finished, err := store.Run(ctx, run.ID)
			if err != nil || finished.State != test.state {
				t.Fatalf("run = %+v, %v", finished, err)
			}
			var outcome string
			_ = store.reader.QueryRowContext(ctx, `SELECT outcome FROM runs WHERE id = ?`, run.ID).Scan(&outcome)
			if outcome != test.outcome {
				t.Errorf("outcome = %q, want %q", outcome, test.outcome)
			}
			current, _ := store.Task(ctx, task.ID)
			if current.State != test.taskState {
				t.Errorf("task state = %q, want %q", current.State, test.taskState)
			}
			if (home.callCount() == 1) != test.wantCalled {
				t.Errorf("calls = %v", home.calls)
			}
		})
	}
}

func TestRuntimeMissedTimerDoesNotRun(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	clock := &testClock{now: taskTestTime}
	home := newFakeHome(map[string]string{"light.office_desk_light": "on"})
	task, err := store.Create(ctx, sampleCreation(t, "missed", false), clock.Now(), DefaultLateGrace, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The process was down from creation until after the grace window.
	clock.Advance(time.Minute + DefaultLateGrace + time.Second)
	runtime := newTestRuntime(t, store, home, clock)
	runtime.schedule(ctx)
	current, err := store.Task(ctx, task.ID)
	if err != nil || current.State != "completed" || current.StateReason != "missed" || home.callCount() != 0 {
		t.Fatalf("missed task: %+v, %v, calls %v", current, err, home.calls)
	}
}

func TestSchedulerWaitsForCacheSyncWithinGrace(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	clock := &testClock{now: taskTestTime}
	home := newFakeHome(map[string]string{"light.office_desk_light": "on"})
	home.setSynced(false)
	task, err := store.Create(ctx, sampleCreation(t, "sync", false), clock.Now(), DefaultLateGrace, nil)
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Minute)
	runtime := newTestRuntime(t, store, home, clock)
	runtime.schedule(ctx)
	if due, _ := store.Due(ctx, clock.Now(), 10); len(due) != 1 {
		t.Fatalf("gated occurrence admitted against a stale cache: %+v", due)
	}
	home.setSynced(true)
	runtime.schedule(ctx)
	if current, _ := store.Task(ctx, task.ID); current.State != "draining" {
		t.Fatalf("task state after sync = %q", current.State)
	}
}

func twoStepCreation(t *testing.T) Creation {
	t.Helper()
	request := sampleCreation(t, "two", true)
	request.Definition.Actions = append(request.Definition.Actions,
		Step{ID: "lamp", Type: "ha_service", Service: "light.turn_on", Targets: []string{"light.office_lamp"}})
	return request
}

func TestCancellationStopsRunBetweenSteps(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	clock := &testClock{now: taskTestTime}
	home := newFakeHome(map[string]string{"light.office_desk_light": "on", "light.office_lamp": "off"})
	home.hold, home.entered = make(chan struct{}), make(chan struct{}, 4)
	task, err := store.Create(ctx, twoStepCreation(t), clock.Now(), DefaultLateGrace, Snapshot{"desk": {Available: true, Value: "on"}})
	if err != nil {
		t.Fatal(err)
	}
	runtime := newTestRuntime(t, store, home, clock)
	if err := runtime.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer runtime.Stop(ctx)
	<-home.entered
	if err := store.Cancel(ctx, task.ID, clock.Now()); err != nil {
		t.Fatal(err)
	}
	close(home.hold)
	run := waitRun(t, store, onlyRunID(t, store, task.ID), "cancelled")
	if home.callCount() != 1 {
		t.Fatalf("second step dispatched after cancellation: %v", home.calls)
	}
	if state, _ := home.Entity("light.office_desk_light"); state.State != "off" {
		t.Fatal("the call already sent before cancellation should keep its effect")
	}
	if trace := runTrace(t, store, run.ID); trace[len(trace)-1].Result != "cancelled" {
		t.Fatalf("trace = %+v", trace)
	}
}

func TestShutdownAbandonsWorkToRecovery(t *testing.T) {
	for _, test := range []struct {
		name      string
		applied   bool
		state     string
		wantCalls int
	}{
		{"device confirms step", true, "succeeded", 2},
		{"device disagrees", false, "uncertain", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "tasks.db")
			store := openTestStore(t, path)
			clock := &testClock{now: taskTestTime}
			home := newFakeHome(map[string]string{"light.office_desk_light": "on", "light.office_lamp": "off"})
			home.hold, home.entered = make(chan struct{}), make(chan struct{}, 4)
			task, err := store.Create(ctx, twoStepCreation(t), clock.Now(), DefaultLateGrace, Snapshot{"desk": {Available: true, Value: "on"}})
			if err != nil {
				t.Fatal(err)
			}
			first := newTestRuntime(t, store, home, clock)
			if err := first.Start(ctx); err != nil {
				t.Fatal(err)
			}
			<-home.entered
			// The drain period passes while the first call is in flight.
			if err := first.Stop(ctx); err != nil {
				t.Fatal(err)
			}
			runID := onlyRunID(t, store, task.ID)
			if run, _ := store.Run(ctx, runID); run.State != "running" {
				t.Fatalf("abandoned run state = %q", run.State)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}

			if test.applied {
				home.set("light.office_desk_light", "off")
			}
			home.mu.Lock()
			home.hold, home.entered = nil, nil
			home.mu.Unlock()
			store = openTestStore(t, path)
			defer store.Close()
			second := newTestRuntime(t, store, home, clock)
			if err := second.Start(ctx); err != nil {
				t.Fatal(err)
			}
			defer second.Stop(ctx)
			waitRun(t, store, runID, test.state)
			if home.callCount() != test.wantCalls {
				t.Fatalf("calls = %v, want %d", home.calls, test.wantCalls)
			}
			trace := runTrace(t, store, runID)
			// The journal keeps the original trigger and gate entries; the
			// resume marker sits where the replay ended.
			if test.applied && (trace[0].Kind != "trigger" || trace[2].Kind != "resume" || trace[3].Detail != "verified from device state after restart") {
				t.Fatalf("resumed trace = %+v", trace)
			}
			if !test.applied && trace[0].Kind != "reconcile" {
				t.Fatalf("uncertain trace = %+v", trace)
			}
		})
	}
}

func TestCaptureMarksUnverifiableValues(t *testing.T) {
	home := newFakeHome(map[string]string{"sensor.temp": "21.5", "light.desk": "unavailable", "binary_sensor.door": "on"})
	home.states["climate.office"] = EntityState{State: "heat", Attributes: map[string]any{"current_temperature": 18.0}}
	home.states["sensor.humidity"] = EntityState{State: "40", Attributes: map[string]any{"unit_of_measurement": "%"}}
	inputs := []Input{
		{ID: "temp", Type: "ha_state", EntityID: "sensor.temp", ValueType: "number"},
		{ID: "desk", Type: "ha_state", EntityID: "light.desk", ValueType: "string"},
		{ID: "door", Type: "ha_state", EntityID: "binary_sensor.door", ValueType: "boolean"},
		{ID: "current", Type: "ha_attribute", EntityID: "climate.office", Attribute: "current_temperature", ValueType: "number"},
		{ID: "gone", Type: "ha_state", EntityID: "sensor.gone", ValueType: "string"},
		{ID: "wrong_unit", Type: "ha_state", EntityID: "sensor.humidity", ValueType: "number", Unit: "°C"},
		{ID: "not_number", Type: "ha_state", EntityID: "light.desk", ValueType: "number"},
	}
	snapshot := Capture(home, inputs, taskTestTime)
	for id, want := range map[string]any{"temp": 21.5, "door": true, "current": 18.0} {
		if got := snapshot[id]; !got.Available || got.Value != want {
			t.Errorf("%s = %+v, want %v", id, got, want)
		}
	}
	for id, reason := range map[string]string{"desk": "unavailable", "gone": "missing", "wrong_unit": "unit_mismatch", "not_number": "unavailable"} {
		if got := snapshot[id]; got.Available || got.Reason != reason {
			t.Errorf("%s = %+v, want reason %s", id, got, reason)
		}
	}
	home.setSynced(false)
	if got := Capture(home, inputs, taskTestTime)["temp"]; got.Available || got.Reason != "stale" {
		t.Errorf("unsynced cache = %+v", got)
	}
}

func TestAllowlist(t *testing.T) {
	allow := Allowlist{Actions: []string{"light.turn_off"}, Entities: []string{"light.*", "switch.porch"}}
	if err := allow.Check("light.turn_off", []string{"light.desk", "switch.porch"}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ service, target string }{
		{"light.turn_on", "light.desk"}, {"light.turn_off", "switch.garage"}, {"light.turn_off", "lightx.desk"},
	} {
		if err := allow.Check(test.service, []string{test.target}); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("%s %s allowed", test.service, test.target)
		}
	}
}

// A restore stops the runtime and starts it again. The second start must
// claim under a new boot ID, or recovery would not treat runs the first one
// abandoned as interrupted.
func TestRuntimeRestartUsesANewBootID(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	runtime := newTestRuntime(t, store, newFakeHome(nil), &testClock{now: taskTestTime})
	first := runtime.BootID()
	if err := runtime.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if runtime.BootID() != first {
		t.Fatal("the first start keeps the boot ID it was made with")
	}
	if err := runtime.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer runtime.Stop(t.Context())
	if runtime.BootID() == first {
		t.Fatal("a restart must claim under a new boot ID")
	}
}
