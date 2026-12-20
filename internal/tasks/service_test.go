package tasks

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (h *fakeHome) Entities() []HomeEntity {
	h.mu.Lock()
	defer h.mu.Unlock()
	entities := make([]HomeEntity, 0, len(h.states))
	for id, state := range h.states {
		entities = append(entities, HomeEntity{ID: id, EntityState: state})
	}
	return entities
}

func newTestService(t *testing.T, home *fakeHome, clock *testClock) (*Service, *Store) {
	t.Helper()
	store := openTestStore(t, filepath.Join(t.TempDir(), "tasks.db"))
	t.Cleanup(func() { store.Close() })
	service, err := NewService(ServiceOptions{Store: store, Home: home, Allow: allowLights, Now: clock.Now, SyncWait: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return service, store
}

func TestPreviewTokenCreatesReviewedDefinition(t *testing.T) {
	ctx := t.Context()
	clock := &testClock{now: taskTestTime}
	service, _ := newTestService(t, newFakeHome(map[string]string{"light.office_desk_light": "on"}), clock)
	preview := service.Preview(ctx, []byte(officeDefinition), "session", false)
	if !preview.OK || preview.PreviewToken == "" || preview.GateNow != True ||
		preview.NextOccurrence == nil || !preview.NextOccurrence.Equal(taskTestTime.Add(time.Minute)) {
		t.Fatalf("preview = %+v", preview)
	}
	if !strings.Contains(preview.Summary, "light.turn_off on light.office_desk_light") {
		t.Errorf("summary = %q", preview.Summary)
	}
	if _, err := service.Create(ctx, CreateRequest{PreviewToken: preview.PreviewToken, OwnerID: "o", SessionID: "other", OperationKey: "k"}); !errors.Is(err, ErrPreviewExpired) {
		t.Fatalf("token used from another session: %v", err)
	}
	result, err := service.Create(ctx, CreateRequest{PreviewToken: preview.PreviewToken, OwnerID: "o", SessionID: "session", OperationKey: "k1"})
	if err != nil || result.Task.State != "active" || result.MonitoringPath != "/tasks/"+result.Task.ID || result.Duplicate {
		t.Fatalf("create = %+v, %v", result, err)
	}

	// A resend after a failed turn has a new operation key but the same
	// definition: it returns the first task instead of creating another.
	again, err := service.Create(ctx, CreateRequest{Definition: []byte(officeDefinition), OwnerID: "o", SessionID: "session", OperationKey: "k2"})
	if err != nil || !again.Duplicate || again.Task.ID != result.Task.ID {
		t.Fatalf("duplicate = %+v, %v", again, err)
	}
	// The exact same operation is idempotent and is not flagged.
	repeat, err := service.Create(ctx, CreateRequest{Definition: []byte(officeDefinition), OwnerID: "o", SessionID: "session", OperationKey: "k1"})
	if err != nil || repeat.Duplicate || repeat.Task.ID != result.Task.ID {
		t.Fatalf("repeat = %+v, %v", repeat, err)
	}
	copy, err := service.Create(ctx, CreateRequest{Definition: []byte(officeDefinition), OwnerID: "o", SessionID: "session", OperationKey: "k3", ConfirmDuplicate: true})
	if err != nil || copy.Task.ID == result.Task.ID {
		t.Fatalf("confirmed copy = %+v, %v", copy, err)
	}
	clock.Advance(duplicateWindow + time.Second)
	later, err := service.Create(ctx, CreateRequest{Definition: []byte(officeDefinition), OwnerID: "o", SessionID: "session", OperationKey: "k4"})
	if err != nil || later.Duplicate {
		t.Fatalf("outside the window = %+v, %v", later, err)
	}
}

func TestPreviewReportsFieldIssues(t *testing.T) {
	ctx := t.Context()
	clock := &testClock{now: taskTestTime}
	service, _ := newTestService(t, newFakeHome(map[string]string{"light.office_desk_light": "on"}), clock)
	past := taskTestTime.Add(-time.Hour).Format(time.RFC3339)
	for name, test := range map[string]struct{ old, new, path string }{
		"missing target":   {`"targets":["light.office_desk_light"]`, `"targets":["light.nowhere"]`, "actions[0].targets[0]"},
		"disallowed":       {`"light.turn_off"`, `"light.toggle"`, "actions[0].service"},
		"missed timestamp": {`"after":"1m"`, `"at":"` + past + `"`, "triggers[0].at"},
		"unknown field":    {`"name"`, `"title"`, "definition"},
	} {
		t.Run(name, func(t *testing.T) {
			result := service.Preview(ctx, []byte(strings.Replace(officeDefinition, test.old, test.new, 1)), "s", false)
			if result.OK || result.PreviewToken != "" || len(result.Errors) == 0 || result.Errors[0].Path != test.path {
				t.Fatalf("preview = %+v", result)
			}
		})
	}
	// A past timestamp is fine for a draft: it is validated at activation.
	draft := service.Preview(ctx, []byte(strings.Replace(officeDefinition, `"after":"1m"`, `"at":"`+past+`"`, 1)), "s", true)
	if !draft.OK {
		t.Fatalf("draft preview = %+v", draft)
	}
}

func TestLifecycleAndProblems(t *testing.T) {
	ctx := t.Context()
	clock := &testClock{now: taskTestTime}
	home := newFakeHome(map[string]string{"light.office_desk_light": "on"})
	service, store := newTestService(t, home, clock)
	draft, err := service.Create(ctx, CreateRequest{Definition: []byte(officeDefinition), Draft: true, OwnerID: "o", SessionID: "s", OperationKey: "draft"})
	if err != nil || draft.Task.State != "draft" || draft.Task.NextDue != nil {
		t.Fatalf("draft = %+v, %v", draft, err)
	}
	clock.Advance(time.Hour)
	active, err := service.Activate(ctx, draft.Task.ID)
	if err != nil || active.Task.State != "active" || !active.Task.NextDue.Equal(taskTestTime.Add(time.Hour+time.Minute)) {
		t.Fatalf("activated = %+v, %v", active, err)
	}
	if err := service.Pause(ctx, draft.Task.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.Resume(ctx, draft.Task.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.Pause(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing task: %v", err)
	}

	// The timer is missed while the process is down: one problem.
	clock.Advance(time.Hour)
	runtime := newTestRuntime(t, store, home, clock)
	runtime.schedule(ctx)
	problems, err := service.Problems(ctx)
	if err != nil || problems.Total != 1 || problems.Missed != 1 {
		t.Fatalf("problems = %+v, %v", problems, err)
	}
	list, _, err := service.List(ctx, TaskFilter{Problems: true})
	if err != nil || len(list) != 1 || list[0].LastOutcome != "missed" || !list[0].Problem {
		t.Fatalf("problem list = %+v, %v", list, err)
	}
	if err := service.AcknowledgeProblems(ctx); err != nil {
		t.Fatal(err)
	}
	if problems, _ := service.Problems(ctx); problems.Total != 0 {
		t.Fatalf("acknowledged problems = %+v", problems)
	}
	detail, err := service.Get(ctx, draft.Task.ID, 10)
	if err != nil || len(detail.Occurrences) != 1 || detail.Occurrences[0].Outcome != "missed" || detail.Occurrences[0].DecidedAt == nil {
		t.Fatalf("detail = %+v, %v", detail, err)
	}
	if err := service.Cancel(ctx, draft.Task.ID); !errors.Is(err, ErrTaskState) {
		t.Fatalf("cancel completed task: %v", err)
	}
}

func TestFindEntities(t *testing.T) {
	clock := &testClock{now: taskTestTime}
	home := newFakeHome(map[string]string{"light.office_desk_light": "on", "light.kitchen": "off", "sensor.office_temperature": "21"})
	home.states["light.office_desk_light"] = EntityState{State: "on", Attributes: map[string]any{"friendly_name": "Desk Lamp", "supported_color_modes": []any{"brightness"}}}
	service, _ := newTestService(t, home, clock)
	matches, truncated, err := service.FindEntities("office desk", "", 10)
	if err != nil || truncated || len(matches) != 1 || matches[0].EntityID != "light.office_desk_light" || matches[0].Name != "Desk Lamp" ||
		strings.Join(matches[0].Actions, ",") != "light.turn_on,light.turn_off" || matches[0].Details["supported_color_modes"] == nil {
		t.Fatalf("matches = %+v, %v", matches, err)
	}
	if matches, _, _ := service.FindEntities("lamp", "", 10); len(matches) != 1 {
		t.Fatalf("friendly name search = %+v", matches)
	}
	if matches, _, _ := service.FindEntities("office", "sensor", 10); len(matches) != 1 || len(matches[0].Actions) != 0 {
		t.Fatalf("domain filter = %+v", matches)
	}
	if _, truncated, _ := service.FindEntities("", "", 1); !truncated {
		t.Fatal("expected truncation")
	}
	home.setSynced(false)
	if _, _, err := service.FindEntities("office", "", 10); err == nil {
		t.Fatal("searched a stale cache")
	}
}

func TestListFiltersByStateAndPages(t *testing.T) {
	ctx := t.Context()
	clock := &testClock{now: taskTestTime}
	home := newFakeHome(map[string]string{"light.office_desk_light": "on"})
	service, _ := newTestService(t, home, clock)
	var ids []string
	for i, draft := range []bool{false, true, false} {
		created, err := service.Create(ctx, CreateRequest{Definition: []byte(officeDefinition), Draft: draft, OwnerID: "o", SessionID: fmt.Sprintf("list-%d", i), OperationKey: "list"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, created.Task.ID)
		clock.Advance(time.Second)
	}

	all, more, err := service.List(ctx, TaskFilter{})
	if err != nil || more || len(all) != 3 || all[0].ID != ids[2] || all[2].ID != ids[0] {
		t.Fatalf("all = %+v, %v, %v", all, more, err)
	}
	drafts, _, err := service.List(ctx, TaskFilter{State: "draft"})
	if err != nil || len(drafts) != 1 || drafts[0].ID != ids[1] {
		t.Fatalf("drafts = %+v, %v", drafts, err)
	}
	first, more, err := service.List(ctx, TaskFilter{State: "active", Limit: 1})
	if err != nil || !more || len(first) != 1 || first[0].ID != ids[2] {
		t.Fatalf("first page = %+v, %v, %v", first, more, err)
	}
	second, more, err := service.List(ctx, TaskFilter{State: "active", Limit: 1, Before: first[0].ID})
	if err != nil || more || len(second) != 1 || second[0].ID != ids[0] {
		t.Fatalf("second page = %+v, %v, %v", second, more, err)
	}
}
