// Package services owns the local tool catalog and in-memory MCP transport.
package services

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

// HasService reports whether the host provides a named service.
func HasService(name string) bool { return name == "manager" || providers[name] != nil }

// HasTool reports whether the provider implements the requested operation.
func HasTool(service, tool string) bool {
	if service == "manager" {
		return tool == "send" || tool == "list" || tool == "request" || tool == "read" || tool == "workspace" || tool == "shell" || tool == "inbox" || tool == "board" || tool == "split"
	}
	return providers[service][tool] != nil
}

type textInput struct {
	Text string `json:"text"`
}

// Call exposes only the selected tool to a short-lived, in-memory MCP session.
func Call(service, tool, input string) (string, error) {
	fn := providers[service][tool]
	if fn == nil {
		return "", errors.New("MCP provider unavailable")
	}
	server := mcp.NewServer(&mcp.Implementation{Name: service, Version: "1.0.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: tool}, func(_ context.Context, _ *mcp.CallToolRequest, in textInput) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fn(in.Text)}}}, nil, nil
	})
	// The provider is an in-memory function that answers at once; the bound
	// only ends one that hangs, with room for a busy machine.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return call(ctx, server, tool, textInput{input})
}

func call(ctx context.Context, server *mcp.Server, tool string, input any) (string, error) {
	ct, st := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		return "", err
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "manager", Version: "0.1.0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		return "", err
	}
	defer cs.Close()
	result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: input})
	if err != nil {
		return "", err
	}
	// A reply may end with Manager's own line, as a second text item.
	var texts []string
	for _, content := range result.Content {
		if c, ok := content.(*mcp.TextContent); ok {
			texts = append(texts, c.Text)
		}
	}
	if result.IsError || len(texts) == 0 || len(texts) != len(result.Content) {
		return "", errors.New("MCP service did not return text")
	}
	return strings.Join(texts, "\n"), nil
}
