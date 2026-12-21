package agent

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/prasenjit-net/my-home/internal/auth"
)

func TestAgentSessionUsesNativeAndMCPTools(t *testing.T) {
	var mcpCalls atomic.Int32
	remote := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	type lookupArgs struct {
		Room string `json:"room"`
	}
	mcp.AddTool(remote, &mcp.Tool{Name: "lookup_room", Description: "Look up the name of a room."},
		func(_ context.Context, _ *mcp.CallToolRequest, args lookupArgs) (*mcp.CallToolResult, map[string]string, error) {
			mcpCalls.Add(1)
			if args.Room != "office" {
				t.Errorf("MCP received room %q", args.Room)
			}
			return nil, map[string]string{"room": "Office"}, nil
		})
	mcpHTTP := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return remote }, &mcp.StreamableHTTPOptions{Stateless: true})
	mcpEndpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mcp-test-token" {
			http.Error(w, "missing MCP authorization", http.StatusUnauthorized)
			return
		}
		mcpHTTP.ServeHTTP(w, r)
	}))
	defer mcpEndpoint.Close()

	var requests atomic.Int32
	openAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer openai-test-key" {
			t.Error("unexpected OpenAI request")
		}
		var body struct {
			Model string `json:"model"`
			Store bool   `json:"store"`
			Input []struct {
				Type      string          `json:"type"`
				CallID    string          `json:"call_id"`
				Output    string          `json:"output"`
				Encrypted string          `json:"encrypted_content"`
				CreatedBy string          `json:"created_by"`
				Content   json.RawMessage `json:"content"`
			} `json:"input"`
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode OpenAI request: %v", err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if body.Store || body.Model != "test-model" {
			t.Errorf("unexpected model or storage flag: %s %t", body.Model, body.Store)
		}
		names := make(map[string]bool)
		for _, tool := range body.Tools {
			names[tool.Name] = true
		}
		if !names["get_app_status"] || !names["mcp_rooms_lookup_room"] {
			t.Errorf("OpenAI did not receive both tool types: %#v", names)
		}

		w.Header().Set("Content-Type", "application/json")
		switch requests.Add(1) {
		case 1:
			_, _ = io.WriteString(w, `{"status":"completed","output":[
				{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"opaque","created_by":"fixture"},
				{"type":"function_call","call_id":"call_native","name":"get_app_status","arguments":"{}"},
				{"type":"function_call","call_id":"call_mcp","name":"mcp_rooms_lookup_room","arguments":"{\"room\":\"office\"}"}
			]}`)
		case 2:
			results := make(map[string]string)
			reasoningReplayed := false
			for _, item := range body.Input {
				if item.Type == "function_call_output" {
					results[item.CallID] = item.Output
				}
				reasoningReplayed = reasoningReplayed || (item.Type == "reasoning" && item.Encrypted == "opaque" && item.CreatedBy == "")
			}
			if !reasoningReplayed || !strings.Contains(results["call_native"], `"version":"test-build"`) ||
				!strings.Contains(results["call_mcp"], `"room":"Office"`) {
				t.Errorf("missing reasoning or tool results: %t %#v", reasoningReplayed, results)
			}
			sendModelText(w, "The room is Office.")
		case 3:
			if len(body.Input) < 3 || string(body.Input[0].Content) != `"Find the office"` ||
				string(body.Input[len(body.Input)-1].Content) != `"What did I ask?"` {
				t.Errorf("follow-up did not retain the original turn: %#v", body.Input)
			}
			sendModelText(w, "You asked to find the office.")
		default:
			t.Error("unexpected OpenAI request")
			http.Error(w, "unexpected request", http.StatusBadRequest)
		}
	}))
	defer openAI.Close()

	t.Setenv("MCP_TEST_TOKEN", "mcp-test-token")
	config, err := json.Marshal([]mcpServer{{Name: "rooms", URL: mcpEndpoint.URL, TokenEnv: "MCP_TEST_TOKEN"}})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Options{Key: "openai-test-key", Model: "test-model", MCPServers: string(config), AppName: "my-home", Version: "test-build", Logger: quietLogger()})
	handler.agent.model.(*openAIModel).endpoint = openAI.URL
	router := chi.NewRouter()
	handler.Mount(router)

	id, cookie := createTestSession(t, router)
	messageURL := "/sessions/" + id + "/messages"
	first := testRequest(router, cookie, http.MethodPost, messageURL, `{"message":"Find the office"}`)
	view := requireSession(t, first, http.StatusOK)
	if len(view.Messages) != 2 || view.Messages[1].Text != "The room is Office." || len(view.Messages[1].Tools) != 2 || mcpCalls.Load() != 1 {
		t.Fatalf("unexpected first turn: %#v", view)
	}
	for _, tool := range view.Messages[1].Tools {
		if !tool.OK {
			t.Errorf("tool did not succeed: %#v", tool)
		}
	}
	followUp := testRequest(router, cookie, http.MethodPost, messageURL, `{"message":"What did I ask?"}`)
	view = requireSession(t, followUp, http.StatusOK)
	if len(view.Messages) != 4 || view.Messages[3].Text != "You asked to find the office." {
		t.Fatalf("unexpected follow-up: %#v", view)
	}

	path := "/sessions/" + id
	someoneElse := &http.Cookie{Name: testUserCookie, Value: "usr_someone_else"}
	if got := testRequest(router, someoneElse, http.MethodGet, path, "").Code; got != http.StatusNotFound {
		t.Errorf("session was exposed to another user: %d", got)
	}
	if got := testRequest(router, nil, http.MethodPost, "/sessions", "").Code; got != http.StatusUnauthorized {
		t.Errorf("a session opened without a user: %d", got)
	}
	requireSession(t, testRequest(router, cookie, http.MethodGet, path, ""), http.StatusOK)
	if got := testRequest(router, cookie, http.MethodDelete, path, "").Code; got != http.StatusNoContent {
		t.Errorf("close status = %d", got)
	}
	if got := testRequest(router, cookie, http.MethodGet, path, "").Code; got != http.StatusNotFound {
		t.Errorf("closed session lookup returned %d", got)
	}
	nextID, _ := createTestSession(t, router)
	if nextID == id {
		t.Fatal("new session reused the closed session ID")
	}
}

