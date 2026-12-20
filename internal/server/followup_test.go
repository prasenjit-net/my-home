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
