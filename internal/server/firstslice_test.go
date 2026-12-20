package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prasenjit-net/my-home/internal/config"
	"github.com/prasenjit-net/my-home/internal/homeassistant/hatest"
	"github.com/prasenjit-net/my-home/internal/tasks"
	"github.com/prasenjit-net/my-home/internal/version"
)

const delayedDesk = `{"schema_version":1,"name":"Turn off the office desk light in one minute",
"triggers":[{"id":"timer","type":"timed_once","after":"1m"}],
"inputs":[{"id":"desk","type":"ha_state","entity_id":"light.office_desk_light","value_type":"string"}],
"condition":{"op":"eq","input":"desk","value":"on"},
"actions":[{"id":"off","type":"ha_service","service":"light.turn_off","targets":["light.office_desk_light"]}]}`

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// scriptedModel is a mock OpenAI Responses endpoint. Each step inspects the
// request and writes a response.
type scriptedModel struct {
	t     *testing.T
	mu    sync.Mutex
	steps []func(w http.ResponseWriter, input []map[string]any)
	seen  [][]map[string]any
}

func (m *scriptedModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Input []map[string]any `json:"input"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		m.t.Errorf("decode model request: %v", err)
	}
	m.mu.Lock()
	m.seen = append(m.seen, body.Input)
	if len(m.steps) == 0 {
		m.mu.Unlock()
		m.t.Error("unexpected model request")
		http.Error(w, "unexpected", http.StatusInternalServerError)
		return
	}
	step := m.steps[0]
	m.steps = m.steps[1:]
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	step(w, body.Input)
}

func callTool(id, name string, args any) func(http.ResponseWriter, []map[string]any) {
	return func(w http.ResponseWriter, _ []map[string]any) {
		arguments, _ := json.Marshal(args)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{
			map[string]any{"type": "function_call", "call_id": id, "name": name, "arguments": string(arguments)},
		}})
	}
}

func answer(text string) func(http.ResponseWriter, []map[string]any) {
	return func(w http.ResponseWriter, _ []map[string]any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{
			"type": "message", "role": "assistant", "phase": "final_answer",
			"content": []map[string]string{{"type": "output_text", "text": text}},
		}}})
	}
}

func toolOutput(input []map[string]any, callID string) map[string]any {
	for _, item := range input {
		if item["type"] == "function_call_output" && item["call_id"] == callID {
			var output map[string]any
			_ = json.Unmarshal([]byte(item["output"].(string)), &output)
			return output
		}
	}
	return nil
}

type harness struct {
	t      *testing.T
	fake   *hatest.Server
	clock  *clock
	cfg    config.Config
	app    *App
	router http.Handler
	cookie *http.Cookie
}

func newHarness(t *testing.T, model http.Handler) *harness {
	t.Helper()
	fake := hatest.New(t)
	fake.SetState("light.office_desk_light", "on", map[string]any{"friendly_name": "Office desk light"})
	openAI := httptest.NewServer(model)
	t.Cleanup(openAI.Close)
	t.Setenv("HOME_ASSISTANT_URL", fake.URL)
	t.Setenv("HOME_ASSISTANT_TOKEN", hatest.Token)
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("OPENAI_MODEL", "test-model")
	t.Setenv("OPENAI_BASE_URL", openAI.URL)
	t.Setenv("AGENT_MCP_SERVERS", "")
	cfg := config.Default()
	cfg.Tasks.DatabasePath = filepath.Join(t.TempDir(), "my-home.db")
	cfg.Tasks.ShutdownDrain = time.Second
	h := &harness{t: t, fake: fake, cfg: cfg, clock: &clock{now: time.Now().UTC().Truncate(time.Second)}}
	h.start()
	return h
}

// start runs a fresh App, as a process restart would.
func (h *harness) start() {
	h.t.Helper()
	app, err := New(h.cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), version.Current(), Options{Now: h.clock.Now})
	if err != nil {
		h.t.Fatal(err)
	}
	if err := app.Start(h.t.Context()); err != nil {
		h.t.Fatal(err)
	}
	h.app, h.router = app, app.Handler()
	h.t.Cleanup(func() { app.Stop(context.Background()) })
	h.eventually("Home Assistant sync", app.home.Synced)
}

func (h *harness) stop() {
	h.t.Helper()
	if err := h.app.Stop(h.t.Context()); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) eventually(what string, condition func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (h *harness) request(method, path, body string) *httptest.ResponseRecorder {
	h.t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if h.cookie != nil {
		request.AddCookie(h.cookie)
	}
	response := httptest.NewRecorder()
	h.router.ServeHTTP(response, request)
	return response
}

func (h *harness) decode(response *httptest.ResponseRecorder, status int, target any) {
	h.t.Helper()
	if response.Code != status {
		h.t.Fatalf("status = %d, want %d: %s", response.Code, status, response.Body.String())
	}
	if target != nil {
		if err := json.Unmarshal(response.Body.Bytes(), target); err != nil {
			h.t.Fatalf("decode %s: %v", response.Body.String(), err)
		}
	}
}

func (h *harness) openSession() string {
	h.t.Helper()
	response := h.request(http.MethodPost, "/api/agent/sessions", "")
	var session struct{ ID string }
	h.decode(response, http.StatusCreated, &session)
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == "my_home_agent" {
			h.cookie = cookie
		}
	}
	return session.ID
}

type taskList struct {
	Tasks []struct {
		ID          string `json:"id"`
		State       string `json:"state"`
		LastOutcome string `json:"last_outcome"`
		CreatedBy   string `json:"created_by"`
	}
}

func TestFirstSliceDelayedTaskSurvivesClosedChatAndRestart(t *testing.T) {
	var definition map[string]any
	if err := json.Unmarshal([]byte(delayedDesk), &definition); err != nil {
		t.Fatal(err)
	}
	model := &scriptedModel{t: t}
	model.steps = []func(http.ResponseWriter, []map[string]any){
		callTool("c1", "find_home_entities", map[string]any{"query": "office desk", "domain": "light"}),
		func(w http.ResponseWriter, input []map[string]any) {
			found := toolOutput(input, "c1")
			matches, _ := found["matches"].([]any)
			if len(matches) != 1 || matches[0].(map[string]any)["entity_id"] != "light.office_desk_light" {
				t.Errorf("find_home_entities = %v", found)
			}
			callTool("c2", "preview_task", map[string]any{"definition": definition})(w, input)
		},
		func(w http.ResponseWriter, input []map[string]any) {
			preview := toolOutput(input, "c2")
			if preview["ok"] != true || preview["gate_now"] != "true" {
				t.Errorf("preview = %v", preview)
			}
			callTool("c3", "create_task", map[string]any{"preview_token": preview["preview_token"]})(w, input)
		},
		func(w http.ResponseWriter, input []map[string]any) {
			created := toolOutput(input, "c3")
			if created["state"] != "active" || !strings.HasPrefix(created["monitoring_link"].(string), "/tasks/") {
				t.Errorf("create_task = %v", created)
			}
			answer("I'll turn off the office desk light in one minute if it is on.")(w, input)
		},
	}
	h := newHarness(t, model)
	session := h.openSession()
	var view struct {
		Messages []struct{ Role, Text string }
	}
	h.decode(h.request(http.MethodPost, "/api/agent/sessions/"+session+"/messages",
		`{"message":"Turn off the office desk light in one minute if it's on"}`), http.StatusOK, &view)
	if len(view.Messages) != 2 || !strings.Contains(view.Messages[1].Text, "one minute") {
		t.Fatalf("chat = %+v", view)
	}

	var list taskList
	h.decode(h.request(http.MethodGet, "/api/tasks", ""), http.StatusOK, &list)
	if len(list.Tasks) != 1 || list.Tasks[0].State != "active" || list.Tasks[0].CreatedBy != "this browser" {
		t.Fatalf("tasks = %+v", list)
	}
	taskID := list.Tasks[0].ID

	// Close the chat and restart before the task is due.
	h.decode(h.request(http.MethodDelete, "/api/agent/sessions/"+session, ""), http.StatusNoContent, nil)
	h.stop()
	h.clock.Advance(time.Minute)
	h.start()

	h.eventually("task completion", func() bool {
		var detail struct{ State string }
		h.decode(h.request(http.MethodGet, "/api/tasks/"+taskID, ""), http.StatusOK, &detail)
		return detail.State == "completed"
	})
	var runs struct {
		Occurrences []struct {
			Outcome  string `json:"outcome"`
			RunID    string `json:"run_id"`
			RunState string `json:"run_state"`
		} `json:"occurrences"`
	}
	h.decode(h.request(http.MethodGet, "/api/tasks/"+taskID+"/runs", ""), http.StatusOK, &runs)
	if len(runs.Occurrences) != 1 || runs.Occurrences[0].RunState != "succeeded" {
		t.Fatalf("occurrences = %+v", runs)
	}
	var run tasks.RunDetail
	h.decode(h.request(http.MethodGet, "/api/runs/"+runs.Occurrences[0].RunID, ""), http.StatusOK, &run)
	var steps []string
	for _, entry := range run.Trace {
		steps = append(steps, entry.Kind+":"+entry.Result)
	}
	if strings.Join(steps, " ") != "trigger:timer gate:true dispatch:succeeded" || len(run.Attempts) != 1 ||
		run.Snapshot["desk"].Value != "on" || !strings.Contains(string(run.Attempts[0].Observed), `"state":"off"`) {
		t.Fatalf("run trace = %+v", run)
	}
	if calls := h.fake.Calls(); len(calls) != 1 || calls[0].Service != "turn_off" {
		t.Fatalf("Home Assistant calls = %+v", calls)
	}

	// A second delayed task missed during downtime is recorded, not run.
	missed, err := h.app.tasks.Create(t.Context(), tasks.CreateRequest{
		Definition: []byte(delayedDesk), OwnerID: "owner", SessionID: "other", OperationKey: "missed", ConfirmDuplicate: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.stop()
	h.clock.Advance(time.Minute + h.cfg.Tasks.LateGrace + time.Minute)
	h.start()
	h.eventually("missed outcome", func() bool {
		var problems tasks.ProblemCount
		h.decode(h.request(http.MethodGet, "/api/tasks/problems", ""), http.StatusOK, &problems)
		return problems.Missed == 1
	})
	var missedDetail struct {
		State string `json:"state"`
	}
	h.decode(h.request(http.MethodGet, "/api/tasks/"+missed.Task.ID, ""), http.StatusOK, &missedDetail)
	if missedDetail.State != "completed" || len(h.fake.Calls()) != 1 {
		t.Fatalf("missed task = %+v, calls %d", missedDetail, len(h.fake.Calls()))
	}
	h.decode(h.request(http.MethodPost, "/api/tasks/problems/acknowledge", ""), http.StatusNoContent, nil)
	var problems tasks.ProblemCount
	h.decode(h.request(http.MethodGet, "/api/tasks/problems", ""), http.StatusOK, &problems)
	if problems.Total != 0 {
		t.Fatalf("problems after acknowledgement = %+v", problems)
	}
}

func TestFailedTurnResubmissionDoesNotDuplicateTask(t *testing.T) {
	var definition map[string]any
	if err := json.Unmarshal([]byte(delayedDesk), &definition); err != nil {
		t.Fatal(err)
	}
	model := &scriptedModel{t: t}
	model.steps = []func(http.ResponseWriter, []map[string]any){
		callTool("c1", "create_task", map[string]any{"definition": definition}),
		// The follow-up fails after the task was committed.
		func(w http.ResponseWriter, _ []map[string]any) {
			http.Error(w, `{"error":{"code":"server_error"}}`, http.StatusInternalServerError)
		},
		func(w http.ResponseWriter, input []map[string]any) {
			if toolOutput(input, "c1") == nil {
				t.Error("the resent turn did not see the committed create_task result")
			}
			callTool("c2", "create_task", map[string]any{"definition": definition})(w, input)
		},
		func(w http.ResponseWriter, input []map[string]any) {
			if result := toolOutput(input, "c2"); result["possible_duplicate"] != true {
				t.Errorf("second create_task = %v", result)
			}
			answer("That task already exists.")(w, input)
		},
	}
	h := newHarness(t, model)
	session := h.openSession()
	message := `{"message":"Turn off the office desk light in one minute if it's on"}`
	failed := h.request(http.MethodPost, "/api/agent/sessions/"+session+"/messages", message)
	if failed.Code != http.StatusBadGateway || !strings.Contains(failed.Body.String(), "created task") {
		t.Fatalf("failed turn = %d %s", failed.Code, failed.Body.String())
	}
	var view struct {
		Messages []struct{ Role, Text string }
	}
	h.decode(h.request(http.MethodGet, "/api/agent/sessions/"+session, ""), http.StatusOK, &view)
	if len(view.Messages) != 2 || !strings.Contains(view.Messages[1].Text, "failed after saving changes") {
		t.Fatalf("session after failure = %+v", view)
	}
	h.decode(h.request(http.MethodPost, "/api/agent/sessions/"+session+"/messages", message), http.StatusOK, &view)
	var list taskList
	h.decode(h.request(http.MethodGet, "/api/tasks", ""), http.StatusOK, &list)
	if len(list.Tasks) != 1 {
		t.Fatalf("tasks after resubmission = %+v", list)
	}
}

func TestTaskRoutesRequireSameOriginForMutations(t *testing.T) {
	h := newHarness(t, &scriptedModel{t: t})
	created, err := h.app.tasks.Create(t.Context(), tasks.CreateRequest{
		Definition: []byte(delayedDesk), OwnerID: "owner", SessionID: "s", OperationKey: "k",
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "http://my-home.local/api/tasks/"+created.Task.ID+"/pause", nil)
	request.Header.Set("Origin", "http://evil.example")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	response := httptest.NewRecorder()
	h.router.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("cross-origin pause = %d", response.Code)
	}
	var paused struct {
		State     string `json:"state"`
		CreatedBy string `json:"created_by"`
	}
	h.decode(h.request(http.MethodPost, "/api/tasks/"+created.Task.ID+"/pause", ""), http.StatusOK, &paused)
	if paused.State != "paused" || paused.CreatedBy != "another browser" {
		t.Fatalf("pause = %+v", paused)
	}
	h.decode(h.request(http.MethodPost, "/api/tasks/"+created.Task.ID+"/pause", ""), http.StatusConflict, nil)
	h.decode(h.request(http.MethodPost, "/api/tasks/"+created.Task.ID+"/resume", ""), http.StatusOK, nil)
	h.decode(h.request(http.MethodPost, "/api/tasks/"+created.Task.ID+"/cancel", ""), http.StatusOK, nil)
	h.decode(h.request(http.MethodGet, "/api/tasks/nope", ""), http.StatusNotFound, nil)
	h.decode(h.request(http.MethodGet, "/api/runs/nope", ""), http.StatusNotFound, nil)
}
