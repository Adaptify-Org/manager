package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"manager/runtime"
)

// One Actor lists a provider on a Docker Agent account and one on a Claude
// CLI account. A session moves between them on one runner and carries its
// earlier turns, each turn starts only its own account's engine and login
// folder, a signed-out account stops only its own provider, and the Actor
// is never kept online.
// Verifies: F1.10, S1.20.3.
func TestAccountTurns(t *testing.T) {
	s := newSandbox(t)
	engineHost(t, s)
	agentDir, claudeDir := realDir(t), realDir(t)
	// Each engine records its input and environment in its own login folder.
	agentExe := script(t, agentDir, "docker-agent", strings.Replace(chatCLI, "input=$(cat)", `input=$(cat)
printf '%s' "$input" > "$DOCKER_AGENT_DATA_DIR/input"
env > "$DOCKER_AGENT_DATA_DIR/environment"`, 1))
	claudeExe := script(t, claudeDir, "claude", strings.NewReplacer("input=$(cat)", `input=$(cat)
printf '%s' "$input" > "$CLAUDE_CONFIG_DIR/input"
env > "$CLAUDE_CONFIG_DIR/environment"`, `*'"prompt":"plain"'*)`, `*'"prompt":"plain"'*|*'Current request:\nplain"'*)`).Replace(claudeCLI))
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
  cli: {driver: claude, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, providers: [{name: codex, account: main, model: openai/gpt-5}, {name: claude, account: cli, model: anthropic/claude-sonnet-4-5}]}
`, agentExe, agentDir, claudeExe, claudeDir))
	type report struct {
		Providers []struct{ Name, Account, Model string }
		Readiness map[string]struct{ State, Reason string } `json:"engine_readiness"`
	}
	inspect := func() report {
		t.Helper()
		var r report
		raw := s.run("inspect", "chat", "--check", "--json")
		if json.Unmarshal([]byte(raw), &r) != nil || strings.Contains(raw, agentDir) || strings.Contains(raw, claudeDir) || strings.Contains(raw, "secret") {
			t.Fatal(raw)
		}
		return r
	}
	got := inspect()
	if len(got.Providers) != 2 || got.Providers[0].Account != "main" || got.Providers[1].Account != "cli" ||
		got.Readiness["codex"].State != "ready" || got.Readiness["claude"].State != "ready" {
		t.Fatal(got)
	}

	// One session: the Docker Agent turn, then the Claude CLI turn.
	turns := s.converse("chat", engineTurn("ask", "one", "codex", "secret-original"), engineTurn("next", "one", "claude", "plain"))
	accounts := map[string]string{}
	for _, p := range s.registry().Processes {
		accounts[p.ID] = p.Account
	}
	for i, want := range [][3]string{{"codex", "openai/gpt-5", "main"}, {"claude", "anthropic/claude-sonnet-4-5", "cli"}} {
		if r := turns[i]; r.Status != "succeeded" || r.Engine != want[0] || r.Model != want[1] || accounts[r.ProcessID] != want[2] ||
			r.RunnerID == "" || r.RunnerID != turns[0].RunnerID {
			t.Fatal(i, r)
		}
	}
	if turns[1].Text != "hello" || after(claudeArgs(t, claudeDir), "--model") != "claude-sonnet-4-5" {
		t.Fatal(turns[1])
	}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// The Claude CLI got the Docker Agent turn as earlier conversation.
	contains(t, read(filepath.Join(claudeDir, "input")), "Earlier turns", "secret-original", "secret-response", `Current request:\nplain`)
	// Each engine ran with its own account alone.
	agentEnv, claudeEnv := read(filepath.Join(agentDir, "environment")), read(filepath.Join(claudeDir, "environment"))
	contains(t, agentEnv, "DOCKER_AGENT_DATA_DIR="+agentDir)
	contains(t, claudeEnv, "CLAUDE_CONFIG_DIR="+claudeDir, "PATH="+claudeDir+":")
	if strings.Contains(agentEnv, claudeDir) || strings.Contains(agentEnv, "CLAUDE_CONFIG_DIR") ||
		strings.Contains(claudeEnv, agentDir) || strings.Contains(claudeEnv, "DOCKER_AGENT_DATA_DIR") {
		t.Fatal("an engine saw the other account")
	}

	// A signed-out Claude login stops only its own provider.
	write(t, filepath.Join(claudeDir, "signed-out"), "")
	if got := inspect(); got.Readiness["claude"].Reason != "login_required" || got.Readiness["codex"].State != "ready" {
		t.Fatal(got)
	}
	before := len(s.registry().Processes)
	if r := s.task("chat", engineTurn("out", "one", "claude", "plain"), false); r.Error != "login_required" || r.ProcessID != "" ||
		len(s.registry().Processes) != before {
		t.Fatal(r)
	}
	if r := s.task("chat", engineTurn("on", "one", "codex", "hi"), true); r.Engine != "codex" || r.RunnerID != turns[0].RunnerID {
		t.Fatal(r)
	}

	// The Actor is never kept online, and no process starts for it.
	before = len(s.registry().Processes)
	if out, err := s.command(t.Context(), "up", "chat").CombinedOutput(); err == nil || !strings.Contains(string(out), "one process per task") {
		t.Fatalf("kept a mixed Actor online: %s", out)
	}
	if processes := s.registry().Processes; len(processes) != before || slices.ContainsFunc(processes, func(p runtime.Process) bool { return p.Resident() }) {
		t.Fatal("up started a process")
	}
}

// An approval remembered on a turn of one account's provider does not apply
// to a turn on the other account's provider of the same runner.
// Verifies: S1.20.3.
func TestAccountApproval(t *testing.T) {
	dir, login := t.TempDir(), realDir(t)
	exe := filepath.Join(dir, "provider")
	if out, err := exec.Command("go", "build", "-o", exe, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	s := newSandbox(t)
	doc := strings.Replace(messageTeam, "actors:\n", "actors:\n  runner: {identity: app, role: builder, runner_instances: true, agentfile: Runner, connection: work, networks: [team]}\n", 1)
	write(t, filepath.Join(s.dir, "Runner"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [request]}\n")
	messageSetup(s, doc)
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
  cli: {driver: claude, executable: %q, config_dir: %q}
connections:
  work: {actor: runner, identity: app, role: builder, providers: [{name: codex, account: main, model: openai/gpt-5}, {name: claude, account: cli, model: anthropic/claude-test}], networks: [team], mcp: {manager: [request]}}
`, exe, dir, exe, login))
	ask := func(id, engine string, remember bool) {
		t.Helper()
		cmd := s.command(t.Context(), "run", "runner", "--json")
		cmd.Stdin = strings.NewReader(fmt.Sprintf(`{"version":1,"request_id":%q,"project":"one","workspace_id":%q,"engine":%q,"input":{"prompt":"check"}}`, id, strings.Repeat("a", 64), engine))
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if remember {
			q := pending(t, s)
			if q.RequestID != id {
				t.Fatal("permission belongs to another request")
			}
			s.run("approve", q.ID, "--always", "--confirm", q.Preview.Confirm)
		}
		if err := cmd.Wait(); err != nil || !strings.Contains(out.String(), `"engine":"`+engine+`"`) {
			t.Fatal(err, out.String())
		}
	}
	ask("first", "codex", true)
	ask("other", "claude", true)
	ask("again", "codex", false)
	ask("last", "claude", false)
	if len(s.registry().Permissions(false)) != 2 {
		t.Fatal("a remembered permission crossed accounts or was lost")
	}
}
