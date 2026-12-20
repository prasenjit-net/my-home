package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/prasenjit-net/my-home/internal/tasks"
)

// TestAgentRevisesTaskAfterDryRun previews a change to a saved task with a
// dry run, saves it as revision 2 from chat, and runs the revision after a
// restart. The dry run calls nothing.
func TestAgentRevisesTaskAfterDryRun(t *testing.T) {
	model := &scriptedModel{t: t}
	h := newHarness(t, model)
	session := h.openSession()
	hourly := strings.Replace(delayedDesk, `"after":"1m"`, `"after":"1h"`, 1)
	seeded, err := h.app.tasks.Create(t.Context(), tasks.CreateRequest{
		Definition: []byte(hourly), OwnerID: "someone-else", SessionID: "earlier", OperationKey: "seed",
	})
	if err != nil {
		t.Fatal(err)
	}
	id := seeded.Task.ID
	var later map[string]any
	if err := json.Unmarshal([]byte(strings.Replace(delayedDesk, `"after":"1m"`, `"after":"2h"`, 1)), &later); err != nil {
		t.Fatal(err)
	}

	model.steps = []func(http.ResponseWriter, []map[string]any){
		callTool("c1", "get_task", map[string]any{"task_id": id}),
		func(w http.ResponseWriter, input []map[string]any) {
			if task := toolOutput(input, "c1"); task["revision"] != 1.0 {
				t.Errorf("get_task = %v", task)
			}
			callTool("c2", "preview_task", map[string]any{"task_id": id, "definition": later, "dry_run": true})(w, input)
		},
		func(w http.ResponseWriter, input []map[string]any) {
			preview := toolOutput(input, "c2")
			dry, _ := preview["dry_run"].(map[string]any)
			calls, _ := dry["calls"].([]any)
			if preview["ok"] != true || len(calls) != 1 || !strings.Contains(strings.Join(anyStrings(preview["changes"]), " "), "trigger timer now") {
				t.Errorf("preview = %v", preview)
			}
			callTool("c3", "revise_task", map[string]any{"task_id": id, "preview_token": preview["preview_token"], "note": "two hours instead"})(w, input)
		},
		func(w http.ResponseWriter, input []map[string]any) {
			revised := toolOutput(input, "c3")
			if revised["revision"] != 2.0 || revised["note"] == nil {
				t.Errorf("revise_task = %v", revised)
			}
			answer("Moved to two hours from now.")(w, input)
		},
	}
	h.decode(h.request(http.MethodPost, "/api/agent/sessions/"+session+"/messages",
		`{"message":"Make that desk light task two hours from now instead. What would it do right now?"}`), http.StatusOK, nil)
	if len(h.fake.Calls()) != 0 {
		t.Fatalf("the dry run called Home Assistant: %+v", h.fake.Calls())
	}

	var detail struct {
		Revision int        `json:"revision"`
		NextDue  *time.Time `json:"next_due"`
	}
	h.decode(h.request(http.MethodGet, "/api/tasks/"+id, ""), http.StatusOK, &detail)
	if detail.Revision != 2 || detail.NextDue == nil || !detail.NextDue.Equal(h.clock.Now().Add(2*time.Hour)) {
		t.Fatalf("revised task = %+v", detail)
	}
	var history struct {
		Revisions []struct {
			Revision  int      `json:"revision"`
			Note      string   `json:"note"`
			CreatedBy string   `json:"created_by"`
			Changes   []string `json:"changes"`
		} `json:"revisions"`
	}
	h.decode(h.request(http.MethodGet, "/api/tasks/"+id+"/revisions", ""), http.StatusOK, &history)
	if len(history.Revisions) != 2 || history.Revisions[0].CreatedBy != "this browser" || history.Revisions[1].CreatedBy != "another browser" ||
		history.Revisions[0].Note != "two hours instead" {
		t.Fatalf("history = %+v", history)
	}
	var dry tasks.DryRunResult
	h.decode(h.request(http.MethodGet, "/api/tasks/"+id+"/dry-run", ""), http.StatusOK, &dry)
	if len(dry.Calls) != 1 || dry.Gate != tasks.True {
		t.Fatalf("dry run = %+v", dry)
	}
	h.decode(h.request(http.MethodGet, "/api/tasks/"+id+"/dry-run?trigger=nope", ""), http.StatusConflict, nil)

	// The old one-hour occurrence was withdrawn; the run happens at two hours
	// and executes revision 2.
	h.stop()
	h.clock.Advance(time.Hour)
	h.start()
	time.Sleep(100 * time.Millisecond)
	if len(h.fake.Calls()) != 0 {
		t.Fatal("the withdrawn occurrence ran")
	}
	h.stop()
	h.clock.Advance(time.Hour)
	h.start()
	h.eventually("revised run", func() bool { return len(h.fake.Calls()) == 1 })
	var runs struct {
		Occurrences []struct {
			RunID string `json:"run_id"`
		} `json:"occurrences"`
	}
	h.eventually("run recorded", func() bool {
		h.decode(h.request(http.MethodGet, "/api/tasks/"+id+"/runs", ""), http.StatusOK, &runs)
		return len(runs.Occurrences) == 1 && runs.Occurrences[0].RunID != ""
	})
	var run tasks.RunDetail
	h.decode(h.request(http.MethodGet, "/api/runs/"+runs.Occurrences[0].RunID, ""), http.StatusOK, &run)
	if run.Revision != 2 {
		t.Fatalf("run revision = %d", run.Revision)
	}
}

