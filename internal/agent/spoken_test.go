package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestToolLimitEndsWithAnAnswer(t *testing.T) {
	handler := New(Options{Key: "test-key", AppName: "my-home", Version: "test", Logger: quietLogger()})
	calls := 0
	handler.agent.model = modelFunc(func(_ context.Context, items []conversationItem, tools []toolDefinition, useTools bool) (completion, error) {
		if !useTools {
			if len(tools) == 0 {
				t.Error("the wrap-up call did not describe the tools")
			}
			last := items[len(items)-1]
			if last.toolOutput != toolLimitOutput {
				t.Errorf("wrap-up call did not see the limit output: %#v", last)
			}
			return completion{text: "I checked the time several times; say continue to go on.", items: []conversationItem{{modelOutput: json.RawMessage(`{}`)}}}, nil
		}
		calls++
		id := "call-" + string(rune('a'+calls))
		return completion{
			items: []conversationItem{{modelOutput: json.RawMessage(`{}`)}},
			calls: []toolCall{{id: id, name: "get_current_time", arguments: `{}`}, {id: id + "2", name: "get_current_time", arguments: `{}`}},
		}, nil
	})
	router := chi.NewRouter()
	handler.Mount(router)
	id, cookie := createTestSession(t, router)

	view := requireSession(t, testRequest(router, cookie, http.MethodPost, "/sessions/"+id+"/messages", `{"message":"Loop"}`), http.StatusOK)
	reply := view.Messages[1]
	if !strings.Contains(reply.Text, "continue") || len(reply.Notices) != 1 || len(reply.Tools) != maxToolCalls {
		t.Fatalf("unexpected wrap-up reply: %#v", reply)
	}
}

func TestReplyMarksSpokenMessages(t *testing.T) {
	handler := New(Options{Key: "test-key", AppName: "my-home", Version: "test", Logger: quietLogger()})
	handler.agent.model = modelFunc(func(_ context.Context, items []conversationItem, _ []toolDefinition, _ bool) (completion, error) {
		if last := items[len(items)-1]; !last.spoken || last.userText != "what time is it" {
			t.Errorf("spoken message reached the model as %#v", last)
		}
		return completion{text: "It's half past ten.", items: []conversationItem{{modelOutput: json.RawMessage(`{}`)}}}, nil
	})
	router := chi.NewRouter()
	handler.Mount(router)
	id, cookie := createTestSession(t, router)

	if !handler.HasSession(cookie.Value, id) || handler.HasSession("someone-else-entirely-0000000", id) {
		t.Fatal("HasSession did not check the owner")
	}
	reply, err := handler.Reply(t.Context(), cookie.Value, id, "  what time is it ")
	if err != nil || reply.Text != "It's half past ten." {
		t.Fatalf("Reply = %#v, %v", reply, err)
	}
	view := requireSession(t, testRequest(router, cookie, http.MethodGet, "/sessions/"+id, ""), http.StatusOK)
	if len(view.Messages) != 2 || !view.Messages[0].Spoken || view.Messages[1].Spoken {
		t.Fatalf("transcript does not mark the spoken message: %#v", view.Messages)
	}

	var turnErr *TurnError
	if _, err := handler.Reply(t.Context(), "someone-else-entirely-0000000", id, "hi"); !errors.As(err, &turnErr) || turnErr.Status != http.StatusNotFound {
		t.Fatalf("another owner's reply = %v", err)
	}
}

func TestOpenAISendsSpokenInstructions(t *testing.T) {
	var input []map[string]any
	adapter := openAIModel{
		key: "test-key", model: "m", endpoint: openAIResponses,
		http: &http.Client{Transport: modelTransport(func(r *http.Request) (*http.Response, error) {
			var body struct {
				Input []map[string]any `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			input = body.Input
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
				`{"status":"completed","output":[{"type":"message","phase":"final_answer","content":[{"type":"output_text","text":"Done."}]}]}`,
			))}, nil
		})},
	}
	_, err := adapter.complete(t.Context(), []conversationItem{{userText: "typed"}, {userText: "spoken", spoken: true}}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(input) != 3 || input[0]["role"] != "user" || input[1]["role"] != "developer" ||
		input[1]["content"] != spokenInstructions || input[2]["content"] != "spoken" {
		t.Fatalf("unexpected input: %#v", input)
	}
}
