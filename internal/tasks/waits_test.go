package tasks

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	turnOff = `{"id":"off","type":"ha_service","service":"light.turn_off","targets":["light.office_desk_light"]}`
	turnOn  = `{"id":"on","type":"ha_service","service":"light.turn_on","targets":["light.office_desk_light"]}`
)

// waitTask runs actions once, immediately, with the door and desk as inputs.
func waitTask(actions string) string {
	return `{"schema_version":1,"name":"Wait test","triggers":[{"id":"now","type":"immediate"}],
	"inputs":[{"id":"door","type":"ha_state","entity_id":"binary_sensor.office_door","value_type":"string"},
		{"id":"desk","type":"ha_state","entity_id":"light.office_desk_light","value_type":"string"}],
	"actions":` + actions + `}`
}

func traceKinds(trace []TraceEntry) string {
	parts := make([]string, 0, len(trace))
	for _, entry := range trace {
		text := entry.Kind + ":" + entry.Result
		if entry.StepID != "" {
			text = entry.StepID + "/" + text
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, " ")
}

func homeCalls(home *fakeHome) []string {
	home.mu.Lock()
	defer home.mu.Unlock()
	return append([]string(nil), home.calls...)
}

func TestWaitAndRepeatValidation(t *testing.T) {
	nested := `{"id":"outer","type":"repeat","count":20,"sequence":[{"id":"inner","type":"repeat","count":20,"sequence":[` + turnOff + `]}]}`
	for name, test := range map[string]struct{ actions, want string }{
		"short delay":         {`[{"id":"d","type":"delay","duration":"10ms"}]`, "actions[0].duration"},
		"long delay":          {`[{"id":"d","type":"delay","duration":"25h"}]`, "actions[0].duration"},
		"delay with targets":  {`[{"id":"d","type":"delay","duration":"1m","targets":["light.x"]}]`, "delay accepts only duration"},
		"wait without input":  {`[{"id":"w","type":"wait_for","condition":{"op":"trigger","value":"now"},"timeout":"1m"}]`, "actions[0].condition"},
		"wait without limit":  {`[{"id":"w","type":"wait_for","condition":{"op":"eq","input":"door","value":"closed"}}]`, "actions[0].timeout"},
		"bad on_timeout":      {`[{"id":"w","type":"wait_for","condition":{"op":"eq","input":"door","value":"closed"},"timeout":"1m","on_timeout":"retry"}]`, "actions[0].on_timeout"},
		"unknown wait input":  {`[{"id":"w","type":"wait_for","condition":{"op":"eq","input":"window","value":"closed"},"timeout":"1m"}]`, "actions[0].condition"},
		"repeat count":        {`[{"id":"r","type":"repeat","count":21,"sequence":[` + turnOff + `]}]`, "actions[0].count"},
		"empty repeat":        {`[{"id":"r","type":"repeat","count":2}]`, "actions[0].sequence"},
		"duplicate in repeat": {`[` + turnOff + `,{"id":"r","type":"repeat","count":2,"sequence":[` + turnOff + `]}]`, "actions[1].sequence[0].id"},
		"duration on service": {`[{"id":"off","type":"ha_service","service":"light.turn_off","targets":["light.office_desk_light"],"duration":"1m"}]`, "ha_service does not accept duration"},
		"expanded limit":      {`[` + nested + `]`, "more than 256 steps"},
	} {
		if _, err := ParseDefinition([]byte(waitTask(test.actions))); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error = %v, want %q", name, err, test.want)
		}
	}
	valid := waitTask(`[` + turnOff + `,{"id":"pause","type":"delay","duration":"10m"},{"id":"fresh","type":"refresh"},
		{"id":"closed","type":"wait_for","condition":{"op":"eq","input":"door","value":"closed"},"timeout":"30m","on_timeout":"continue"},
		{"id":"blink","type":"repeat","count":3,"until":{"op":"eq","input":"desk","value":"on"},"sequence":[` + turnOn + `]}]`)
	definition, err := ParseDefinition([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	summary := Summarize(definition, nil, false)
	for _, want := range []string{"wait 10m", "reread inputs", "wait until door eq \"closed\" (up to 30m, then continue)", "3 times: light.turn_on"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary %q lacks %q", summary, want)
		}
	}
}

func TestDelaySurvivesRestartWithoutResending(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	home := newFakeHome(map[string]string{"light.office_desk_light": "on", "binary_sensor.office_door": "open"})
	clock := &testClock{now: taskTestTime}
	task := createDefinition(t, store, waitTask(`[`+turnOff+`,{"id":"pause","type":"delay","duration":"10m"},`+turnOn+`]`), "delay", clock.Now())
	runID := onlyRunID(t, store, task.ID)

	first := newTestRuntime(t, store, home, clock)
	if err := first.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitRun(t, store, runID, "waiting")
	detail, _ := store.RunDetail(ctx, runID)
	if detail.ResumeAt == nil || !detail.ResumeAt.Equal(taskTestTime.Add(10*time.Minute)) {
		t.Fatalf("resume at = %v", detail.ResumeAt)
	}
	// A waiting run holds no worker but still counts as outstanding work.
	if summary, _ := store.TaskSummary(ctx, task.ID); summary.Outstanding != 1 || summary.State != "draining" {
		t.Fatalf("summary while waiting = %+v", summary)
	}
	if err := first.Stop(ctx); err != nil {
		t.Fatal(err)
	}

	clock.Advance(5 * time.Minute)
	second := newTestRuntime(t, store, home, clock)
	if err := second.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer second.Stop(ctx)
	time.Sleep(60 * time.Millisecond)
	if run, _ := store.Run(ctx, runID); run.State != "waiting" || len(homeCalls(home)) != 1 {
		t.Fatalf("the restart reset or ended the wait: %+v, calls %v", run, homeCalls(home))
	}
	clock.Advance(6 * time.Minute)
	second.Wake()
	waitRun(t, store, runID, "succeeded")
	calls := homeCalls(home)
	if len(calls) != 2 || !strings.HasPrefix(calls[0], "light.turn_off") || !strings.HasPrefix(calls[1], "light.turn_on") {
		t.Fatalf("calls = %v", calls)
	}
	if got := traceKinds(runTrace(t, store, runID)); got != "trigger:now off/dispatch:succeeded pause/delay:waiting pause/delay:elapsed on/dispatch:succeeded" {
		t.Fatalf("trace = %s", got)
	}
	if current, _ := store.Task(ctx, task.ID); current.State != "completed" {
		t.Fatalf("task = %+v", current)
	}
}

func TestWaitForWakesOnStateChange(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	home := newEventHome(map[string]string{"light.office_desk_light": "on", "binary_sensor.office_door": "open"})
	clock := &testClock{now: taskTestTime}
	task := createDefinition(t, store, waitTask(`[{"id":"closed","type":"wait_for","condition":{"op":"eq","input":"door","value":"closed"},"timeout":"30m"},`+turnOff+`]`), "wait", clock.Now())
	runID := onlyRunID(t, store, task.ID)
	runtime := newTestRuntime(t, store, home, clock)
	if err := runtime.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer runtime.Stop(ctx)
	waitRun(t, store, runID, "waiting")

	// The clock never moves, so only the state change can wake the run. The
	// event loop learns of the wait asynchronously: repeat the change until
	// it is seen.
	deadline := time.Now().Add(5 * time.Second)
	for {
		home.change("binary_sensor.office_door", "closed", "c")
		time.Sleep(50 * time.Millisecond)
		if run, _ := store.Run(ctx, runID); run.State != "waiting" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the state change did not wake the waiting run")
		}
		home.change("binary_sensor.office_door", "open", "o")
	}
	waitRun(t, store, runID, "succeeded")
	trace := runTrace(t, store, runID)
	if got := traceKinds(trace); got != "trigger:now closed/wait:waiting closed/wait:satisfied off/dispatch:succeeded" || trace[2].Detail != "door=closed" {
		t.Fatalf("trace = %s (%+v)", got, trace)
	}
}

