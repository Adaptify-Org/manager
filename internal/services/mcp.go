package agent

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Only the host registers providers. Compose can select names, never URLs
// or commands. The first provider has no filesystem or network access.
// Satisfies: F1.4.
var providers = map[string]map[string]func(string) string{
	"text": {"uppercase": strings.ToUpper},
}

type textInput struct {
	Text string `json:"text"`
}

// CallTool connects the running Actor to a local MCP service. The server
// receives only the tool selected from this Process's effective grants.
func (a Access) CallTool(name, input string) (string, error) {
	service, tool, ok := strings.Cut(name, ".")
	if !ok || !contains(a.MCP[service], tool) {
		return "", errors.New("MCP tool unavailable to this Process")
	}
	fn := providers[service][tool]
	if fn == nil {
		return "", errors.New("MCP provider unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	server := mcp.NewServer(&mcp.Implementation{Name: service, Version: "1.0.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: tool}, func(_ context.Context, _ *mcp.CallToolRequest, in textInput) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fn(in.Text)}}}, nil, nil
	})
	ct, st := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		return "", err
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "agent-runtime", Version: "0.1.0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		return "", err
	}
	defer cs.Close()
	result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: textInput{input}})
	if err != nil {
		return "", err
	}
	if !result.IsError && len(result.Content) == 1 {
		if c, ok := result.Content[0].(*mcp.TextContent); ok {
			return c.Text, nil
		}
	}
	return "", errors.New("MCP service did not return text")
}
