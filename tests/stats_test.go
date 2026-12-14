package tests

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"manager/internal/usage"
)

// Two Actors share a name and use different models. Unknown prices stay unknown.
// Verifies: F2.8, F2.16.
func TestAgentUsage(t *testing.T) {
	a := newSandbox(t)
	dir, path, host := engineSetup(t, a, 30)
	write(t, path, host)
	write(t, filepath.Join(dir, "ready"), "")
	script(t, dir, "docker-agent", strings.Replace(schemaEngine, `*'"prompt":"valid"'*)`,
		`*'"prompt":"valid"'*) echo '{"type":"token_usage","usage":{"last_message":{"input_tokens":10,"cached_input_tokens":80,"cached_write_tokens":5,"output_tokens":5},"cost":0.012}}';`, 1))
	a.task("chat", chatRequest("summary", "secret-prompt"), true)
	a.task("chat", chatRequest("invalid", "bad"), false)

	b := a
	b.dir = filepath.Join(filepath.Dir(a.home), "two", "team")
	b.copyTeam()
	path = b.register("chat", "docker-agent")
	exe := script(t, dir, "docker-agent", strings.Replace(schemaEngine, engineStop, `
echo '{"type":"token_usage","usage":{"last_message":{"input_tokens":100,"cached_input_tokens":900,"output_tokens":40,"reasoning_tokens":30,"extra":"secret"}}}'
`+engineStop, 1))
	write(t, path, fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, providers: [{name: codex, account: main, model: openai/gpt-5}]}
`, exe, dir))
	big := b.task("chat", chatRequest("review-1", "valid"), true)
	b.task("chat", chatRequest("review-1", "valid"), false)
	invalid := b.task("chat", chatRequest("review-2", "bad"), false)

	observer := a
	observer.dir = filepath.Dir(a.home)
	raw := observer.run("stats", "--since", "24h", "--details", "--json")
	if strings.Contains(raw, "secret") || strings.Contains(raw, "Registered instructions") {
		t.Fatal("payload exposed in usage")
	}
	var report usage.Report
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	s := report.Totals
	if len(report.Actors) != 2 || len(report.Runs) != 4 || s.Runs != 4 || s.Failed != 2 ||
		s.TokenRuns != 3 || s.CostRuns != 1 || s.CostUSD == nil || *s.CostUSD != 0.012 ||
		*s.Tokens != 2180 || *s.Input != 2095 || *s.Output != 85 || *s.CacheRead != 1880 ||
		*s.CacheWrite != 5 || *s.Reasoning != 60 || *s.Average != 726 || *s.Peak != 1040 {
		t.Fatal(raw)
	}
	if s.CacheReadRuns != 3 || s.CacheWriteRuns != 1 || s.ReasoningRuns != 2 || s.NoRecord != 0 || s.Invalid != 0 {
		t.Fatal("wrong coverage", s)
	}
	for _, run := range report.Runs {
		if run.Usage.FramingBytes == nil || *run.Usage.FramingBytes <= 0 || len(run.Context) != 6 {
			t.Fatal("request components", run)
		}
		if run.RequestID == "summary" && run.Tokens != nil {
			if *run.NonCached != 15 || *run.Tokens != 100 || run.Usage.AnswerBytes == nil {
				t.Fatal("cache writes are part of non-read input", run)
			}
		}
	}
	first, second := report.Actors[0], report.Actors[1]
	if first.ProjectID == second.ProjectID || *first.Tokens != 2080 || *second.Tokens != 100 ||
		first.CostUSD != nil || second.TokenRuns != 1 || first.PeakProcess != big.ProcessID {
		t.Fatal(raw)
	}
	run := report.Runs[0]
	if run.Process != invalid.ProcessID || run.Failure != "invalid_result" || run.Driver != "docker-agent" ||
		run.RequestID != "review-2" || run.Connection != "approved" || run.DurationMS == nil ||
		run.Usage.PromptBytes != 3 || run.Usage.SystemBytes != len("secret-policy") ||
		run.Usage.SchemaBytes == 0 || run.Usage.RoleBytes != len("Registered instructions.") {
		t.Fatal(raw)
	}
	contains(t, observer.run("stats"), "team@p-", "3/4", "2180", "0.012", "1/4 runs")
	contains(t, observer.run("stats", "--by", "provider"), "main/anthropic/claude-sonnet-4-5", "main/openai/gpt-5")
	contains(t, observer.run("stats", "chat"), "model=anthropic/claude-sonnet-4-5", "prompt=13", "cache_read=900", "driver=docker-agent", "reasoning=30")
	only := b.run("-f", "compose.yaml", "stats", "chat")
	if !strings.Contains(only, "2080") || strings.Contains(only, "sonnet") {
		t.Fatal(only)
	}
	contains(t, b.run("stats", "--since", "1ns"), "No agent tasks")
	contains(t, b.run("-p", "none", "stats"), "No agent tasks")
	contains(t, observer.run("stats", "--filter", "identity=app", "--filter", "model=anthropic/claude-sonnet-4-5", "--filter", "connection=approved"), "1/2", "0.012")
	contains(t, observer.run("stats", "--filter", "model=openai/gpt-5", "--filter", "status=failed", "--details"), "1/1", "1040", invalid.ProcessID)
	contains(t, observer.run("stats", "--filter", "process="+big.ProcessID, "--details"), "request=review-1")
	contains(t, observer.run("stats", "--filter", "role=unknown"), "No agent tasks")
	if b.command(t.Context(), "stats", "--since", "-1h").Run() == nil {
		t.Fatal("accepted a negative duration")
	}
	b.task("chat", chatRequest("summary", "valid"), true)
	if out, err := observer.command(t.Context(), "trace", "summary").CombinedOutput(); err == nil || !strings.Contains(string(out), "multiple projects") {
		t.Fatal("ambiguous request", string(out), err)
	}
	contains(t, b.run("-f", "compose.yaml", "trace", "summary"), "1040 tokens", "cached=900", "input excluding cache reads=100", "framing", "~tokens", "duration=", "Visible total (once)")
	contains(t, b.run("-f", "compose.yaml", "trace", "summary", "--json"), `"context_total"`, `"rough_tokens"`)
	a.checkPrivate()
}
