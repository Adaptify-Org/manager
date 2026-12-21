package tests

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// External clients get one live Process and their permitted tools. A client
// never becomes an echo target or gets a meter. Disconnecting releases the Actor.
// Verifies: F1.12, F2.8, F2.16, F2.17, S1.7.1, F1.22.
func TestExternalClient(t *testing.T) {
	s := newSandbox(t)
	write(t, filepath.Join(s.dir, "Guest"), strings.Replace(messageAgent, "echo", "mcp", 1))
	doc := strings.Replace(messageTeam, "actors:\n", "actors:\n  guest: {identity: app, role: builder, agentfile: Guest, networks: [team]}\n", 1)
	messageSetup(s, doc)
	contains(t, s.run("ps", "--check", "--filter", "driver=mcp"), "guest", "needs client")
	ctx := t.Context()
	if r := s.task("guest", chatRequest("direct", "valid"), false); r.Error != "client_required" || r.ProcessID != "" {
		t.Fatal(r)
	}
	for i := 0; i < 2; i++ {
		client := mcp.NewClient(&mcp.Implementation{Name: "guest", Version: "1"}, nil)
		connect := func() (*mcp.ClientSession, error) {
			return client.Connect(ctx, &mcp.CommandTransport{Command: s.command(ctx, "mcp", "guest"), TerminateDuration: time.Second}, nil)
		}
		cs, err := connect()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cs.Close() })
		if other, err := connect(); err == nil {
			other.Close()
			t.Fatal("accepted a second client")
		}
		if s.registry().Live("guest") == nil || strings.Contains(s.run("call", "builder", "manager.list", "{}"), "guest") {
			t.Fatal("incorrect client registration")
		}
		contains(t, cs.InitializeResult().Instructions, "reviewer")
		tools, err := cs.ListTools(ctx, nil)
		if err != nil || len(tools.Tools) != 2 {
			t.Fatal(tools, err)
		}
		for _, tool := range tools.Tools {
			if tool.Name != "list" && tool.Name != "send" {
				t.Fatal("unexpected agent tool", tool.Name)
			}
		}
		result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list", Arguments: map[string]string{}})
		if err != nil {
			t.Fatal(err)
		}
		active := s.registry().Live("guest")
		u := active.Usage
		if len(result.Content) != 1 || u == nil || u.Tools["manager.list"] != 1 || u.MCP == nil ||
			u.MCP.DefinitionsBytes == nil || *u.MCP.DefinitionsBytes < 50 || u.MCP.InstructionsBytes == nil ||
			*u.MCP.InstructionsBytes != len(cs.InitializeResult().Instructions) ||
			u.MCP.Results != 1 || u.MCP.ResultBytes != len(result.Content[0].(*mcp.TextContent).Text) {
			t.Fatalf("wrong MCP measurements in registry %s", s.run("stats", "guest", "--json"))
		}
		contains(t, s.run("stats", "--live", "--count", "1"), "1 running", "guest", "manager.list=1", "unavailable")
		trace := s.run("trace", active.ID)
		contains(t, trace, "mcp_definitions", "mcp_instructions", "tool_results", "successful_results=1")
		if strings.Contains(trace, "Check the result.") {
			t.Fatal("leaked teammate directory")
		}
		if err := cs.Close(); err != nil {
			t.Fatal(err)
		}
		if s.registry().Live("guest") != nil {
			t.Fatal("disconnected client still owns the Actor")
		}
	}
	contains(t, s.run("history", "guest"), "stopped")
	if log := s.run("logs", "guest", "--json"); strings.Count(log, `"event":"tool_calls"`) != 2 || strings.Contains(log, "reviewer") {
		t.Fatal(log)
	}
	contains(t, s.run("stats", "guest"), "manager.list=2", "0/2 runs")
	s.checkPrivate()
}
