package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const modelGrants = "[{name: codex, account: main, model: openai/gpt-5}, {name: claude, account: main, model: anthropic/claude-test}]"

func engineHost(t *testing.T, s sandbox) func(bool) {
	t.Helper()
	controlHost(t, s)
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	file := filepath.Join(s.dir, "compose.yaml")
	write(t, file, strings.Replace(read(file), "limits: {concurrency: 2}", "runner_instances: true, limits: {concurrency: 3}", 1))
	s.run("compose", "apply")
	path := s.run("connection", "path")
	base := read(path)
	return func(enabled bool) {
		profile := base
		if enabled {
			profile = strings.Replace(base, "[{name: codex, account: main, model: openai/gpt-5}]", modelGrants, 1)
		}
		write(t, path, profile)
	}
}

func engineTurn(id, project, engine, prompt string) string {
	return fmt.Sprintf(`{"version":1,"request_id":%q,"project":%q,"workspace_id":%q,"engine":%q,"input":{"prompt":%q}}`,
		id, project, strings.Repeat("a", 64), engine, prompt)
}

// AC-0008 keeps a stable runner while a new Process uses another model.
// Verifies: F1.13, S1.20.2, S1.20.3.
func TestEngineSelection(t *testing.T) {
	s := newSandbox(t)
	allow := engineHost(t, s)
	turn := engineTurn("start", "one", "claude", "hi")
	for _, raw := range []string{`null`, `""`, `"Other"`, `"codex","engine":"claude"`} {
		if got := s.task("chat", strings.Replace(turn, `"claude"`, raw, 1), false); got.Error != "invalid_request" {
			t.Fatal(got)
		}
	}
	allow(false)
	if got := s.task("chat", turn, false); got.Error != "engine_unavailable" || got.ProcessID != "" || got.Cause == nil || got.Cause.Reason != "not_approved" {
		t.Fatal(got, got.Cause)
	}
	allow(true)
	var report struct {
		Engines   []string
		Capacity  int                               `json:"runner_capacity"`
		Readiness map[string]struct{ State string } `json:"engine_readiness"`
	}
	raw := s.run("inspect", "chat", "--check", "--json")
	if json.Unmarshal([]byte(raw), &report) != nil || strings.Join(report.Engines, ",") != "codex,claude" ||
		report.Readiness["claude"].State != "ready" || report.Readiness["codex"].State != "ready" ||
		report.Capacity != 3 || strings.Contains(raw, "config_dir") {
		t.Fatal(raw)
	}
	a := s.task("chat", turn, true)
	b := s.task("chat", engineTurn("next", "one", "codex", "hi"), true)
	defaultTurn := strings.Replace(engineTurn("default", "one", "codex", "hi"), `"engine":"codex",`, "", 1)
	if c := s.task("chat", defaultTurn, true); c.Engine != b.Engine || c.Model != b.Model || c.RunnerID != b.RunnerID {
		t.Fatal("omitting the alias lost the registered default", c)
	}
	if a.Engine != "claude" || a.Model != "anthropic/claude-test" || b.Engine != "codex" || b.Model != "openai/gpt-5" ||
		a.RunnerID == "" || a.RunnerID != b.RunnerID || a.ProcessID == b.ProcessID {
		t.Fatal(a, b)
	}
	turns := s.converse("chat", engineTurn("ask", "one", "codex", "secret-original"),
		engineTurn("continue", "one", "claude", "continue"), engineTurn("back", "one", "codex", "again"))
	for i, engine := range []string{"codex", "claude", "codex"} {
		if r := turns[i]; r.Status != "succeeded" || r.Engine != engine || r.RunnerID != a.RunnerID || r.ProcessID == "" || r.BackendID != backendID {
			t.Fatal(r)
		}
	}
	if string(turns[1].Result) != `"remembered"` || turns[1].Text != "remembered" {
		t.Fatal(turns[1])
	}
	contains(t, s.run("stats", "--details", "--json"), `"driver": "docker-agent"`, `"engine": "claude"`, `"engine": "codex"`, `"model": "anthropic/claude-test"`)
	contains(t, s.run("stats", "--by", "model", "--json"), "docker-agent/anthropic/claude-test", "docker-agent/openai/gpt-5")
	s.checkPrivate()
}

// Reject every malformed grant before creating a Process or dispatching.
// Verifies: F1.10, S1.20.3.
func TestEngineGrant(t *testing.T) {
	s := newSandbox(t)
	engineHost(t, s)(true)
	path := s.run("connection", "path")
	base, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		strings.Replace(modelGrants, "name: claude", "name: codex", 1),
		strings.Replace(modelGrants, "name: claude", "name: Claude_1", 1),
		strings.Replace(modelGrants, "name: claude, ", "", 1),
		strings.Replace(modelGrants, "anthropic/claude-test", "openai/gpt-5", 1),
		strings.Replace(modelGrants, "anthropic/claude-test", "anthropic/../bad", 1),
		strings.Replace(modelGrants, "{name: claude, ", "{name: claude, executable: /bin/sh, ", 1),
	} {
		write(t, path, strings.Replace(string(base), modelGrants, invalid, 1))
		if got := s.task("chat", engineTurn("invalid", "one", "claude", "hi"), false); got.Error != "connection_invalid" || got.ProcessID != "" {
			t.Fatal("invalid grant accepted", got)
		}
	}
	// A docker-agent default whose model differs from the Agentfile.
	write(t, path, strings.Replace(string(base), "{name: codex, account: main, model: openai/gpt-5}", "{name: codex, account: main, model: openai/different}", 1))
	if got := s.task("chat", engineTurn("other-default", "one", "codex", "hi"), false); got.Error != "connection_denied" || got.ProcessID != "" ||
		got.Cause == nil || got.Cause.Reason != "model" {
		t.Fatal("mismatched default accepted", got, got.Cause)
	}
	if len(s.registry().Processes) != 0 {
		t.Fatal("invalid grant created a Process")
	}
}

// Verifies: S1.20.2, S1.20.3.
func TestEngineAdmission(t *testing.T) {
	s := newSandbox(t)
	engineHost(t, s)(true)
	ids := map[string]string{}
	for project, engine := range map[string]string{"one": "codex", "two": "claude", "three": "codex"} {
		cmd := s.command(t.Context(), "run", "chat", "--json")
		cmd.Stdin = strings.NewReader(engineTurn(project, project, engine, "hold-secret"))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if cmd.Wait() == nil {
				t.Error("stopped task reported success")
			}
		}()
		line, disconnect := s.watch("events", "--json", "--request-id", project)
		contains(t, line(), `"event":"start"`)
		disconnect()
		p := s.registry().Live("chat")
		if p == nil || p.RequestID != project || p.Engine != engine {
			t.Fatal("wrong process")
		}
		ids[project] = p.ID
		defer s.run("stop", p.ID, "--request-id", project)
	}
	if got := s.task("chat", engineTurn("conflict", "two", "codex", "hello"), false); got.Error != "runner_busy" || got.ProcessID != "" {
		t.Fatal("engine change bypassed busy guard", got)
	}
	contains(t, s.run("ps", "-q"), ids["one"], ids["two"], ids["three"])
	for _, report := range []string{s.run("inspect", "chat", "--json"), s.run("history", "chat"), s.run("list")} {
		if strings.Contains(report, "engine_binding") {
			t.Fatal("private binding in CLI output")
		}
		contains(t, report, `"engine": "claude"`)
	}
}
