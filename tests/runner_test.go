package tests

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// The API supports instance isolation even if a particular Actor lacks a shell.
// An invalid or ambiguous ID must never fall back to the shared workspace.
// Verifies: S1.20.1.
func TestInstanceRequest(t *testing.T) {
	s := newSandbox(t)
	chatHost(t, s)
	inspect := s.run("inspect", "chat", "--json")
	contains(t, inspect, `"supports_workspace_id": true`)
	if strings.Contains(inspect, "shell_workspace") {
		t.Fatal("declared an ungranted shell")
	}
	valid := strings.Repeat("a", 64)
	for _, field := range []string{
		`null`, `42`, `""`, `"../other"`, fmt.Sprintf("%q", valid[:63]),
		fmt.Sprintf("%q", valid+"b"), fmt.Sprintf("%q", strings.ToUpper(valid)),
		fmt.Sprintf(`%q,"workspace_id":%q`, valid, valid),
	} {
		body := fmt.Sprintf(`{"version":1,"request_id":"bad","workspace_id":%s,"input":{"prompt":"hello"}}`, field)
		if r := s.task("chat", body, false); r.ProcessID != "" || r.Error != "invalid_request" {
			t.Fatal("invalid workspace started a task", r)
		}
	}
}

// A reconnect cannot switch instances or claim a session that began without
// an instance ID. Reject a switch even after an unsuccessful provider turn.
// Verifies: F1.13, S1.20.1.
func TestInstanceSession(t *testing.T) {
	s := newSandbox(t)
	chatHost(t, s)
	id := s.run("session", "chat", "--detach")
	t.Cleanup(func() { s.command(context.Background(), "session", "chat", "--close", id).Run() })
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	turn := func(request, workspace, prompt string) string {
		field := ""
		if workspace != "" {
			field = fmt.Sprintf(`"workspace_id":%q,`, workspace)
		}
		return fmt.Sprintf(`{"version":1,"request_id":%q,%s"input":{"prompt":%q}}`, request, field, prompt)
	}
	ask := func(request, workspace, prompt string) string {
		return s.input(turn(request, workspace, prompt), "session", "chat", "--resume", id, "--json")
	}
	contains(t, ask("failed", a, "invalid request"), "unexpected_tool")
	contains(t, ask("switch", b, "secret-original"), "session_changed")
	contains(t, ask("first", a, "secret-original"), "secret-response")
	contains(t, ask("drop", "", "follow-up"), "session_changed")
	contains(t, ask("again", a, "follow-up"), "remembered")
	out := s.input(turn("shared", "", "hi")+"\n"+turn("add", a, "hi"), "session", "chat", "--json")
	contains(t, out, `"result":"fresh"`, "session_changed")
	if len(s.registry().Processes) != 4 {
		t.Fatal("refused turns started a Process")
	}
	for _, p := range s.registry().Processes {
		if p.WorkspaceScope != "" {
			t.Fatal("completed process retained the workspace scope")
		}
	}
}
