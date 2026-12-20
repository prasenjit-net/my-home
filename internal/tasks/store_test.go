package tasks

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var taskTestTime = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

func sampleCreation(t *testing.T, key string, immediate bool) Creation {
	t.Helper()
	source := officeDefinition
	if immediate {
		source = strings.Replace(source, `"type":"timed_once","after":"1m"`, `"type":"immediate"`, 1)
	}
	definition, err := ParseDefinition([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	return Creation{Definition: definition, OwnerID: "owner", SessionID: "session", OperationKey: key}
}

func openTestStore(t *testing.T, path string) *Store {
	t.Helper()
	store, err := OpenStore(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestImmediateCreationIsDurableAndIdempotent(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "tasks.db")
	store := openTestStore(t, path)
	request := sampleCreation(t, "one", true)
	on := Snapshot{"desk": {Available: true, Value: "on"}}
	task, err := store.Create(ctx, request, taskTestTime, DefaultLateGrace, on)
	if err != nil || task.State != "draining" {
		t.Fatalf("create: %+v, %v", task, err)
	}
	repeat, err := store.Create(ctx, request, taskTestTime.Add(time.Minute), DefaultLateGrace, nil)
	if err != nil || repeat.ID != task.ID {
		t.Fatalf("duplicate creation: %+v, %v", repeat, err)
	}
	changed := request
	changed.Draft = true
	if _, err := store.Create(ctx, changed, taskTestTime, DefaultLateGrace, on); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("operation conflict: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = openTestStore(t, path)
	defer store.Close()
	run, err := store.Claim(ctx, "boot-1", taskTestTime.Add(time.Hour))
	if err != nil || run.TaskID != task.ID || run.Revision != 1 {
		t.Fatalf("claim after reopen: %+v, %v", run, err)
	}
	if _, err := store.Claim(ctx, "boot-1", taskTestTime); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("repeat created another run: %v", err)
	}
	if err := store.Finish(ctx, run.ID, "succeeded", "light command acknowledged", on, True, nil, taskTestTime.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	final, err := store.Task(ctx, task.ID)
	if err != nil || final.State != "completed" || final.StateReason != "once" {
		t.Fatalf("task completion: %+v, %v", final, err)
	}
}

func TestTimedAdmissionRecordsGateAndLateOutcomes(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	off := Snapshot{"desk": {Available: true, Value: "off"}}
	cases := []struct {
		key     string
		now     time.Time
		values  Snapshot
		outcome string
	}{
		{"false", taskTestTime.Add(time.Minute), off, "gate_false"},
		{"missing", taskTestTime.Add(time.Minute), nil, "gate_indeterminate"},
		{"missed", taskTestTime.Add(17 * time.Minute), off, "missed"},
	}
	for _, tt := range cases {
		task, err := store.Create(ctx, sampleCreation(t, tt.key, false), taskTestTime, DefaultLateGrace, nil)
		if err != nil {
			t.Fatal(err)
		}
		due, err := store.Due(ctx, tt.now, 10)
		if err != nil || len(due) != 1 {
			t.Fatalf("due occurrences: %+v, %v", due, err)
		}
		result, err := store.Admit(ctx, due[0].ID, tt.now, tt.values)
		if err != nil || result.Outcome != tt.outcome || result.RunID != "" {
			t.Fatalf("admission: %+v, %v", result, err)
		}
		task, err = store.Task(ctx, task.ID)
		if err != nil || task.State != "completed" || task.StateReason != tt.outcome {
			t.Fatalf("finished task: %+v, %v", task, err)
		}
	}
}

func TestSuppressedOccurrenceLeavesOnceBudgetAvailable(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	request := sampleCreation(t, "mixed", true)
	request.Definition.Triggers = append(request.Definition.Triggers,
		Trigger{ID: "later", Type: "timed_once", After: "1m"},
		Trigger{ID: "last", Type: "timed_once", After: "2m"})
	task, err := store.Create(ctx, request, taskTestTime, DefaultLateGrace, nil)
	if err != nil || task.State != "active" {
		t.Fatalf("create with indeterminate immediate occurrence: %+v, %v", task, err)
	}
	now := taskTestTime.Add(2 * time.Minute)
	due, err := store.Due(ctx, now, 10)
	if err != nil || len(due) != 2 {
		t.Fatalf("due occurrences: %+v, %v", due, err)
	}
	on := Snapshot{"desk": {Available: true, Value: "on"}}
	first, err := store.Admit(ctx, due[0].ID, now, on)
	if err != nil || first.Outcome != "admitted" || first.RunID == "" {
		t.Fatalf("first eligible occurrence: %+v, %v", first, err)
	}
	last, err := store.Admit(ctx, due[1].ID, now, on)
	if err != nil || last.Outcome != "after_stop" || last.RunID != "" {
		t.Fatalf("once budget exhausted: %+v, %v", last, err)
	}
}

func TestRecoveryRequeuesUnstartedRunsWithinGrace(t *testing.T) {
	for _, test := range []struct {
		name  string
		delay time.Duration
		state string
	}{
		{"at deadline", DefaultLateGrace, "queued"},
		{"past deadline", DefaultLateGrace + time.Nanosecond, "expired"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
			defer store.Close()
			if _, err := store.Create(ctx, sampleCreation(t, "restart", false), taskTestTime, DefaultLateGrace, nil); err != nil {
				t.Fatal(err)
			}
			now := taskTestTime.Add(time.Minute)
			due, err := store.Due(ctx, now, 10)
			if err != nil || len(due) != 1 {
				t.Fatalf("due occurrences: %+v, %v", due, err)
			}
			on := Snapshot{"desk": {Available: true, Value: "on"}}
			if _, err := store.Admit(ctx, due[0].ID, now, on); err != nil {
				t.Fatal(err)
			}
			run, err := store.Claim(ctx, "old-boot", now)
			if err != nil {
				t.Fatal(err)
			}
			pending, err := store.Recover(ctx, "new-boot", now.Add(test.delay))
			if err != nil || len(pending) != 0 {
				t.Fatalf("unexpected unresolved attempts: %v, %v", pending, err)
			}
			recovered, err := store.Run(ctx, run.ID)
			if err != nil || recovered.State != test.state {
				t.Fatalf("recovery state: %+v, %v", recovered, err)
			}
		})
	}
}

func TestAdmissionIsAtomicAndRecoveryPreservesAttempts(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "tasks.db")
	store := openTestStore(t, path)
	on := Snapshot{"desk": {Available: true, Value: "on"}}
	request := sampleCreation(t, "run", false)
	task, err := store.Create(ctx, request, taskTestTime, DefaultLateGrace, nil)
	if err != nil {
		t.Fatal(err)
	}
	now := taskTestTime.Add(time.Minute)
	due, err := store.Due(ctx, now, 2)
	if err != nil || len(due) != 1 {
		t.Fatalf("due = %+v, %v", due, err)
	}
	ids := make(chan string, 8)
	var workers sync.WaitGroup
	for range cap(ids) {
		workers.Go(func() {
			result, err := store.Admit(ctx, due[0].ID, now, on)
			if err != nil || result.Outcome != "admitted" || result.RunID == "" {
				t.Errorf("concurrent admission: %+v, %v", result, err)
			}
			ids <- result.RunID
		})
	}
	workers.Wait()
	close(ids)
	run, err := store.Claim(ctx, "old-boot", now)
	if err != nil || run.TaskID != task.ID {
		t.Fatalf("claim: %+v, %v", run, err)
	}
	for id := range ids {
		if id != run.ID {
			t.Fatalf("duplicate run IDs: %q and %q", id, run.ID)
		}
	}
	step := StepAttempt{StepID: "off", Number: 1, Request: []byte(`{"service":"light.turn_off"}`)}
	if err := store.StartStep(ctx, run.ID, step, now); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = openTestStore(t, path)
	defer store.Close()
	pending, err := store.Recover(ctx, "new-boot", now.Add(time.Second))
	if err != nil || len(pending) != 1 || pending[0] != run.ID {
		t.Fatalf("recovery: %+v, %v", pending, err)
	}
	recovered, err := store.Run(ctx, run.ID)
	if err != nil || recovered.State != "interrupted" {
		t.Fatalf("recovery state: %+v, %v", recovered, err)
	}
	attempts, err := store.Attempts(ctx, run.ID)
	if err != nil || len(attempts) != 1 || len(attempts[0].Result) != 0 {
		t.Fatalf("unresolved attempt lost: %+v, %v", attempts, err)
	}
	if _, err := store.Claim(ctx, "new-boot", now); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("ambiguous dispatch must not automatically requeue: %v", err)
	}
}

func TestCancelBlocksFurtherSteps(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	task, err := store.Create(ctx, sampleCreation(t, "cancel", true), taskTestTime, DefaultLateGrace,
		Snapshot{"desk": {Available: true, Value: "on"}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.Claim(ctx, "boot", taskTestTime)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Cancel(ctx, task.ID, taskTestTime); err != nil {
		t.Fatal(err)
	}
	if err := store.StartStep(ctx, run.ID, StepAttempt{StepID: "off", Number: 1, Request: []byte("{}")}, taskTestTime); !errors.Is(err, ErrTaskState) {
		t.Fatalf("cancelled run accepted a new step: %v", err)
	}
}

func TestStoreRejectsNewerSchema(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "tasks.db")
	store := openTestStore(t, path)
	if _, err := store.writer.ExecContext(ctx, "INSERT INTO schema_migrations (version) VALUES (99)"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if newer, err := OpenStore(ctx, path); err == nil {
		newer.Close()
		t.Fatal("opened newer schema")
	} else if !strings.Contains(err.Error(), "newer than this binary") {
		t.Fatalf("wrong schema error: %v", err)
	}
}