func TestCloseSessionCancelsInFlightTurn(t *testing.T) {
	handler := New(Options{Key: "test-key", AppName: "my-home", Version: "test", Logger: quietLogger()})
	started := make(chan struct{})
	handler.agent.model = modelFunc(func(ctx context.Context, _ []conversationItem, _ []toolDefinition, _ bool) (completion, error) {
		close(started)
		<-ctx.Done()
		return completion{}, ctx.Err()
	})
	router := chi.NewRouter()
	handler.Mount(router)
	id, cookie := createTestSession(t, router)
	path := "/sessions/" + id

	result := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		result <- testRequest(router, cookie, http.MethodPost, path+"/messages", `{"message":"Wait"}`)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("turn never started")
	}
	if got := testRequest(router, cookie, http.MethodPost, path+"/messages", `{"message":"Second"}`).Code; got != http.StatusConflict {
		t.Errorf("concurrent send status = %d", got)
	}
	if got := testRequest(router, cookie, http.MethodDelete, path, "").Code; got != http.StatusNoContent {
		t.Errorf("close status = %d", got)
	}
	select {
	case response := <-result:
		if response.Code != http.StatusNotFound {
			t.Errorf("cancelled turn returned %d", response.Code)
		}
	case <-time.After(time.Second):
		t.Fatal("closing the session did not cancel the turn")
	}
}

func TestOpenAIUnavailableModelError(t *testing.T) {
	adapter := openAIModel{
		key: "test-key", model: "retired-model", endpoint: openAIResponses,
		http: &http.Client{Transport: modelTransport(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Body:       io.NopCloser(strings.NewReader(`{"error":{"code":"model_not_found","message":"provider-only detail"}}`)),
			}, nil
		})},
	}
	_, err := adapter.complete(t.Context(), []conversationItem{{userText: "Hi"}}, nil, true)
	if err == nil || !strings.Contains(err.Error(), "model_not_found") {
		t.Fatalf("expected a model availability error, got %v", err)
	}
	status, message := turnError(err)
	if status != http.StatusBadGateway || !strings.Contains(message, "retired-model") ||
		!strings.Contains(message, "OPENAI_MODEL") || strings.Contains(message, "provider-only detail") {
		t.Fatalf("unexpected agent error: %d %s", status, message)
	}
}

type modelTransport func(*http.Request) (*http.Response, error)

func (f modelTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func sendModelText(w http.ResponseWriter, text string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status": "completed", "output": []any{map[string]any{
			"type": "message", "role": "assistant", "phase": "final_answer",
			"content": []map[string]string{{"type": "output_text", "text": text}},
		}},
	})
}

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// createTestSession opens a session as a test user. The cookie stands in for
// sign-in: testRequest puts its value in the request context as the user ID.
func createTestSession(t *testing.T, router http.Handler) (string, *http.Cookie) {
	t.Helper()
	cookie := &http.Cookie{Name: testUserCookie, Value: "usr_owner"}
	response := testRequest(router, cookie, http.MethodPost, "/sessions", "")
	view := requireSession(t, response, http.StatusCreated)
	if len(view.Messages) != 0 || len(response.Result().Cookies()) != 0 {
		t.Fatalf("invalid blank session: %#v", view)
	}
	return view.ID, cookie
}

const testUserCookie = "test_user"

func requireSession(t *testing.T, response *httptest.ResponseRecorder, wantStatus int) sessionView {
	t.Helper()
	var view sessionView
	if response.Code != wantStatus {
		t.Fatalf("session status = %d, want %d: %s", response.Code, wantStatus, response.Body)
	}
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil || view.ID == "" {
		t.Fatalf("invalid session response: %v: %s", err, response.Body)
	}
	return view
}

func testRequest(router http.Handler, cookie *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if cookie != nil && cookie.Name == testUserCookie {
		request = request.WithContext(auth.WithUser(request.Context(), auth.User{ID: cookie.Value}, "session"))
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

type modelFunc func(context.Context, []conversationItem, []toolDefinition, bool) (completion, error)

func (f modelFunc) complete(ctx context.Context, items []conversationItem, tools []toolDefinition, useTools bool) (completion, error) {
	return f(ctx, items, tools, useTools)
}
