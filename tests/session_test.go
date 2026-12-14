package tests

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const chatCLI = `
if test "$*" = "version"; then exit 0; fi
case "$*" in *--ephemeral*"--sandbox read-only"*) ;; *) exit 5;; esac
input=$(cat)
echo '{"type":"thread.started","thread_id":"01234567-abcd-1234-dead-0123456789ab"}'
echo '{"type":"turn.started"}'
case "$input" in
  *"invalid request"*) echo '{"type":"item.completed","item":{"type":"shell"}}'; exit 0;;
  *"secret-original"*"secret-response"*"Current request:"*) text=remembered;;
  *"secret-original"*) text=secret-response;;
  *) text=fresh;;
esac
printf '{"type":"item.completed","item":{"type":"agent_message","text":"%s"}}\n' "$text"
echo '{"type":"turn.completed","usage":{"input_tokens":60,"cached_input_tokens":30,"output_tokens":5}}'
`

func chatHost(t *testing.T, s sandbox) string {
	path := s.register("chat", "docker-agent")
	dir := t.TempDir()
	exe := script(t, dir, "docker-agent", chatCLI)
	write(t, path, fmt.Sprintf(`version: 1
connections:
  approved: {actor: chat, identity: app, role: chat, driver: docker-agent, model: openai/gpt-5, executable: %q, config_dir: %q}
`, exe, dir))
	return path
}

func (s sandbox) input(data string, args ...string) string {
	s.t.Helper()
	cmd := s.command(s.t.Context(), args...)
	cmd.Stdin = strings.NewReader(data)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s.t.Fatalf("%v: %s %v", args, out, err)
	}
	return strings.TrimSpace(string(out))
}

// Each conversation keeps its own messages in memory and checks the team
// revision and host binding again on every turn, even after reattachment.
// Verifies: F1.13, F2.7, F2.10.
func TestSessions(t *testing.T) {
	s := newSandbox(t)
	path := chatHost(t, s)
	if got := s.input("secret-original\ninvalid request\nfollow-up\n", "session", "chat"); got != "secret-response\nunexpected_tool\nremembered" {
		t.Fatal(got)
	}
	id := s.run("session", "chat", "--detach")
	t.Cleanup(func() { s.command(context.Background(), "session", "chat", "--close", id).Run() })
	contains(t, s.run("ps"), "SESSIONS", "1 registered, 0 running, 1 idle")
	contains(t, s.run("ps", "--json"), id, `"sessions"`)
	if s.command(t.Context(), "archive", "team").Run() == nil {
		t.Fatal("archived a live conversation")
	}
	ask := func(prompt string) string {
		return s.input(prompt, "session", "chat", "--resume", id)
	}
	contains(t, ask("is this new?"), "fresh")
	contains(t, ask("secret-original"), "secret-response")
	contains(t, ask("secret-original"), "remembered")
	if got := s.input("is this new?", "session", "chat"); got != "fresh" {
		t.Fatal(got)
	}
	if s.command(t.Context(), "session", "other", "--resume", id).Run() == nil {
		t.Fatal("wrong Actor attached")
	}
	stats := s.run("stats", "--filter", "session="+id, "--by", "session")
	contains(t, stats, id, "195", "repeated session prompts=1")
	if strings.Contains(stats, "secret") {
		t.Fatal("prompt in stats")
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, strings.Replace(string(original), "config_dir:", "networks: [changed], config_dir:", 1))
	contains(t, ask("follow-up"), "session_connection_changed")
	write(t, path, string(original))
	data, err := os.ReadFile(filepath.Join(s.dir, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.dir, "compose.yaml"), strings.Replace(string(data), "Registered instructions.", "New role.", 1))
	s.run("compose", "apply")
	contains(t, ask("follow-up"), "session_changed")
	s.run("session", "chat", "--close", id)
	if s.command(t.Context(), "session", "chat", "--resume", id).Run() == nil {
		t.Fatal("closed conversation attached")
	}
	if strings.Contains(s.run("ps", "--json"), id) {
		t.Fatal("closed conversation still listed")
	}
	s.checkPrivate()
}

