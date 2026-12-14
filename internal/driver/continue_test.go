package driver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"manager/agent"
	"manager/internal/shell"
)

// continueEngine calls continue in a first run and replies in the next.
const continueEngine = `#!/bin/sh
test "$*" = version && exit 0
{ cat; echo; } >>"$DOCKER_AGENT_DATA_DIR/seen"
echo '{"type":"stream_started","session_id":"01234567-abcd-1234-dead-0123456789ab"}'
if tail -n 1 "$DOCKER_AGENT_DATA_DIR/seen" | grep -q '"continued":'; then
echo '{"type":"agent_choice","content":"reply"}'
else
echo '{"type":"agent_choice","content":"Saving. "}'
echo '{"type":"tool_call","tool_call":{"id":"c","function":{"name":"continue"}}}'
echo '{"type":"tool_call_response","tool_call_id":"c","result":{}}'
echo '{"type":"agent_choice","content":"discarded"}'
fi
echo '{"type":"token_usage","usage":{"cost":0.25,"context_length":900,"last_message":{"input_tokens":10,"output_tokens":5}}}'
echo '{"type":"stream_stopped","reason":"normal","finish_reason":"stop","session_id":"01234567-abcd-1234-dead-0123456789ab"}'
`

// continueTask prepares a task on continueEngine and reads the requests
// each run received.
func continueTask(t *testing.T) (*Task, string, func() []string) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "docker-agent")
	connections := "version: 2\naccounts:\n  main: {driver: docker-agent, executable: " + exe + ", config_dir: " + dir + "}\nconnections:\n  approved: {actor: chat, identity: app, role: chat, providers: [{name: codex, account: main, model: openai/gpt-5}]}\n"
	if os.WriteFile(exe, []byte(continueEngine), 0700) != nil || os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(connections), 0600) != nil {
		t.Fatal("cannot write the fixture")
	}
	a := agent.Actor{Identity: "app", Role: "chat", Connection: "approved", Agent: agent.Agentfile{Driver: "docker-agent", Model: "openai/gpt-5"}}
	task, err := Prepare(t.Context(), home, "chat", a, "brief", json.RawMessage(`{"prompt":"go"}`), nil, time.Minute, "")
	if err != nil {
		t.Fatal(err)
	}
	task.MCP = MCP{Executable: "/manager", Tools: []string{"continue"}}
	return task, home, func() []string {
		data, _ := os.ReadFile(filepath.Join(dir, "seen"))
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
}

// A fresh run of a task that continued gets the same role and request
// without the inbox, and a line with its number. It counts once it starts,
// and only a run that called continue asks the registry. Only the last
// reply counts; usage and the bytes sent add up while the context is the
// last run's.
// Verifies: F1.24.
func TestContinuedRun(t *testing.T) {
	task, _, seen := continueTask(t)
	task.Inbox = "\n\nInbox: private-inbox"
	task.Usage.InboxBytes = len(task.Inbox)
	var calls []string
	task.Chain = &Chain{
		Recorded: func() bool { calls = append(calls, "recorded"); return true },
		Next:     func() (bool, error) { calls = append(calls, "next"); return true, nil },
		Started: func(run int) error {
			calls = append(calls, fmt.Sprintf("run %d after %d", run, len(seen())))
			return nil
		},
	}
	out, err := task.Run(context.Background(), nil)
	runs := seen()
	if err != nil || string(out) != `"reply"` || len(runs) != 2 || !strings.Contains(runs[0], "private-inbox") ||
		runs[1] != `{"role":"brief","request":{"prompt":"go"},"continued":"This is run 2 of the same task, started fresh after continue. Only memory carries over from the earlier runs."}` ||
		!slices.Equal(calls, []string{"recorded", "next", "run 2 after 1"}) {
		t.Fatal(string(out), err, runs, calls)
	}
	u := task.Usage
	if u.ModelRuns != 2 || u.ModelCalls != 2 || u.Tokens.Input != 20 || u.Tokens.Output != 10 || *u.CostUSD != 0.5 || *u.ContextTokens != 900 {
		t.Fatal(u)
	}
	sent := *u.FramingBytes + u.PromptBytes + u.InboxBytes + u.MemoryBytes + u.SystemBytes + u.SchemaBytes + u.RoleBytes + u.HistoryBytes
	if u.InboxBytes != len(task.Inbox) || u.PromptBytes != 2*len("go") || u.RoleBytes != 2*len("brief") ||
		sent != 2*len(instruction)+len(runs[0])+len(runs[1]) {
		t.Fatal("the bytes sent do not cover both runs", u)
	}
}