func TestWaitForTimeoutPolicies(t *testing.T) {
	for policy, want := range map[string]struct {
		state, outcome string
		calls          int
	}{
		"stop":     {"succeeded", "stopped at closed: wait timed out after 0 action(s)", 0},
		"fail":     {"failed", "closed: wait timed out", 0},
		"continue": {"succeeded", "1 action(s) acknowledged", 1},
	} {
		t.Run(policy, func(t *testing.T) {
			ctx := t.Context()
			store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
			defer store.Close()
			home := newFakeHome(map[string]string{"light.office_desk_light": "on", "binary_sensor.office_door": "open"})
			clock := &testClock{now: taskTestTime}
			task := createDefinition(t, store, waitTask(`[{"id":"closed","type":"wait_for","condition":{"op":"eq","input":"door","value":"closed"},"timeout":"30m","on_timeout":"`+policy+`"},`+turnOff+`]`), "timeout", clock.Now())
			runID := onlyRunID(t, store, task.ID)
			runtime := newTestRuntime(t, store, home, clock)
			if err := runtime.Start(ctx); err != nil {
				t.Fatal(err)
			}
			defer runtime.Stop(ctx)
			waitRun(t, store, runID, "waiting")
			// Rechecks without a change find the condition still false.
			clock.Advance(time.Minute)
			runtime.Wake()
			time.Sleep(50 * time.Millisecond)
			waitRun(t, store, runID, "waiting")
			clock.Advance(30 * time.Minute)
			runtime.Wake()
			waitRun(t, store, runID, want.state)
			detail, _ := store.RunDetail(ctx, runID)
			if detail.Outcome != want.outcome || len(homeCalls(home)) != want.calls {
				t.Fatalf("outcome %q, calls %v", detail.Outcome, homeCalls(home))
			}
		})
	}
}

