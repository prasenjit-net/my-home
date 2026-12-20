package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
)

type claudeRequest struct {
	Model  string `json:"model"`
	System []struct {
		Text         string          `json:"text"`
		CacheControl json.RawMessage `json:"cache_control"`
	} `json:"system"`
	Messages []struct {
		Role    string           `json:"role"`
		Content []map[string]any `json:"content"`
	} `json:"messages"`
	Tools []struct {
		Name         string          `json:"name"`
		InputSchema  json.RawMessage `json:"input_schema"`
		CacheControl json.RawMessage `json:"cache_control"`
	} `json:"tools"`
	ToolChoice map[string]string `json:"tool_choice"`
}

// fakeClaude answers Messages API requests in order and records them.
type fakeClaude struct {
	t       *testing.T
	mu      sync.Mutex
	seen    []claudeRequest
	replies []string
}

func (f *fakeClaude) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "claude-key" || r.Header.Get("anthropic-version") != anthropicVersion {
		f.t.Errorf("unexpected Anthropic request: %s %v", r.URL.Path, r.Header)
	}
	var request claudeRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		f.t.Errorf("decode request: %v", err)
	}
	f.mu.Lock()
	f.seen = append(f.seen, request)
	reply := f.replies[0]
	f.replies = f.replies[1:]
	f.mu.Unlock()
	if strings.HasPrefix(reply, "HTTP ") {
		w.WriteHeader(map[string]int{"HTTP 404": 404, "HTTP 529": 529}[reply[:8]])
		_, _ = w.Write([]byte(reply[9:]))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(reply))
}

func newClaudeHandler(t *testing.T, replies ...string) (*Handler, *fakeClaude) {
	t.Helper()
	fake := &fakeClaude{t: t, replies: replies}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	t.Setenv("ANTHROPIC_BASE_URL", server.URL)
	t.Setenv("ANTHROPIC_API_KEY", "claude-key")
	return New(Options{Provider: "anthropic", Model: "claude-test", AppName: "my-home", Version: "test", Logger: quietLogger()}), fake
}

func TestClaudeSessionRunsToolsAndSpokenTurns(t *testing.T) {
	handler, fake := newClaudeHandler(t,
		`{"content":[{"type":"text","text":"Let me check."},{"type":"tool_use","id":"toolu_1","name":"get_current_time","input":{"time_zone":"UTC"}}],"stop_reason":"tool_use"}`,
		`{"content":[{"type":"text","text":"It is noon in UTC."}],"stop_reason":"end_turn"}`,
		`{"content":[{"type":"text","text":"Noon."}],"stop_reason":"end_turn"}`,
	)
	router := chi.NewRouter()
	handler.Mount(router)

	status := testRequest(router, nil, http.MethodGet, "/status", "")
	if !strings.Contains(status.Body.String(), `"provider":"Anthropic"`) || !strings.Contains(status.Body.String(), `"model":"claude-test"`) {
		t.Fatalf("status = %s", status.Body)
	}

	id, cookie := createTestSession(t, router)
	view := requireSession(t, testRequest(router, cookie, http.MethodPost, "/sessions/"+id+"/messages", `{"message":"What time is it?"}`), http.StatusOK)
	if reply := view.Messages[1]; reply.Text != "It is noon in UTC." || len(reply.Tools) != 1 || !reply.Tools[0].OK {
		t.Fatalf("unexpected reply: %#v", reply)
	}
	if _, err := handler.Reply(t.Context(), cookie.Value, id, "and now?"); err != nil {
		t.Fatal(err)
	}

	first, second, third := fake.seen[0], fake.seen[1], fake.seen[2]
	if first.Model != "claude-test" || len(first.System) != 1 || first.System[0].CacheControl == nil || first.ToolChoice != nil {
		t.Errorf("first request = %#v", first)
	}
	if len(first.Tools) == 0 || first.Tools[len(first.Tools)-1].CacheControl == nil || first.Tools[0].InputSchema == nil {
		t.Errorf("tools were not described or cached: %#v", first.Tools)
	}
	if len(first.Messages) != 1 || first.Messages[0].Content[0]["text"] != "What time is it?" || first.Messages[0].Content[0]["cache_control"] == nil {
		t.Errorf("first messages = %#v", first.Messages)
	}

	// The tool result answers the replayed tool call in the next user message.
	if len(second.Messages) != 3 || second.Messages[1].Role != "assistant" || second.Messages[1].Content[1]["id"] != "toolu_1" {
		t.Fatalf("second messages = %#v", second.Messages)
	}
	result := second.Messages[2].Content[0]
	if second.Messages[2].Role != "user" || result["type"] != "tool_result" || result["tool_use_id"] != "toolu_1" || !strings.Contains(result["content"].(string), "UTC") {
		t.Errorf("tool result = %#v", result)
	}

	// A spoken turn carries the voice instructions before the words.
	last := third.Messages[len(third.Messages)-1]
	if len(third.Messages) != 5 || last.Role != "user" || len(last.Content) != 2 ||
		!strings.Contains(last.Content[0]["text"].(string), spokenInstructions) || last.Content[1]["text"] != "and now?" {
		t.Errorf("spoken turn = %#v", last)
	}
	for _, message := range third.Messages[:len(third.Messages)-1] {
		for _, block := range message.Content {
			if block["cache_control"] != nil {
				t.Errorf("only the last block is a cache breakpoint: %#v", third.Messages)
			}
		}
	}
}