// A Codex session has a live start, visible completed messages and a final
// response. Structured requests withhold all text until validation.
// Verifies: F1.13, F2.9.
func TestSessionEvents(t *testing.T) {
	s := newSandbox(t)
	chatHost(t, s)
	out := s.input(`{"version":1,"request_id":"r1","input":{"prompt":"hello"}}`+"\n"+chatRequest("r2", "secret-original"), "session", "chat", "--json")
	contains(t, out, `"type":"started"`, `"type":"message"`, `"type":"result"`, "invalid_result")
	if strings.Contains(out, "secret") || strings.Count(out, `"type":"message"`) != 1 {
		t.Fatal(out)
	}
	contains(t, s.run("trace", "r1"), "chat", "65 tokens", "cached=30", "docker-agent", "connection=approved")
	s.checkPrivate()
}

// Claude previews expose only text deltas. A reasoning event remains
// private and the validated answer supplies the next turn's context.
// Verifies: F1.13.
func TestClaudeSession(t *testing.T) {
	s := newSandbox(t)
	dir, path, host := engineSetup(t, s, 30)
	write(t, path, host)
	script(t, dir, "docker-agent", `
if test "$1" = auth; then echo '{"loggedIn":true}'; exit 0; fi
case "$*" in *--no-session-persistence*"--output-format stream-json"*"--include-partial-messages"*) ;; *) exit 7;; esac
while test "$1" != --session-id; do shift; done
id=$2
cat /dev/fd/4 >/dev/null
cat >/dev/null
printf '{"type":"stream_event","session_id":"%s","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","text":"secret-thought"}}}\n' "$id"
printf '{"type":"stream_event","session_id":"%s","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"hello"}}}\n' "$id"
printf '{"type":"result","subtype":"success","session_id":"%s","result":"hello","usage":{"input_tokens":10,"output_tokens":5},"total_cost_usd":0.001}\n' "$id"
`)
	out := s.input(`{"version":1,"request_id":"c1","input":{"prompt":"hi"}}`, "session", "chat", "--json")
	contains(t, out, `"type":"delta"`, `"text":"hello"`, `"result":"hello"`)
	if strings.Contains(out, "secret") {
		t.Fatal("leaked internal reasoning")
	}
	contains(t, s.run("stats", "--by", "model"), "docker-agent/sonnet", "0.001")
	s.checkPrivate()
}

// Hold the provider open until the client sees its message. A buffered
// implementation would deadlock here and hit the context deadline.
// Verifies: F1.13.
func TestSessionStreamsBeforeCompletion(t *testing.T) {
	s := newSandbox(t)
	path := s.register("chat", "docker-agent")
	dir := t.TempDir()
	body := strings.Replace(chatCLI, `echo '{"type":"turn.completed"`, `count=0
while ! test -f "$DOCKER_AGENT_DATA_DIR/continue"; do
  count=$((count+1))
  test "$count" -lt 150 || exit 9
  sleep 0.02
done
echo '{"type":"turn.completed"`, 1)
	exe := script(t, dir, "docker-agent", body)
	write(t, path, fmt.Sprintf(`version: 1
connections:
  approved: {actor: chat, identity: app, role: chat, driver: docker-agent, model: openai/gpt-5, executable: %q, config_dir: %q}
`, exe, dir))
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	cmd := s.command(ctx, "session", "chat", "--json")
	cmd.Stdin = strings.NewReader(`{"version":1,"request_id":"early","input":{"prompt":"hello"}}`)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(stdout)
	for _, kind := range []string{"session", "started", "message", "result"} {
		if !lines.Scan() || !strings.Contains(lines.Text(), `"type":"`+kind+`"`) {
			t.Fatal("expected", kind, lines.Text(), lines.Err())
		}
		if kind == "message" {
			if s.registry().Live("chat") == nil {
				t.Fatal("message was buffered")
			}
			contains(t, s.run("ps"), "SESSIONS", "1 registered, 1 running, 0 idle")
			write(t, filepath.Join(dir, "continue"), "")
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}
