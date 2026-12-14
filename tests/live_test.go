package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manager/internal/usage"
)

// A live reader starts partway through a task, sees its partial counts and
// the result, and later finds another task that completed between polls.
// Each frame stands alone.
// Verifies: F2.16, F2.17.
func TestLiveStats(t *testing.T) {
	s := newSandbox(t)
	path := s.register("chat", "docker-agent")
	dir := t.TempDir()
	started := `echo '{"type":"stream_started","session_id":"01234567-abcd-1234-dead-0123456789ab"}'` + "\n"
	block := `if test ! -f "$DOCKER_AGENT_DATA_DIR/continue"; then
  echo '{"type":"token_usage","usage":{"context_length":12,"context_limit":1000,"cost":0.001,"last_message":{"input_tokens":10,"cached_input_tokens":0,"output_tokens":2}}}'
  for i in $(seq 1 200); do test -f "$DOCKER_AGENT_DATA_DIR/continue" && break; sleep 0.05; done
fi
`
	exe := script(t, dir, "docker-agent", strings.Replace(chatCLI, started, started+block, 1))
	write(t, path, fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, providers: [{name: codex, account: main, model: openai/gpt-5}]}
`, exe, dir))
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := s.command(ctx, "run", "chat", "--json")
	cmd.Stdin = strings.NewReader(`{"version":1,"request_id":"long","input":{"prompt":"secret-original"}}`)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for s.registry().Live("chat") == nil {
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(10 * time.Millisecond)
	}
	line, stop := s.watch("stats", "--live", "--json", "--details", "--interval", "150ms", "--by", "connection", "--filter", "driver=docker-agent")
	defer stop()
	read := func() usage.Report {
		t.Helper()
		var frame usage.Report
		raw := line()
		if strings.Contains(raw, "secret") || json.Unmarshal([]byte(raw), &frame) != nil ||
			frame.SampledAt == nil || frame.Window == nil || len(frame.Actors) != 1 || frame.Actors[0].Group != "approved" {
			t.Fatal(raw)
		}
		return frame
	}
	initial := read()
	meter := initial
	for len(meter.Runs) == 1 && meter.Runs[0].TokenStatus == "pending" {
		meter = read()
	}
	if meter.Totals.Running != 1 || meter.Totals.Tokens != nil || meter.Totals.Average != nil || meter.Totals.CostUSD != nil ||
		len(meter.Runs) != 1 {
		t.Fatal("a running task entered totals", meter)
	}
	running := meter.Runs[0]
	if running.TokenStatus != "partial" || *running.Tokens != 12 || running.ElapsedMS == nil ||
		running.Usage.PromptBytes != len("secret-original") || running.Usage.ModelCalls != 1 || *running.Usage.CostUSD != 0.001 ||
		*running.Usage.ContextTokens != 12 || *running.Usage.ContextLimit != 1000 ||
		!running.Usage.Partial || running.Deadline == nil || running.Deadline.Before(running.Started.Add(2*time.Minute)) ||
		running.Deadline.After(meter.SampledAt.Add(2*time.Minute)) {
		t.Fatal(running)
	}
	contains(t, s.run("stats", "--live", "--count", "1"), "1 running", "12 partial", "12/1000", "long", "approved")
	write(t, filepath.Join(dir, "continue"), "")
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	frame := read()
	for frame.Totals.Running != 0 {
		frame = read()
	}
	first := frame.Runs[0]
	if frame.Totals.Runs != 1 || *frame.Totals.Tokens != 77 || *first.NonCached != 40 || first.TokenStatus != "reported" ||
		first.ElapsedMS != nil || first.DurationMS == nil || *first.Usage.AnswerBytes != len("secret-response") ||
		first.Usage.ModelCalls != 2 || first.Usage.Partial || first.Deadline != nil {
		t.Fatal(frame)
	}
	s.task("chat", `{"version":1,"request_id":"short","input":{"prompt":"tiny"}}`, true)
	for frame.Totals.TokenRuns != 2 {
		frame = read()
	}
	for _, sample := range []usage.Report{frame, read()} {
		if sample.Totals.Runs != 2 || *sample.Totals.Tokens != 142 || !sample.Window.Equal(*initial.Window) {
			t.Fatal("duplicate count or moving window", sample)
		}
	}
	contains(t, s.run("logs", "chat"), "tokens=77")
	contains(t, s.run("stats", "--live", "--count", "1"), "Waiting for agent tasks")
	out := s.run("stats", "--live", "--count", "2", "--interval", "100ms", "--since", "today", "--filter", "request_id=short", "--json")
	lines := strings.Split(out, "\n")
	if len(lines) != 2 {
		t.Fatal(out)
	}
	for _, raw := range lines {
		var sample usage.Report
		if json.Unmarshal([]byte(raw), &sample) != nil || sample.Window != nil || sample.Totals.Runs != 1 ||
			*sample.Totals.Tokens != 65 || len(sample.Runs) != 0 {
			t.Fatal(raw)
		}
	}
	s.checkPrivate()
}
