package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxMCPTools = 48

var (
	mcpServerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,23}$`)
	modelToolName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

type mcpServer struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	TokenEnv string `json:"tokenEnv,omitempty"`
	token    string
}

func parseMCPServers(value string) ([]mcpServer, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	var servers []mcpServer
	if err := json.Unmarshal([]byte(value), &servers); err != nil {
		return nil, errors.New("AGENT_MCP_SERVERS must be a JSON array.")
	}
	if len(servers) > 4 {
		return nil, errors.New("Configure up to four MCP servers for this POC.")
	}
	names := make(map[string]bool)
	for i := range servers {
		server := &servers[i]
		if !mcpServerName.MatchString(server.Name) || names[server.Name] {
			return nil, errors.New("MCP server names must be unique and use letters, numbers, or hyphens.")
		}
		names[server.Name] = true
		endpoint, err := url.Parse(server.URL)
		if err != nil || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Fragment != "" ||
			(endpoint.Scheme != "http" && endpoint.Scheme != "https") {
			return nil, fmt.Errorf("MCP server %q needs a valid HTTP or HTTPS endpoint without embedded credentials.", server.Name)
		}
		if server.TokenEnv != "" {
			server.token = strings.TrimSpace(os.Getenv(server.TokenEnv))
			if server.token == "" {
				return nil, fmt.Errorf("Set the token environment variable configured for MCP server %q.", server.Name)
			}
		}
	}
	return servers, nil
}

func (a *agent) tools(ctx context.Context) ([]tool, []string, func()) {
	catalog := append([]tool(nil), a.native...)
	var notices []string
	var sessions []*mcp.ClientSession
	for _, server := range a.mcp {
		remaining := maxMCPTools - (len(catalog) - len(a.native))
		if remaining == 0 {
			notices = append(notices, "The MCP tool limit was reached.")
			break
		}

		entries, session, err := discoverMCPTools(ctx, server, remaining)
		if err != nil {
			a.logger.Warn("MCP discovery failed", "server", server.Name, "error", err)
			notices = append(notices, "Could not load tools from "+server.Name+".")
			continue
		}
		sessions = append(sessions, session)
		catalog = append(catalog, entries...)
	}
	return catalog, notices, func() {
		for _, session := range sessions {
			_ = session.Close()
		}
	}
}

func discoverMCPTools(parent context.Context, server mcpServer, limit int) ([]tool, *mcp.ClientSession, error) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()

	client := mcp.NewClient(&mcp.Implementation{Name: "my-home", Version: "1"}, &mcp.ClientOptions{
		Capabilities:   &mcp.ClientCapabilities{},
		MultiRoundTrip: &mcp.MultiRoundTripOptions{Disabled: true},
	})
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: server.URL,
		HTTPClient: &http.Client{
			Transport:     bearerTransport{token: server.token},
			CheckRedirect: rejectRedirect,
			Timeout:       12 * time.Second,
		},
		DisableStandaloneSSE: true,
		MaxEventSize:         1 << 20,
		MaxRetries:           -1,
	}, nil)
	if err != nil {
		return nil, nil, err
	}

	var entries []tool
	names := make(map[string]bool)
	for remote, err := range session.Tools(ctx, nil) {
		if err != nil {
			_ = session.Close()
			return nil, nil, err
		}
		name := "mcp_" + server.Name + "_" + remote.Name
		if !modelToolName.MatchString(name) {
			digest := sha256.Sum256([]byte(remote.Name))
			name = fmt.Sprintf("mcp_%s_%x", server.Name, digest[:12])
		}
		if names[name] {
			continue
		}
		names[name] = true
		schema, err := json.Marshal(remote.InputSchema)
		if err != nil || len(schema) > 16<<10 || len(schema) == 0 || schema[0] != '{' {
			continue
		}
		entries = append(entries, tool{
			definition: toolDefinition{
				name: name, description: limitText(remote.Description, 2048), schema: schema,
			},
			source: "MCP · " + server.Name,
			run: func(ctx context.Context, args map[string]any) (string, error) {
				return callMCPTool(ctx, session, remote.Name, args)
			},
		})
		if len(entries) == limit {
			break
		}
	}
	return entries, session, nil
}

func callMCPTool(ctx context.Context, session *mcp.ClientSession, name string, args map[string]any) (string, error) {
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "", errors.New("MCP tool request failed.")
	}
	if result.NeedsInput() {
		return "", errors.New("This MCP tool requires an interactive step unavailable in this chat.")
	}

	var output string
	if result.StructuredContent != nil {
		value, err := json.Marshal(result.StructuredContent)
		if err != nil {
			return "", errors.New("Could not decode structured MCP tool output.")
		}
		output = string(value)
	} else {
		var text []string
		for _, content := range result.Content {
			if part, ok := content.(*mcp.TextContent); ok {
				text = append(text, part.Text)
			}
		}
		output = strings.Join(text, "\n")
	}
	if result.IsError {
		return "MCP tool error: " + output, errors.New("MCP tool reported an error.")
	}
	if output == "" {
		return "The MCP tool returned no text or structured output.", nil
	}
	return output, nil
}

type bearerTransport struct{ token string }

func (t bearerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if t.token != "" {
		request = request.Clone(request.Context())
		request.Header.Set("Authorization", "Bearer "+t.token)
	}
	return http.DefaultTransport.RoundTrip(request)
}

func rejectRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}
