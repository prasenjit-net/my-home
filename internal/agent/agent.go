package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/prasenjit-net/my-home/internal/tasks"
)

const (
	maxToolRounds = 8
	maxToolCalls  = 16
	maxHistory    = 256 << 10
	maxToolOutput = 12 << 10
)

// toolLimitOutput answers the calls left over when a turn runs out of tool
// budget. The model then answers without tools.
const toolLimitOutput = "Not run: this turn reached its tool-call limit. Answer now without tools: say briefly what was done and what is left, and that the user can say continue."

var (
	errToolLimit    = errors.New("agent tool-call limit reached")
	errHistoryLimit = errors.New("agent context limit reached")
)

type model interface {
	// complete asks for the next step. With useTools false the model must
	// answer in text, though tools are still described: the history may
	// contain earlier calls to them.
	complete(ctx context.Context, history []conversationItem, tools []toolDefinition, useTools bool) (completion, error)
}

// The agent owns user messages and tool outputs. The adapter owns the opaque
// model items needed to replay assistant messages, tool calls, and reasoning.
type conversationItem struct {
	userText string
	// spoken marks a user message that came from the voice conversation: the
	// model is asked to answer it briefly, in words meant to be heard.
	spoken      bool
	callID      string
	toolOutput  string
	modelOutput json.RawMessage
}

type completion struct {
	text  string
	items []conversationItem
	calls []toolCall
}

type toolCall struct {
	id, name, arguments string
}

type toolDefinition struct {
	name, description string
	schema            json.RawMessage
}

type tool struct {
	definition toolDefinition
	source     string
	// mutating tools commit changes. When one succeeds and the turn later
	// fails, the session keeps the exchange so the model knows what happened.
	mutating bool
	run      func(context.Context, map[string]any) (string, error)
}

type toolActivity struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	OK     bool   `json:"ok"`
}

type chatMessage struct {
	Role    string         `json:"role"`
	Text    string         `json:"text"`
	Spoken  bool           `json:"spoken,omitempty"`
	Tools   []toolActivity `json:"tools,omitempty"`
	Notices []string       `json:"notices,omitempty"`
}

type agent struct {
	model  model
	native []tool
	mcp    []mcpServer
	logger *slog.Logger
}

// run answers one user message. On error it returns a nil history, unless a
// mutating tool committed a change: then it returns the history so far, with
// every tool call answered, and a reply naming what was saved.
func (a *agent) run(ctx context.Context, previous []conversationItem, text string, spoken bool) ([]conversationItem, chatMessage, error) {
	history := append(previous, conversationItem{userText: text, spoken: spoken})
	if exceedsHistory(history) {
		return nil, chatMessage{}, errHistoryLimit
	}

	catalog, notices, closeMCP := a.tools(ctx)
	defer closeMCP()
	definitions := make([]toolDefinition, 0, len(catalog))
	byName := make(map[string]tool, len(catalog))
	for _, entry := range catalog {
		definitions = append(definitions, entry.definition)
		byName[entry.definition.name] = entry
	}

	reply := chatMessage{Role: "assistant", Notices: notices}
	var committed []string
	fail := func(err error, unanswered []toolCall, why string) ([]conversationItem, chatMessage, error) {
		if len(committed) == 0 {
			return nil, chatMessage{}, err
		}
		for _, call := range unanswered {
			history = append(history, conversationItem{callID: call.id, toolOutput: "Not run: " + why})
		}
		reply.Text = "This turn failed after saving changes: " + strings.Join(committed, "; ") + ". Check them before asking again."
		return history, reply, err
	}
	for round := 0; round <= maxToolRounds; round++ {
		result, err := a.model.complete(ctx, history, definitions, true)
		if err != nil {
			return fail(err, nil, "")
		}
		history = append(history, result.items...)
		if exceedsHistory(history) {
			return fail(errHistoryLimit, result.calls, "the context limit was reached.")
		}
		if len(result.calls) == 0 {
			reply.Text = result.text
			return history, reply, nil
		}
		if round == maxToolRounds || len(reply.Tools)+len(result.calls) > maxToolCalls {
			// Out of tool budget: answer the pending calls as not run and ask
			// once more, with no tools, so the user hears what was done and
			// what is left instead of a bare error.
			for _, call := range result.calls {
				history = append(history, conversationItem{callID: call.id, toolOutput: toolLimitOutput})
			}
			wrap, err := a.model.complete(ctx, history, definitions, false)
			if err != nil || wrap.text == "" || len(wrap.calls) > 0 {
				return fail(errToolLimit, nil, "")
			}
			history = append(history, wrap.items...)
			if exceedsHistory(history) {
				return fail(errHistoryLimit, nil, "")
			}
			reply.Text = wrap.text
			reply.Notices = append(reply.Notices, "The agent reached its tool-call limit for this turn. Say “continue” to let it carry on.")
			return history, reply, nil
		}

		for i, call := range result.calls {
			if err := ctx.Err(); err != nil {
				return fail(err, result.calls[i:], "the turn ended first.")
			}
			entry := byName[call.name]
			output, runErr := runTool(ctx, entry, call.arguments)
			if runErr != nil && output == "" {
				output = runErr.Error()
			}
			if runErr == nil && entry.mutating {
				if note := commitNote(output); note != "" {
					committed = append(committed, note)
				}
			}
			reply.Tools = append(reply.Tools, toolActivity{Name: call.name, Source: entry.source, OK: runErr == nil})
			history = append(history, conversationItem{callID: call.id, toolOutput: limitText(output, maxToolOutput)})
		}
		if exceedsHistory(history) {
			return fail(errHistoryLimit, nil, "")
		}
	}
	return fail(errToolLimit, nil, "")
}

