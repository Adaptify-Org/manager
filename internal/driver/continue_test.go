package driver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"manager/agent"
	"manager/internal/shell"
)

// A fresh run of a task that continued gets the same role and request
// without the inbox, and a line with its number. Only the last reply
// counts, and usage adds up while the context is the last run's.
// Verifies: F1.24.
func TestContinuedRun(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	exe := filepath.Join(dir, "docker-agent")
	engine := `#!/bin/sh
test "$*" = version && exit 0
{ cat; echo; } >>"$DOCKER_AGENT_DATA_DIR/seen"
echo '{"type":"stream_started","session_id":"01234567-abcd-1234-dead-0123456789ab"}'
echo '{"type":"agent_choice","content":"reply"}'
echo '{"type":"token_usage","usage":{"cost":0.25,"context_length":900,"last_message":{"input_tokens":10,"output_tokens":5}}}'
echo '{"type":"stream_stopped","reason":"normal","finish_reason":"stop","session_id":"01234567-abcd-1234-dead-0123456789ab"}'
`
	connections := "version: 2\naccounts:\n  main: {driver: docker-agent, executable: " + exe + ", config_dir: " + dir + "}\nconnections:\n  approved: {actor: chat, identity: app, role: chat, providers: [{name: codex, account: main, model: openai/gpt-5}]}\n"
	if os.WriteFile(exe, []byte(engine), 0700) != nil || os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(connections), 0600) != nil {
		t.Fatal("cannot write the fixture")
	}
	a := agent.Actor{Identity: "app", Role: "chat", Connection: "approved", Agent: agent.Agentfile{Driver: "docker-agent", Model: "openai/gpt-5"}}
	task, err := Prepare(t.Context(), home, "chat", a, "brief", json.RawMessage(`{"prompt":"go"}`), nil, time.Minute, "")
	if err != nil {
		t.Fatal(err)
	}
	task.Inbox = "\n\nInbox: private-inbox"
	task.Next = func() (bool, error) {
		task.Usage.ModelRuns++
		return task.Usage.ModelRuns == 2, nil
	}
	task.Usage.ModelRuns = 1
	out, err := task.Run(context.Background(), nil)
	data, _ := os.ReadFile(filepath.Join(dir, "seen"))
	runs := strings.Split(strings.TrimSpace(string(data)), "\n")
	u := task.Usage
	if err != nil || string(out) != `"reply"` || len(runs) != 2 || !strings.Contains(runs[0], "private-inbox") ||
		runs[1] != `{"role":"brief","request":{"prompt":"go"},"continued":"This is run 2 of the same task, started fresh after continue. Only memory carries over from the earlier runs."}` {
		t.Fatal(string(out), err, runs)
	}
	if u.ModelCalls != 2 || u.Tokens.Input != 20 || u.Tokens.Output != 10 || *u.CostUSD != 0.5 || *u.ContextTokens != 900 || u.InboxBytes != 0 {
		t.Fatal(u)
	}
}

// Only an Actor granted a saved shell gets continue, on a team with the
// engine's compaction off. Every other team and binding stays as it was, and
// an online Agent started before compaction was off must restart.
// Verifies: F1.24.
func TestContinueTeams(t *testing.T) {
	read := func(dir, name string) string {
		data, _ := os.ReadFile(filepath.Join(dir, name+".yaml"))
		return string(data)
	}
	builder := agent.Actor{Networks: []string{"local"}, Agent: agent.Agentfile{Driver: "docker-agent", Model: "openai/gpt-5", MCP: map[string][]string{"manager": {"shell"}}}}
	reader := builder
	reader.Agent.MCP = map[string][]string{"manager": {"list"}}
	c := connection{Model: "openai/gpt-5", ConfigDir: t.TempDir(), Shell: &shell.Config{Persist: true}, Providers: []Provider{{Name: "codex", Account: "main", Model: "openai/gpt-5"}}}
	if !notebook(c, builder) || notebook(c, reader) || notebook(connection{Shell: &shell.Config{}}, builder) {
		t.Fatal("continue reaches an Actor without notes")
	}
	for _, persist := range []bool{false, true} {
		c.notes = persist
		dir := filepath.Join(t.TempDir(), "teams")
		names, err := c.writeTeams(dir, MCP{Executable: "/manager", Tools: []string{"shell", "list"}})
		want := []string{"codex-plain", "codex-tools", "codex-review"}
		if persist {
			want = []string{"codex-plain", "codex-tools", "codex-tools-continue", "codex-review"}
		}
		if err != nil || !slices.Equal(names, want) || strings.Contains(read(dir, "codex-tools")+read(dir, "codex-review"), "session_compaction") ||
			persist != strings.Contains(read(dir, "codex-tools-continue"), `"session_compaction":false`) {
			t.Fatal(persist, names, err)
		}
		if unchanged := c.agentBinding() == teamsBinding(c.binding(), instruction); unchanged == persist {
			t.Fatal("restart rule", persist)
		}
	}
	task := Task{MCP: MCP{Tools: []string{"shell", "list", "continue"}}}
	if config, err := task.agentConfig(); err != nil || task.teamName() != "tools-continue" || !strings.Contains(string(config), `"session_compaction":false`) {
		t.Fatal("a task that continues kept compaction", err)
	}
}