// A fresh run waits for the last run's tool server to let go of the
// workspace, within a bound of its own. Past it the task fails as a busy
// workspace would, and the run that never started is not counted.
// Verifies: F1.24.
func TestHandOver(t *testing.T) {
	bound := handOver
	defer func() { handOver = bound }()
	for _, release := range []bool{false, true} {
		task, home, seen := continueTask(t)
		scope := sha256.Sum256([]byte("work"))
		task.Workspace = shell.Config{Persist: true}.Bind(home, scope)
		started := 0
		task.Chain = &Chain{
			Recorded: func() bool { return true },
			Next:     func() (bool, error) { return len(seen()) == 1, nil },
			Started:  func(int) error { started++; return nil },
		}
		if os.Mkdir(filepath.Join(home, "workspaces"), 0700) != nil {
			t.Fatal("no workspaces")
		}
		lock, err := os.OpenFile(filepath.Join(home, "workspaces", fmt.Sprintf("%x", scope))+".lock", os.O_RDWR|os.O_CREATE, 0600)
		if err != nil || syscall.Flock(int(lock.Fd()), syscall.LOCK_EX) != nil {
			t.Fatal("cannot hold the workspace", err)
		}
		handOver = 200 * time.Millisecond
		if release {
			handOver = 20 * time.Second
			time.AfterFunc(100*time.Millisecond, func() { lock.Close() })
		}
		out, err := task.Run(context.Background(), nil)
		lock.Close()
		if release && (err != nil || string(out) != `"reply"` || started != 1 || task.Usage.ModelRuns != 2 || len(seen()) != 2) {
			t.Fatal("no fresh run after the workspace was let go", err, started)
		}
		if !release && (err == nil || err.Error() != "workspace_failed" || started != 0 || task.Usage.ModelRuns != 0 || len(seen()) != 1) {
			t.Fatal("waited past the bound or counted a run that never started", err, started)
		}
	}
}

// Only an Actor granted a saved shell gets continue, on a team with the
// engine's compaction off. Every other team and binding stays as it was, an
// Actor whose grant has no shell included, and an online Agent started
// before compaction was off must restart.
// Verifies: F1.24.
func TestContinueTeams(t *testing.T) {
	read := func(dir, name string) string {
		data, _ := os.ReadFile(filepath.Join(dir, name+".yaml"))
		return string(data)
	}
	saved := connection{Model: "openai/gpt-5", ConfigDir: t.TempDir(), Shell: &shell.Config{Persist: true}, Providers: []Provider{{Name: "codex", Account: "main", Model: "openai/gpt-5"}}}
	plain := saved
	plain.Shell = &shell.Config{}
	for _, k := range []struct {
		c         connection
		tools     []string
		continues bool
	}{
		{saved, []string{"shell", "list"}, true},
		{saved, []string{"list"}, false},
		{plain, []string{"shell", "list"}, false},
	} {
		dir := filepath.Join(t.TempDir(), "teams")
		names, err := k.c.writeTeams(dir, MCP{Executable: "/manager", Tools: k.tools})
		all := ""
		for _, name := range names {
			all += read(dir, name)
		}
		if err != nil || k.c.continues(k.tools) != k.continues || slices.Contains(names, "codex-tools-continue") != k.continues ||
			strings.Contains(all, "session_compaction") != k.continues || strings.Contains(read(dir, "codex-tools"), "session_compaction") ||
			k.continues != strings.Contains(read(dir, "codex-tools-continue"), `"session_compaction":false`) {
			t.Fatal(k.tools, names, err)
		}
		if unchanged := k.c.agentBinding(k.tools) == teamsBinding(k.c.binding(), instruction); unchanged == k.continues {
			t.Fatal("restart rule", k.tools)
		}
	}
	task := Task{MCP: MCP{Tools: []string{"shell", "list", "continue"}}}
	if config, err := task.agentConfig(); err != nil || task.teamName() != "tools-continue" || !strings.Contains(string(config), `"session_compaction":false`) {
		t.Fatal("a task that continues kept compaction", err)
	}
}
