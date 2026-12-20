package tasks

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hourlyTask runs hourly and once at a fixed time, turning the desk light off.
func hourlyTask(at time.Time, stop string) string {
	source := strings.Replace(officeDefinition, `{"id":"timer","type":"timed_once","after":"1m"}`,
		`{"id":"hourly","type":"interval","every":"1h"},{"id":"evening","type":"timed_once","at":"`+at.Format(time.RFC3339)+`"}`, 1)
	return strings.Replace(source, `"schema_version": 1`, `"schema_version": 1,"stop":`+stop, 1)
}

func mustParse(t *testing.T, source string) Definition {
	t.Helper()
	definition, err := ParseDefinition([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	return definition
}

func planned(t *testing.T, store *Store, taskID string) map[string]OccurrenceView {
	t.Helper()
	views, err := store.Occurrences(t.Context(), taskID, 100)
	if err != nil {
		t.Fatal(err)
	}
	result := map[string]OccurrenceView{}
	for _, view := range views {
		if view.Outcome == "planned" {
			result[view.TriggerID] = view
		}
	}
	return result
}

func revisionOf(t *testing.T, store *Store, occurrenceID int64) int {
	t.Helper()
	var revision int
	if err := store.reader.QueryRowContext(t.Context(), `SELECT revision FROM occurrences WHERE id = ?`, occurrenceID).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	return revision
}

func TestRevisionPinsAdmittedRunsAndReplansChangedTriggers(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	on := Snapshot{"desk": {Available: true, Value: "on"}}
	task := createDefinition(t, store, hourlyTask(taskTestTime.Add(3*time.Hour), `{"max_runs":10}`), "create", taskTestTime)

	// The first hourly occurrence is admitted under revision 1 and queued.
	due, _ := store.Due(ctx, taskTestTime.Add(time.Hour), 10)
	if _, err := store.AdmitClock(ctx, due[0].ID, taskTestTime.Add(time.Hour), DefaultLateGrace, on); err != nil {
		t.Fatal(err)
	}
	before := planned(t, store, task.ID)

	// Revision 2 turns the light on instead and moves the evening run.
	now := taskTestTime.Add(time.Hour + time.Minute)
	source := strings.Replace(hourlyTask(taskTestTime.Add(4*time.Hour), `{"max_runs":10}`), "light.turn_off", "light.turn_on", 1)
	revision := Revision{TaskID: task.ID, ExpectedRevision: 1, Definition: mustParse(t, source), OwnerID: "o", SessionID: "s", OperationKey: "rev", Note: "on instead"}
	outcome, err := store.Revise(ctx, revision, now, DefaultLateGrace, on)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Task.Revision != 2 || outcome.Pinned != 1 || outcome.Task.State != "active" {
		t.Fatalf("outcome = %+v", outcome)
	}
	after := planned(t, store, task.ID)
	if after["hourly"].ID != before["hourly"].ID || revisionOf(t, store, after["hourly"].ID) != 2 {
		t.Fatalf("unchanged trigger lost its schedule: before %+v, after %+v", before["hourly"], after["hourly"])
	}
	if !after["evening"].DueAt.Equal(taskTestTime.Add(4*time.Hour)) || revisionOf(t, store, after["evening"].ID) != 2 {
		t.Fatalf("changed trigger was not replanned: %+v", after["evening"])
	}
	if len(after) != 2 {
		t.Fatalf("planned occurrences = %+v", after)
	}

	// The queued run still executes the revision it was admitted under.
	run, err := store.Claim(ctx, "boot", now)
	if err != nil || run.Revision != 1 || run.Definition.Actions[0].Service != "light.turn_off" {
		t.Fatalf("pinned run = %+v, %v", run, err)
	}

	// The same operation is a replay; a stale revision is a conflict; reusing
	// the key for a different definition is refused.
	if replay, err := store.Revise(ctx, revision, now, DefaultLateGrace, on); err != nil || !replay.Replayed || replay.Task.Revision != 2 {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	stale := revision
	stale.OperationKey = "other"
	var conflict *RevisionConflictError
	if _, err := store.Revise(ctx, stale, now, DefaultLateGrace, on); !errors.As(err, &conflict) || conflict.Current != 2 {
		t.Fatalf("stale revision: %v", err)
	}
	reused := revision
	reused.Definition = mustParse(t, hourlyTask(taskTestTime.Add(5*time.Hour), `{"max_runs":10}`))
	if _, err := store.Revise(ctx, reused, now, DefaultLateGrace, on); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("reused key: %v", err)
	}

	history, err := store.Revisions(ctx, task.ID)
	if err != nil || len(history) != 2 || history[0].Revision != 2 || history[0].Note != "on instead" || history[1].Runs != 1 {
		t.Fatalf("history = %+v, %v", history, err)
	}
	changes := strings.Join(history[0].Changes, "; ")
	if !strings.Contains(changes, "trigger evening now") || !strings.Contains(changes, "actions now light.turn_on") || strings.Contains(changes, "hourly") {
		t.Fatalf("changes = %s", changes)
	}
}

func TestRevisionReplacesQueuedRunsOnlyWhenAsked(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	on := Snapshot{"desk": {Available: true, Value: "on"}}
	task := createDefinition(t, store, hourlyTask(taskTestTime.Add(3*time.Hour), `{"max_runs":10}`), "create", taskTestTime)
	due, _ := store.Due(ctx, taskTestTime.Add(time.Hour), 10)
	admission, err := store.AdmitClock(ctx, due[0].ID, taskTestTime.Add(time.Hour), DefaultLateGrace, on)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := store.Revise(ctx, Revision{
		TaskID: task.ID, ExpectedRevision: 1, Definition: mustParse(t, hourlyTask(taskTestTime.Add(3*time.Hour), `{"max_runs":20}`)),
		OwnerID: "o", SessionID: "s", OperationKey: "rev", ReplaceQueued: true,
	}, taskTestTime.Add(time.Hour), DefaultLateGrace, on)
	if err != nil || outcome.Replaced != 1 || outcome.Pinned != 0 {
		t.Fatalf("outcome = %+v, %v", outcome, err)
	}
	detail, _ := store.RunDetail(ctx, admission.RunID)
	if detail.State != "cancelled" || detail.Outcome != "superseded by revision 2" {
		t.Fatalf("replaced run = %+v", detail)
	}
	// The cancelled run still counts as admitted: the budget is not refunded.
	if summary, _ := store.TaskSummary(ctx, task.ID); summary.AdmittedRuns != 1 || summary.Outstanding != 0 {
		t.Fatalf("summary = %+v", summary)
	}
}

func TestRevisionStopRulesAndStates(t *testing.T) {
	ctx := t.Context()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	defer store.Close()
	on := Snapshot{"desk": {Available: true, Value: "on"}}
	source := strings.Replace(officeDefinition, `{"id":"timer","type":"timed_once","after":"1m"}`, `{"id":"hourly","type":"interval","every":"1h"}`, 1)
	limited := func(n string) Definition {
		return mustParse(t, strings.Replace(source, `"schema_version": 1`, `"schema_version": 1,"execution":{"overlap":"queued","max_queued":5},"stop":{"max_runs":`+n+`}`, 1))
	}
	task, err := store.Create(ctx, Creation{Definition: limited("2"), OwnerID: "o", SessionID: "s", OperationKey: "create"}, taskTestTime, DefaultLateGrace, nil)
	if err != nil {
		t.Fatal(err)
	}
	clock := taskTestTime
	for range 2 {
		clock = clock.Add(time.Hour)
		due, _ := store.Due(ctx, clock, 10)
		if _, err := store.AdmitClock(ctx, due[0].ID, clock, DefaultLateGrace, on); err != nil {
			t.Fatal(err)
		}
	}
	if current, _ := store.Task(ctx, task.ID); current.State != "draining" {
		t.Fatalf("task = %+v", current)
	}

	// "Stop after two more runs": the limit counts every revision's runs.
	request := Revision{TaskID: task.ID, ExpectedRevision: 1, Definition: limited("2"), OwnerID: "o", SessionID: "s", OperationKey: "same"}
	var field *FieldError
	if _, err := store.Revise(ctx, request, clock, DefaultLateGrace, on); !errors.As(err, &field) || field.Path != "stop.max_runs" {
		t.Fatalf("limit at the admitted count: %v", err)
	}
	request.Definition, request.OperationKey = limited("4"), "more"
	outcome, err := store.Revise(ctx, request, clock, DefaultLateGrace, on)
	if err != nil || outcome.Task.State != "active" || outcome.Pinned != 2 {
		t.Fatalf("raised limit = %+v, %v", outcome, err)
	}
	next := planned(t, store, task.ID)["hourly"]
	if !next.DueAt.Equal(clock.Add(time.Hour)) {
		t.Fatalf("reopened task planned %+v", next)
	}

	// A blocked task becomes active when revised; terminal tasks cannot be.
	if err := store.Block(ctx, task.ID, "light.turn_off is not allowed", clock); err != nil {
		t.Fatal(err)
	}
	request.ExpectedRevision, request.OperationKey = 2, "fix"
	if outcome, err := store.Revise(ctx, request, clock, DefaultLateGrace, on); err != nil || outcome.Task.State != "active" || outcome.Task.StateReason != "" {
		t.Fatalf("blocked revision = %+v, %v", outcome, err)
	}
	if err := store.Cancel(ctx, task.ID, clock); err != nil {
		t.Fatal(err)
	}
	request.ExpectedRevision, request.OperationKey = 3, "late"
	if _, err := store.Revise(ctx, request, clock, DefaultLateGrace, on); !errors.Is(err, ErrTaskState) {
		t.Fatalf("revised a cancelled task: %v", err)
	}
}

func TestServiceRevisionPreviewCopyAndDryRun(t *testing.T) {
	ctx := t.Context()
	clock := &testClock{now: taskTestTime}
	home := newFakeHome(map[string]string{"light.office_desk_light": "on", "light.living_room": "off"})
	service, store := newTestService(t, home, clock)
	created, err := service.Create(ctx, CreateRequest{Definition: []byte(officeDefinition), OwnerID: "o", SessionID: "s", OperationKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Task.ID

	moved := strings.Replace(officeDefinition, `"after":"1m"`, `"after":"30m"`, 1)
	preview := service.PreviewRevision(ctx, id, []byte(moved), "s")
	if !preview.OK || preview.PreviewToken == "" || preview.RevisionOf.Revision != 1 ||
		!strings.Contains(strings.Join(preview.Changes, " "), "trigger timer now") ||
		preview.NextOccurrence == nil || !preview.NextOccurrence.Equal(taskTestTime.Add(30*time.Minute)) {
		t.Fatalf("revision preview = %+v", preview)
	}
	if _, err := service.Create(ctx, CreateRequest{PreviewToken: preview.PreviewToken, OwnerID: "o", SessionID: "s", OperationKey: "k2"}); !errors.Is(err, ErrPreviewTarget) {
		t.Fatalf("created from a revision preview: %v", err)
	}
	revised, err := service.Revise(ctx, ReviseRequest{TaskID: id, PreviewToken: preview.PreviewToken, Note: "later", OwnerID: "o", SessionID: "s", OperationKey: "r1"})
	if err != nil || revised.Task.Revision != 2 || revised.Task.NextDue == nil || !revised.Task.NextDue.Equal(taskTestTime.Add(30*time.Minute)) {
		t.Fatalf("revise = %+v, %v", revised, err)
	}
	// The token was made against revision 1, which is no longer current.
	var conflict *RevisionConflictError
	if _, err := service.Revise(ctx, ReviseRequest{TaskID: id, PreviewToken: preview.PreviewToken, OwnerID: "o", SessionID: "s", OperationKey: "r2"}); !errors.As(err, &conflict) {
		t.Fatalf("stale token: %v", err)
	}
	if _, err := service.Revise(ctx, ReviseRequest{TaskID: id, Definition: []byte(moved), OwnerID: "o", SessionID: "s", OperationKey: "r3"}); err == nil {
		t.Fatal("revised without an expected revision")
	}

	// Copy for the living room.
	living := strings.Replace(officeDefinition, "light.office_desk_light", "light.living_room", -1)
	copied, err := service.Create(ctx, CreateRequest{Definition: []byte(living), CopyOf: id, OwnerID: "o", SessionID: "s", OperationKey: "c1"})
	if err != nil || copied.Task.CopiedFrom != id {
		t.Fatalf("copy = %+v, %v", copied, err)
	}
	if _, err := service.Create(ctx, CreateRequest{Definition: []byte(living), CopyOf: "missing", OwnerID: "o", SessionID: "s", OperationKey: "c2", ConfirmDuplicate: true}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("copy of a missing task: %v", err)
	}

	// Dry runs dispatch nothing and report what a run would do now.
	dry, err := service.TaskDryRun(ctx, id, "")
	if err != nil || dry.Gate != True || len(dry.Calls) != 1 || dry.Calls[0].Service != "light.turn_off" ||
		dry.Calls[0].Already["light.office_desk_light"] || !strings.Contains(dry.Outcome, "would call 1") {
		t.Fatalf("dry run = %+v, %v", dry, err)
	}
	if gated, _ := service.TaskDryRun(ctx, copied.Task.ID, "timer"); gated.Gate != False || len(gated.Calls) != 0 || !strings.Contains(gated.Outcome, "suppressed") {
		t.Fatalf("gated dry run = %+v", gated)
	}
	if _, err := service.TaskDryRun(ctx, id, "nope"); err == nil {
		t.Fatal("dry run accepted an unknown trigger")
	}
	home.mu.Lock()
	calls := home.calls
	home.mu.Unlock()
	if len(calls) != 0 {
		t.Fatalf("dry run called services: %v", calls)
	}
	if history, _ := store.Revisions(ctx, id); len(history) != 2 || history[0].Note != "later" {
		t.Fatalf("history = %+v", history)
	}
	if detail := service.PreviewRevision(ctx, id, nil, "s"); detail.PreviewToken != "" || detail.Changes[0] != "no changes" {
		t.Fatalf("unchanged preview = %+v", detail)
	}
}
