package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func controlHost(t *testing.T, s sandbox) {
	t.Helper()
	path := s.register("chat", "docker-agent")
	dir := t.TempDir()
	body := strings.Replace(chatCLI, "input=$(cat)", `input=$(cat)
case "$input" in *hold-secret*) exec sleep 15;; esac`, 1)
	exe := script(t, dir, "docker-agent", body)
	write(t, path, fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, accounts: [main]}
`, exe, dir))
	write(t, filepath.Join(s.dir, "compose.yaml"), `version: 1
identities: {app: {}}
roles: {chat: {brief: Registered instructions.}}
assignments: {app: [chat]}
actors:
  chat: {identity: app, role: chat, connection: approved, agentfile: Agentfile, limits: {concurrency: 2}}
  other: {identity: app, role: chat, connection: other, agentfile: Agentfile}
`)
	s.run("compose", "apply")
}

// Run through the actual stdio protocol. Wait for the first notification
// before inspecting and stopping that task on the same connection.
// Verifies: S1.7.1, S1.3.1, S2.6.1, S1.20.3.
func TestProcessAPI(t *testing.T) {
	s := newSandbox(t)
	controlHost(t, s)
	contains(t, s.run("inspect", "chat", "--json"), `"supports_process_api": true`)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	updates := make(chan *mcp.ProgressNotificationParams, 16)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			updates <- req.Params
		},
	})
	connect := func(name string) *mcp.ClientSession {
		cs, err := client.Connect(ctx, &mcp.CommandTransport{Command: s.command(ctx, "api", name), TerminateDuration: time.Second}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return cs
	}
	cs := connect("chat")
	defer cs.Close()
	other := connect("other")
	defer other.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 3 {
		t.Fatal(tools, err)
	}
	call := func(c *mcp.ClientSession, tool string, in any, token string) string {
		params := &mcp.CallToolParams{Name: tool, Arguments: in}
		if token != "" {
			params.SetProgressToken(token)
		}
		res, err := c.CallTool(ctx, params)
		if err != nil {
			return "transport: " + err.Error()
		}
		if res.IsError {
			return "refused"
		}
		data, _ := json.Marshal(res.StructuredContent)
		return string(data)
	}
	next := func(token, action string, seq float64) string {
		t.Helper()
		select {
		case p := <-updates:
			if p.ProgressToken != token || p.Progress != seq || strings.Contains(p.Message, "secret") {
				t.Fatal(p)
			}
			contains(t, p.Message, `"event":"`+action+`"`, `"actor":"chat"`)
			return p.Message
		case <-ctx.Done():
			t.Fatal("no progress", action)
			return ""
		}
	}
	in := map[string]any{"version": 1, "request_id": "job", "project": "demo", "workspace_id": strings.Repeat("a", 64),
		"input": map[string]string{"prompt": "hold-secret"}}
	done := make(chan string, 1)
	go func() { done <- call(cs, "run", in, "one") }()
	start := next("one", "start", 1)
	p := s.registry().Live("chat")
	if p == nil || !p.Stoppable || p.Project != "demo" || p.WorkspaceScope == "" {
		t.Fatal("missing reservation", p)
	}
	contains(t, start, p.ID, "job")
	lookup := map[string]string{"request_id": "job"}
	info := call(cs, "inspect", lookup, "")
	contains(t, info, p.ID, "running", "stoppable")
	if strings.Contains(info, "secret") || strings.Contains(info, p.WorkspaceScope) {
		t.Fatal("private data in inspection")
	}
	stop := map[string]string{"process_id": p.ID, "request_id": "job"}
	if call(other, "inspect", lookup, "") != "refused" || call(other, "stop", stop, "") != "refused" ||
		call(cs, "stop", map[string]string{"request_id": "wrong", "process_id": p.ID}, "") != "refused" {
		t.Fatal("crossed Actor or request boundary")
	}
	contains(t, call(cs, "run", in, "duplicate"), "duplicate_request", p.ID)
	contains(t, call(cs, "stop", stop, ""), "stopped", p.ID)
	contains(t, <-done, "interrupted", "stopped")
	contains(t, next("one", "stopped", 2), "interrupted")
	if call(cs, "stop", stop, "") != "refused" {
		t.Fatal("stale stop accepted")
	}
	in["request_id"] = "quick"
	in["input"] = map[string]string{"prompt": "secret-original"}
	in["workspace_id"] = "invalid"
	contains(t, call(cs, "run", in, ""), "invalid_request")
	delete(in, "workspace_id")
	// The tool's own schema refuses the old engine field, as any unknown
	// field, before Manager reads the request.
	in["engine"] = "codex"
	if got := call(cs, "run", in, ""); got != "refused" {
		t.Fatal("the old engine field was accepted", got)
	}
	delete(in, "engine")
	in["model"] = "anthropic/claude-test"
	contains(t, call(cs, "run", in, ""), "model_unavailable", "no_account")
	in["model"], in["account"] = "openai/gpt-5", "main"
	contains(t, call(cs, "run", in, "two"), "secret-response", "succeeded", "main", "openai/gpt-5")
	next("two", "start", 1)
	contains(t, next("two", "succeeded", 2), `"tokens":65`)
	info = call(cs, "inspect", map[string]string{"request_id": "quick"}, "")
	contains(t, info, "succeeded", "tokens")
	if strings.Contains(info, "secret") || len(s.registry().Processes) != 2 {
		t.Fatal(info)
	}
	// A stale client must never pass its next prompt to a rebound Actor.
	file := filepath.Join(s.dir, "compose.yaml")
	doc, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	write(t, file, strings.Replace(string(doc), "Registered instructions.", "New role.", 1))
	s.run("compose", "apply")
	in["request_id"] = "stale"
	for _, token := range []string{"", "progress"} {
		contains(t, call(cs, "run", in, token), "revision_changed")
	}
	if len(s.registry().Processes) != 2 {
		t.Fatal("stale connection started a Process")
	}
	s.checkPrivate()
}