func TestRepeatResumesMidIterationAfterRestart(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	home := newFakeHome(map[string]string{"light.office_desk_light": "on", "binary_sensor.office_door": "open"})
	clock := &testClock{now: taskTestTime}
	actions := `[{"id":"blink","type":"repeat","count":3,"until":{"op":"eq","input":"door","value":"closed"},
		"sequence":[` + turnOff + `,{"id":"gap","type":"delay","duration":"1m"},` + turnOn + `]}]`
	task := createDefinition(t, store, waitTask(actions), "repeat", clock.Now())
	runID := onlyRunID(t, store, task.ID)

	first := newTestRuntime(t, store, home, clock)
	if err := first.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitRun(t, store, runID, "waiting")
	clock.Advance(time.Minute)
	first.Wake()
	// Iteration 1 finishes, until reads the door open, and iteration 2 waits.
	deadline := time.Now().Add(5 * time.Second)
	for len(homeCalls(home)) < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("second iteration did not start: %v", homeCalls(home))
		}
		time.Sleep(5 * time.Millisecond)
	}
	waitRun(t, store, runID, "waiting")
	if err := first.Stop(ctx); err != nil {
		t.Fatal(err)
	}

	home.set("binary_sensor.office_door", "closed")
	clock.Advance(time.Minute)
	second := newTestRuntime(t, store, home, clock)
	if err := second.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer second.Stop(ctx)
	waitRun(t, store, runID, "succeeded")

	calls := homeCalls(home)
	if len(calls) != 4 || !strings.HasPrefix(calls[2], "light.turn_off") || !strings.HasPrefix(calls[3], "light.turn_on") {
		t.Fatalf("calls = %v", calls)
	}
	attempts, _ := store.Attempts(ctx, runID)
	var ids []string
	for _, attempt := range attempts {
		ids = append(ids, attempt.StepID)
	}
	if strings.Join(ids, " ") != "off#1 on#1 off#2 on#2" {
		t.Fatalf("attempts = %v", ids)
	}
	want := "trigger:now blink/repeat:iteration 1 of 3 off#1/dispatch:succeeded gap#1/delay:waiting gap#1/delay:elapsed on#1/dispatch:succeeded blink/until:false " +
		"blink/repeat:iteration 2 of 3 off#2/dispatch:succeeded gap#2/delay:waiting gap#2/delay:elapsed on#2/dispatch:succeeded blink/until:true"
	if got := traceKinds(runTrace(t, store, runID)); got != want {
		t.Fatalf("trace =\n%s\nwant\n%s", got, want)
	}
}

