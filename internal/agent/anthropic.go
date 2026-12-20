package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	defaultAnthropicModel = "claude-opus-5-5"
	anthropicMessagesURL  = "https://api.anthropic.com/v1/messages"
	anthropicVersion      = "2023-06-01"
)

// anthropicModel calls Claude through the Anthropic Messages API.
type anthropicModel struct {
	key, model, endpoint, instructions string
	http                               *http.Client
}

// messagesEndpoint honors ANTHROPIC_BASE_URL, as the Anthropic SDKs do.
func messagesEndpoint(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return anthropicMessagesURL
	}
	return base + "/v1/messages"
}

type anthropicMessage struct {
	Role    string            `json:"role"`
	Content []json.RawMessage `json:"content"`
}

var ephemeral = map[string]string{"type": "ephemeral"}

func (m *anthropicModel) complete(ctx context.Context, history []conversationItem, tools []toolDefinition, useTools bool) (completion, error) {
	messages, err := anthropicMessages(history)
	if err != nil {
		return completion{}, err
	}
	type tool struct {
		Name         string            `json:"name"`
		Description  string            `json:"description"`
		InputSchema  json.RawMessage   `json:"input_schema"`
		CacheControl map[string]string `json:"cache_control,omitempty"`
	}
	payload := struct {
		Model      string             `json:"model"`
		MaxTokens  int                `json:"max_tokens"`
		System     []map[string]any   `json:"system"`
		Messages   []anthropicMessage `json:"messages"`
		Tools      []tool             `json:"tools,omitempty"`
		ToolChoice map[string]string  `json:"tool_choice,omitempty"`
	}{
		Model: m.model, MaxTokens: 3000, Messages: messages,
		// The instructions and tools are the same every turn: cache them.
		System: []map[string]any{{"type": "text", "text": m.instructions, "cache_control": ephemeral}},
	}
	for _, definition := range tools {
		payload.Tools = append(payload.Tools, tool{Name: definition.name, Description: definition.description, InputSchema: definition.schema})
	}
	if len(payload.Tools) > 0 {
		payload.Tools[len(payload.Tools)-1].CacheControl = ephemeral
		if !useTools {
			payload.ToolChoice = map[string]string{"type": "none"}
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return completion{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, m.endpoint, bytes.NewReader(body))
	if err != nil {
		return completion{}, err
	}
	request.Header.Set("x-api-key", m.key)
	request.Header.Set("anthropic-version", anthropicVersion)
	request.Header.Set("Content-Type", "application/json")
	response, err := m.http.Do(request)
	if err != nil {
		return completion{}, fmt.Errorf("Anthropic request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		var envelope struct {
			Error struct {
				Type string `json:"type"`
			} `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, 16<<10)).Decode(&envelope)
		return completion{}, &providerError{provider: "Anthropic", modelEnv: "ANTHROPIC_MODEL", status: response.StatusCode, code: envelope.Error.Type, model: m.model}
	}

	var result struct {
		Content    []json.RawMessage `json:"content"`
		StopReason string            `json:"stop_reason"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil {
		return completion{}, fmt.Errorf("decode Anthropic response: %w", err)
	}

	var answer completion
	var text []string
	for _, raw := range result.Content {
		var block struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		}
		if err := json.Unmarshal(raw, &block); err != nil {
			return completion{}, fmt.Errorf("decode Anthropic content block: %w", err)
		}
		switch block.Type {
		case "text":
			if value := strings.TrimSpace(block.Text); value != "" {
				text = append(text, value)
			}
		case "tool_use":
			if block.ID == "" || block.Name == "" {
				return completion{}, errors.New("Anthropic returned an incomplete tool call")
			}
			arguments := string(block.Input)
			if len(block.Input) == 0 || string(block.Input) == "null" {
				arguments = "{}"
			}
			answer.calls = append(answer.calls, toolCall{id: block.ID, name: block.Name, arguments: arguments})
		}
	}
	switch {
	case result.StopReason == "max_tokens" && len(answer.calls) > 0:
		return completion{}, errors.New("Anthropic response was cut off during a tool call")
	case result.StopReason == "refusal" && len(text) == 0:
		text = []string{"I can’t help with that request."}
	}
	answer.text = strings.Join(text, "\n\n")
	if answer.text == "" && len(answer.calls) == 0 {
		return completion{}, errors.New("Anthropic returned no answer or tool call")
	}
	if len(result.Content) > 0 {
		// Replay the assistant turn exactly, including any thinking blocks
		// and their signatures.
		output, err := json.Marshal(result.Content)
		if err != nil {
			return completion{}, err
		}
		answer.items = []conversationItem{{modelOutput: output}}
	}
	if result.StopReason == "refusal" && len(result.Content) == 0 {
		output, _ := json.Marshal([]map[string]string{{"type": "text", "text": answer.text}})
		answer.items = []conversationItem{{modelOutput: output}}
	}
	return answer, nil
}

// anthropicMessages turns the history into alternating user and assistant
// messages. Tool results answer the assistant's tool calls in the next user
// message, before any text.
func anthropicMessages(history []conversationItem) ([]anthropicMessage, error) {
	var messages []anthropicMessage
	add := func(role string, blocks ...json.RawMessage) {
		if last := len(messages) - 1; last >= 0 && messages[last].Role == role {
			messages[last].Content = append(messages[last].Content, blocks...)
			return
		}
		messages = append(messages, anthropicMessage{Role: role, Content: blocks})
	}
	block := func(value any) json.RawMessage {
		raw, _ := json.Marshal(value)
		return raw
	}
	for _, item := range history {
		switch {
		case item.modelOutput != nil:
			var blocks []json.RawMessage
			if err := json.Unmarshal(item.modelOutput, &blocks); err != nil {
				return nil, fmt.Errorf("replay Anthropic content: %w", err)
			}
			add("assistant", blocks...)
		case item.callID != "":
			add("user", block(map[string]string{"type": "tool_result", "tool_use_id": item.callID, "content": item.toolOutput}))
		default:
			if item.spoken {
				add("user", block(map[string]string{"type": "text", "text": "<voice_turn>" + spokenInstructions + "</voice_turn>"}))
			}
			add("user", block(map[string]string{"type": "text", "text": item.userText}))
		}
	}
	// Cache the conversation so far, so the next turn reads it from cache.
	if last := len(messages) - 1; last >= 0 && messages[last].Role == "user" {
		content := messages[last].Content
		var final map[string]any
		if err := json.Unmarshal(content[len(content)-1], &final); err == nil {
			final["cache_control"] = ephemeral
			content[len(content)-1] = block(final)
		}
	}
	return messages, nil
}