// commitNote reads the "note" a mutating tool includes in its JSON output.
func commitNote(output string) string {
	var result struct {
		Note string `json:"note"`
	}
	_ = json.Unmarshal([]byte(output), &result)
	return result.Note
}

func exceedsHistory(history []conversationItem) bool {
	size := 0
	for _, item := range history {
		size += len(item.userText) + len(item.callID) + len(item.toolOutput) + len(item.modelOutput)
	}
	return size > maxHistory
}

func runTool(ctx context.Context, entry tool, arguments string) (string, error) {
	if entry.run == nil {
		return "", errors.New("Tool is not available.")
	}
	var args map[string]any
	decoder := json.NewDecoder(strings.NewReader(arguments))
	decoder.UseNumber()
	if !json.Valid([]byte(arguments)) || decoder.Decode(&args) != nil || args == nil {
		return "", errors.New("Tool arguments must be a JSON object.")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return entry.run(ctx, args)
}

func limitText(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}
	return strings.ToValidUTF8(text[:maxBytes], "") + "\n[Output truncated]"
}

func nativeTools(appName, buildVersion string, taskService *tasks.Service) []tool {
	native := []tool{
		{
			definition: toolDefinition{
				name: "get_current_time", description: "Get the current time in UTC or an IANA time zone such as America/Los_Angeles.",
				schema: json.RawMessage(`{"type":"object","properties":{"time_zone":{"type":"string"}},"additionalProperties":false}`),
			},
			source: "Native",
			run: func(_ context.Context, args map[string]any) (string, error) {
				location := time.UTC
				if raw, exists := args["time_zone"]; exists {
					name, ok := raw.(string)
					if !ok || name == "" || name == "Local" || len(name) > 128 {
						return "", errors.New("Provide a valid IANA time zone.")
					}
					var err error
					location, err = time.LoadLocation(name)
					if err != nil {
						return "", errors.New("Unknown IANA time zone.")
					}
				}
				return time.Now().In(location).Format(time.RFC3339) + " (" + location.String() + ")", nil
			},
		},
		{
			definition: toolDefinition{
				name: "get_app_status", description: "Get the name and build version of the running my-home application.",
				schema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
			},
			source: "Native",
			run: func(_ context.Context, args map[string]any) (string, error) {
				if len(args) != 0 {
					return "", errors.New("This tool takes no arguments.")
				}
				var value bytes.Buffer
				err := json.NewEncoder(&value).Encode(map[string]string{"application": appName, "version": buildVersion})
				return value.String(), err
			},
		},
	}
	if taskService != nil {
		native = append(native, taskTools(taskService)...)
	}
	return native
}
