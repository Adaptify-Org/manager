package tests

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// External clients get one live Process and their permitted tools. A client
// never becomes an echo target. Disconnecting releases the Actor.
// Verifies: F1.12, F2.8.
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
		if _, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list", Arguments: map[string]string{}}); err != nil {
			t.Fatal(err)
		}
		if err := cs.Close(); err != nil {
			t.Fatal(err)
		}
		if s.registry().Live("guest") != nil {
			t.Fatal("disconnected client still owns the Actor")
		}
	}
	contains(t, s.run("history", "guest"), "stopped")
	contains(t, s.run("stats", "guest"), "manager.list=2", "0/2 runs")
	s.checkPrivate()
}