func anyStrings(value any) []string {
	items, _ := value.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		text, _ := item.(string)
		out = append(out, text)
	}
	return out
}

const doorTask = `{"schema_version":1,"name":"Desk light around the door",
"triggers":[{"id":"now","type":"immediate"}],
"inputs":[{"id":"door","type":"ha_state","entity_id":"binary_sensor.office_door","value_type":"string"}],
"actions":[
	{"id":"off","type":"ha_service","service":"light.turn_off","targets":["light.office_desk_light"]},
	{"id":"pause","type":"delay","duration":"10m"},
	{"id":"closed","type":"wait_for","condition":{"op":"eq","input":"door","value":"closed"},"timeout":"1h"},
	{"id":"on","type":"ha_service","service":"light.turn_on","targets":["light.office_desk_light"]}]}`

// TestWaitsSurviveRestartAndWakeOnHomeAssistantEvents runs a delay across an
// app restart, then a wait_for that the shared client's state_changed feed
// wakes. Each action reaches Home Assistant exactly once.
func TestWaitsSurviveRestartAndWakeOnHomeAssistantEvents(t *testing.T) {
	h := newHarness(t, &scriptedModel{t: t})
	h.fake.SetState("binary_sensor.office_door", "open", nil)
	h.eventually("door in the cache", func() bool { _, ok := h.app.home.State("binary_sensor.office_door"); return ok })
	created, err := h.app.tasks.Create(t.Context(), tasks.CreateRequest{Definition: []byte(doorTask), OwnerID: "o", SessionID: "s", OperationKey: "door"})
	if err != nil {
		t.Fatal(err)
	}
	run := func() tasks.RunDetail {
		views, err := h.app.store.Occurrences(t.Context(), created.Task.ID, 10)
		if err != nil || len(views) != 1 || views[0].RunID == "" {
			t.Fatalf("occurrences = %+v, %v", views, err)
		}
		detail, err := h.app.store.RunDetail(t.Context(), views[0].RunID)
		if err != nil {
			t.Fatal(err)
		}
		return detail
	}
	h.eventually("first action, then the delay", func() bool { return run().State == "waiting" && len(h.fake.Calls()) == 1 })

	h.stop()
	h.clock.Advance(10*time.Minute + time.Second)
	h.start()
	h.eventually("the wait for the door", func() bool {
		detail := run()
		return detail.State == "waiting" && len(detail.Trace) > 0 && detail.Trace[len(detail.Trace)-1].StepID == "closed"
	})
	// The clock stands still, so only the state_changed event can wake the
	// run. The event loop learns of the wait asynchronously; repeat the
	// change until it is seen.
	deadline := time.Now().Add(10 * time.Second)
	for run().State == "waiting" {
		if time.Now().After(deadline) {
			t.Fatal("the door event did not wake the run")
		}
		h.fake.SetState("binary_sensor.office_door", "closed", nil)
		time.Sleep(100 * time.Millisecond)
		if run().State == "waiting" {
			h.fake.SetState("binary_sensor.office_door", "open", nil)
		}
	}
	h.eventually("run success", func() bool { return run().State == "succeeded" })
	calls := h.fake.Calls()
	if len(calls) != 2 || calls[0].Service != "turn_off" || calls[1].Service != "turn_on" {
		t.Fatalf("Home Assistant calls = %+v", calls)
	}
}

