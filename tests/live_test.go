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

// A live reader starts partway through a task, sees the result, and later
// finds another task that completed between polls. Each frame stands alone.
// Verifies: F2.16, F2.17.
func TestLiveStats(t *testing.T) {
	s := newSandbox(t)
	path := s.register("chat", "docker-agent")
	dir := t.TempDir()
	block := `if test ! -f "$DOCKER_AGENT_DATA_DIR/continue"; then
  for i in $(seq 1 200); do test -f "$DOCKER_AGENT_DATA_DIR/continue" && break; sleep 0.05; done
fi
`
	exe := script(t, dir, "docker-agent", strings.Replace(chatCLI, "input=$(cat)", block+"input=$(cat)", 1))
	write(t, path, fmt.Sprintf(`version: 1
connections:
  approved: {actor: chat, identity: app, role: chat, driver: docker-agent, model: openai/gpt-5, executable: %q, config_dir: %q}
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
	if initial.Totals.Running != 1 || initial.Totals.Tokens != nil || len(initial.Runs) != 1 ||
		initial.Runs[0].TokenStatus != "pending" || initial.Runs[0].ElapsedMS == nil ||
		initial.Runs[0].Usage.PromptBytes != len("secret-original") {
		t.Fatal(initial)
	}
	contains(t, s.run("stats", "--live", "--count", "1"), "1 running", "pending", "long", "approved")
	write(t, filepath.Join(dir, "continue"), "")
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	frame := read()
	for frame.Totals.Running != 0 {
		frame = read()
	}
	first := frame.Runs[0]
	if frame.Totals.Runs != 1 || *frame.Totals.Tokens != 65 || *first.NonCached != 30 || first.TokenStatus != "reported" ||
		first.ElapsedMS != nil || first.DurationMS == nil || *first.Usage.AnswerBytes != len("secret-response") {
		t.Fatal(frame)
	}
	s.task("chat", `{"version":1,"request_id":"short","input":{"prompt":"tiny"}}`, true)
	for frame.Totals.TokenRuns != 2 {
		frame = read()
	}
	for _, sample := range []usage.Report{frame, read()} {
		if sample.Totals.Runs != 2 || *sample.Totals.Tokens != 130 || !sample.Window.Equal(*initial.Window) {
			t.Fatal("duplicate count or moving window", sample)
		}
	}
	contains(t, s.run("logs", "chat"), "tokens=65")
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