func TestWaitingRunsFollowTaskState(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	home := newFakeHome(map[string]string{"light.office_desk_light": "on", "binary_sensor.office_door": "open"})
	clock := &testClock{now: taskTestTime}
	source := waitTask(`[` + turnOff + `,{"id":"pause","type":"delay","duration":"10m"},` + turnOn + `]`)
	paused := createDefinition(t, store, source, "paused", clock.Now())
	cancelled := createDefinition(t, store, strings.Replace(source, "Wait test", "Cancelled", 1), "cancelled", clock.Now())
	pausedRun, cancelledRun := onlyRunID(t, store, paused.ID), onlyRunID(t, store, cancelled.ID)
	runtime := newTestRuntime(t, store, home, clock)
	if err := runtime.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer runtime.Stop(ctx)
	waitRun(t, store, pausedRun, "waiting")
	waitRun(t, store, cancelledRun, "waiting")

	// Draining tasks cannot be paused; put the task back to active as a
	// recurring task would be, then pause it.
	if _, err := store.writer.ExecContext(ctx, `UPDATE tasks SET state = 'active' WHERE id = ?`, paused.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Pause(ctx, paused.ID, clock.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.Cancel(ctx, cancelled.ID, clock.Now()); err != nil {
		t.Fatal(err)
	}
	detail, _ := store.RunDetail(ctx, cancelledRun)
	if detail.State != "cancelled" || detail.Outcome != "cancelled while waiting" {
		t.Fatalf("cancelled run = %+v", detail)
	}
	clock.Advance(11 * time.Minute)
	runtime.Wake()
	time.Sleep(60 * time.Millisecond)
	if run, _ := store.Run(ctx, pausedRun); run.State != "waiting" {
		t.Fatalf("a paused task's run resumed: %+v", run)
	}
	if err := store.Resume(ctx, paused.ID, clock.Now()); err != nil {
		t.Fatal(err)
	}
	runtime.Wake()
	waitRun(t, store, pausedRun, "succeeded")
	if calls := homeCalls(home); len(calls) != 3 {
		t.Fatalf("calls = %v", calls)
	}
}

func TestCrashDuringWaitCheckKeepsDeadline(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	home := newFakeHome(map[string]string{"light.office_desk_light": "on", "binary_sensor.office_door": "open"})
	clock := &testClock{now: taskTestTime}
	task := createDefinition(t, store, waitTask(`[`+turnOff+`,{"id":"pause","type":"delay","duration":"10m"},`+turnOn+`]`), "crash", clock.Now())
	runID := onlyRunID(t, store, task.ID)
	first := newTestRuntime(t, store, home, clock)
	if err := first.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitRun(t, store, runID, "waiting")
	if err := first.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	// The process died while a worker had the run claimed for a recheck.
	if _, err := store.writer.ExecContext(ctx, `UPDATE runs SET state = 'running', claimed_by = 'dead', resume_at = NULL WHERE id = ?`, runID); err != nil {
		t.Fatal(err)
	}

	clock.Advance(2 * time.Minute)
	second := newTestRuntime(t, store, home, clock)
	if err := second.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer second.Stop(ctx)
	waitRun(t, store, runID, "waiting")
	detail, _ := store.RunDetail(ctx, runID)
	if detail.ResumeAt == nil || !detail.ResumeAt.Equal(taskTestTime.Add(10*time.Minute)) || len(homeCalls(home)) != 1 {
		t.Fatalf("recovered wait: resume at %v, calls %v", detail.ResumeAt, homeCalls(home))
	}
	clock.Advance(9 * time.Minute)
	second.Wake()
	waitRun(t, store, runID, "succeeded")
	if got := traceKinds(runTrace(t, store, runID)); !strings.Contains(got, "resume:interrupted") || strings.Count(got, "off/dispatch") != 1 {
		t.Fatalf("trace = %s", got)
	}
}

func TestDryRunReportsWaitsAndRepeats(t *testing.T) {
	home := newFakeHome(map[string]string{"light.office_desk_light": "on", "binary_sensor.office_door": "open"})
	definition := mustParse(t, waitTask(`[`+turnOff+`,{"id":"pause","type":"delay","duration":"10m"},
		{"id":"closed","type":"wait_for","condition":{"op":"eq","input":"door","value":"closed"},"timeout":"30m"},
		{"id":"blink","type":"repeat","count":3,"sequence":[`+turnOn+`]}]`))
	clock := &testClock{now: taskTestTime}
	result := DryRun(home, allowLights, definition, "", clock.Now)
	if len(result.Calls) != 2 || result.Calls[1].StepID != "on#1" || result.Calls[1].Times != 3 || result.Calls[0].Times != 0 {
		t.Fatalf("calls = %+v", result.Calls)
	}
	if got := traceKinds(result.Trace); !strings.Contains(got, "pause/delay:would_wait closed/wait:would_wait blink/repeat:×3") {
		t.Fatalf("trace = %s", got)
	}
	if calls := homeCalls(home); len(calls) != 0 {
		t.Fatalf("dry run called %v", calls)
	}
}