func TestClaudeWrapUpForbidsTools(t *testing.T) {
	handler, fake := newClaudeHandler(t, `{"content":[{"type":"text","text":"Done so far."}],"stop_reason":"end_turn"}`)
	definitions := []toolDefinition{{name: "get_current_time", description: "Time.", schema: json.RawMessage(`{"type":"object"}`)}}
	if _, err := handler.agent.model.complete(t.Context(), []conversationItem{{userText: "Hi"}}, definitions, false); err != nil {
		t.Fatal(err)
	}
	if choice := fake.seen[0].ToolChoice; choice["type"] != "none" || len(fake.seen[0].Tools) != 1 {
		t.Errorf("wrap-up request = %#v", fake.seen[0])
	}
}

func TestClaudeErrorsNameTheSetting(t *testing.T) {
	handler, _ := newClaudeHandler(t,
		`HTTP 404 {"type":"error","error":{"type":"not_found_error","message":"model: claude-test"}}`,
		`HTTP 529 {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
	)
	_, err := handler.agent.model.complete(t.Context(), []conversationItem{{userText: "Hi"}}, nil, true)
	status, message := turnError(err)
	if status != http.StatusBadGateway || !strings.Contains(message, "claude-test") || !strings.Contains(message, "ANTHROPIC_MODEL") || !strings.Contains(message, "agent.model") {
		t.Errorf("missing model: %d %s", status, message)
	}
	_, err = handler.agent.model.complete(t.Context(), []conversationItem{{userText: "Hi"}}, nil, true)
	if status, message := turnError(err); status != http.StatusServiceUnavailable || !strings.Contains(message, "overloaded") {
		t.Errorf("overloaded: %d %s", status, message)
	}
}

func TestProviderSetup(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_MODEL", "")
	unknown := New(Options{Provider: "gemini", Logger: quietLogger()})
	if !strings.Contains(unknown.SetupError(), "anthropic or openai") {
		t.Errorf("unknown provider error = %q", unknown.SetupError())
	}
	missing := New(Options{Provider: "Anthropic", Logger: quietLogger()})
	if missing.SetupError() != "Set ANTHROPIC_API_KEY in the server’s .env file and restart it." || missing.modelName != defaultAnthropicModel {
		t.Errorf("missing key: %q, model %q", missing.SetupError(), missing.modelName)
	}
	t.Setenv("ANTHROPIC_MODEL", "claude-from-env")
	if fromEnv := New(Options{Provider: "anthropic", Key: "k", Logger: quietLogger()}); fromEnv.modelName != "claude-from-env" || fromEnv.SetupError() != "" {
		t.Errorf("env model = %q, %q", fromEnv.modelName, fromEnv.SetupError())
	}
}