// TestAgentSavesTemplateAndTaskNotifiesOnFailure saves a template from chat,
// instantiates it into a task with on_problem, and checks that a refused
// action sends exactly one notification through Home Assistant, which a
// restart does not resend.
func TestAgentSavesTemplateAndTaskNotifiesOnFailure(t *testing.T) {
	model := &scriptedModel{t: t}
	h := newHarness(t, model)
	session := h.openSession()
	var body map[string]any
	if err := json.Unmarshal([]byte(`{"schema_version":1,"name":"Turn off {{light}} in {{after}}",
		"triggers":[{"id":"timer","type":"timed_once","after":"{{after}}"}],
		"actions":[{"id":"off","type":"ha_service","service":"light.turn_off","targets":["{{light}}"]}],
		"on_problem":{"service":"notify.mobile_app_test_phone"}}`), &body); err != nil {
		t.Fatal(err)
	}
	model.steps = []func(http.ResponseWriter, []map[string]any){
		callTool("c1", "save_task_template", map[string]any{
			"id": "off_with_alert", "name": "Turn a light off and alert on failure", "definition": body,
			"parameters": []map[string]any{
				{"name": "light", "type": "entity", "domain": "light"},
				{"name": "after", "type": "duration", "default": "5m"},
			},
		}),
		func(w http.ResponseWriter, input []map[string]any) {
			if saved := toolOutput(input, "c1"); saved["version"] != 1.0 {
				t.Errorf("save_task_template = %v", saved)
			}
			callTool("c2", "preview_task", map[string]any{"template": map[string]any{
				"id": "off_with_alert", "parameters": map[string]any{"light": "light.office_desk_light", "after": "1m"},
			}})(w, input)
		},
		func(w http.ResponseWriter, input []map[string]any) {
			preview := toolOutput(input, "c2")
			if preview["ok"] != true || preview["template"] == nil {
				t.Errorf("preview = %v", preview)
			}
			callTool("c3", "create_task", map[string]any{"preview_token": preview["preview_token"]})(w, input)
		},
		func(w http.ResponseWriter, input []map[string]any) {
			if created := toolOutput(input, "c3"); created["task_id"] == nil {
				t.Errorf("create_task = %v", created)
			}
			answer("Saved the template and created the task.")(w, input)
		},
	}
	h.decode(h.request(http.MethodPost, "/api/agent/sessions/"+session+"/messages",
		`{"message":"Save a template that turns a light off and alerts my phone if it fails, then use it for the desk light in a minute."}`), http.StatusOK, nil)
	list, _, err := h.app.tasks.List(t.Context(), tasks.TaskFilter{})
	if err != nil || len(list) != 1 {
		t.Fatalf("tasks = %+v, %v", list, err)
	}
	id := list[0].ID

	h.fake.SetDomainStatus("light", http.StatusBadRequest)
	h.stop()
	h.clock.Advance(time.Minute)
	h.start()
	notify := func() []map[string]any {
		var found []map[string]any
		for _, call := range h.fake.Calls() {
			if call.Domain == "notify" {
				found = append(found, call.Data)
			}
		}
		return found
	}
	h.eventually("notification", func() bool { return len(notify()) == 1 })
	sent := notify()[0]
	if _, ok := sent["entity_id"]; ok || sent["title"] != "my-home task: Turn off light.office_desk_light in 1m" ||
		!strings.HasPrefix(sent["message"].(string), "A run failed") {
		t.Fatalf("notification = %v", sent)
	}
	var detail struct {
		Template      *tasks.TemplateUse `json:"template"`
		Notifications []tasks.Notice     `json:"notifications"`
	}
	h.eventually("notification recorded", func() bool {
		h.decode(h.request(http.MethodGet, "/api/tasks/"+id, ""), http.StatusOK, &detail)
		return len(detail.Notifications) == 1 && detail.Notifications[0].State == "sent"
	})
	if detail.Template == nil || detail.Template.ID != "off_with_alert" || detail.Template.Version != 1 {
		t.Fatalf("template provenance = %+v", detail.Template)
	}
	var templates struct {
		Templates []tasks.Template `json:"templates"`
	}
	h.decode(h.request(http.MethodGet, "/api/task-templates", ""), http.StatusOK, &templates)
	if len(templates.Templates) != 3 || templates.Templates[2].ID != "off_with_alert" {
		t.Fatalf("templates = %+v", templates)
	}
	h.decode(h.request(http.MethodGet, "/api/task-templates/off_with_alert?version=2", ""), http.StatusNotFound, nil)

	h.stop()
	h.start()
	time.Sleep(100 * time.Millisecond)
	if len(notify()) != 1 {
		t.Fatalf("the notification was resent after a restart: %d", len(notify()))
	}
}
