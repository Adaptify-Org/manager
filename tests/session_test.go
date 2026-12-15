package tests

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"manager/runtime"
)

const chatCLI = engineStart + `
case "$input" in
  *"invalid request"*) echo '{"type":"tool_call","tool_call":{"id":"a","function":{"name":"other"}}}'; exit 0;;
  *"secret-original"*"secret-response"*"Current request:"*) text=remembered;;
  *"secret-original"*) text=secret-response;;
  *) text=fresh;;
esac
printf '{"type":"agent_choice","content":"%s"}\n' "$text"
echo '{"type":"token_usage","usage":{"last_message":{"input_tokens":30,"cached_input_tokens":30,"output_tokens":5}}}'
` + engineStop

func chatHost(t *testing.T, s sandbox) string {
	path := s.register("chat", "docker-agent")
	dir := t.TempDir()
	exe := script(t, dir, "docker-agent", chatCLI)
	write(t, path, fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, accounts: [main]}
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

// chat sends data to one text session and returns what it printed on
// standard output and on standard error, each trimmed.
func (s sandbox) chat(data string, args ...string) (answers, notes string) {
	s.t.Helper()
	cmd := s.command(s.t.Context(), args...)
	cmd.Stdin = strings.NewReader(data)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		s.t.Fatalf("%v: %s %s %v", args, stdout.String(), stderr.String(), err)
	}
	return strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String())
}

// backendID is the Docker Agent session ID that every engine fixture reports.
const backendID = "01234567-abcd-1234-dead-0123456789ab"

// A sessionTurn is one result of a JSON session and the preview text before it.
type sessionTurn struct {
	Text string
	runtime.TaskResponse
}

// converse sends each request line to one JSON session, as an application
// does, and parses every event. The first line names the session.
func (s sandbox) converse(actor string, requests ...string) []sessionTurn {
	s.t.Helper()
	var turns []sessionTurn
	var text strings.Builder
	out := s.input(strings.Join(requests, "\n"), "session", actor, "--json")
	for i, line := range strings.Split(out, "\n") {
		var event struct {
			Type      string `json:"type"`
			SessionID string `json:"session_id"`
			Text      string `json:"text"`
			runtime.TaskResponse
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil || (i == 0) != (event.Type == "session") || i == 0 && event.SessionID == "" {
			s.t.Fatalf("event %d: %s %v", i, line, err)
		}
		switch event.Type {
		case "delta", "message":
			text.WriteString(event.Text)
		case "result":
			turns = append(turns, sessionTurn{text.String(), event.TaskResponse})
			text.Reset()
		}
	}
	if len(turns) != len(requests) {
		s.t.Fatal(out)
	}
	return turns
}

// Each conversation keeps its own messages in memory and checks the team
// revision and host binding again on every turn, even after reattachment.
// Verifies: F1.13, F2.7, F2.10, S1.20.3.
func TestSessions(t *testing.T) {
	s := newSandbox(t)
	path := chatHost(t, s)
	// Text mode prints each answer, and after every turn, a refused one
	// too, one meter line.
	answers, notes := s.chat("secret-original\ninvalid request\nfollow-up\n", "session", "chat")
	if answers != "secret-response\nremembered" || !regexp.MustCompile(`^Manager meter: 1 model call, 65 tokens \(30 cached\), .*\d+s elapsed\nunexpected_tool\nManager meter: .*\d+s elapsed\nManager meter: 1 model call, 65 tokens \(30 cached\), .*\d+s elapsed$`).MatchString(notes) {
		t.Fatal(answers, notes)
	}
	id := s.run("session", "chat", "--detach")
	t.Cleanup(func() { s.command(context.Background(), "session", "chat", "--close", id).Run() })
	contains(t, s.run("ps"), "SESSIONS", "1 registered", "0 online, 1 ready, 0 blocked", "0 working, 1 idle")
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
	if got, _ := s.chat("is this new?", "session", "chat"); got != "fresh" {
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
	write(t, path, strings.Replace(string(original), "role: chat,", "role: chat, networks: [changed],", 1))
	contains(t, ask("follow-up"), "session_connection_changed")
	write(t, path, string(original))
	var profile struct {
		Accounts map[string]struct {
			ConfigDir string `yaml:"config_dir"`
		}
	}
	if err := yaml.Unmarshal(original, &profile); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(profile.Accounts["main"].ConfigDir, "agent.env"), "TEST_ONLY=changed\n")
	contains(t, ask("follow-up"), "session_connection_changed")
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

// A Docker Agent session has a live start, visible deltas and a final
// response. Structured requests withhold all text until validation.
// Verifies: F1.13, F2.9.
func TestSessionEvents(t *testing.T) {
	s := newSandbox(t)
	chatHost(t, s)
	out := s.input(`{"version":1,"request_id":"r1","input":{"prompt":"hello"}}`+"\n"+chatRequest("r2", "secret-original"), "session", "chat", "--json")
	contains(t, out, `"type":"started"`, `"type":"delta"`, `"type":"result"`, "invalid_result")
	if strings.Contains(out, "secret") || strings.Count(out, `"type":"delta"`) != 1 {
		t.Fatal(out)
	}
	contains(t, s.run("trace", "r1"), "chat", "65 tokens", "cached=30", "docker-agent", "connection=approved")
	s.checkPrivate()
}

// A structured turn reaches the engine with its system text and schema. It
// streams no preview, and a refused answer stays out of the next turn.
// Verifies: F1.13.
func TestSessionStructured(t *testing.T) {
	s := newSandbox(t)
	dir, path, host := engineSetup(t, s, 30)
	write(t, path, host)
	write(t, filepath.Join(dir, "ready"), "")
	turns := s.converse("chat", chatRequest("shapeless", "bad"), chatRequest("shaped", "valid"))
	if r := turns[0]; r.RequestID != "shapeless" || r.Error != "invalid_result" || r.Result != nil || r.ProcessID == "" {
		t.Fatal(r)
	}
	if r := turns[1]; r.RequestID != "shaped" || r.Status != "succeeded" || string(r.Result) != `{"reply":"secret-answer"}` ||
		r.Error != "" || r.Text != "" || r.ProcessID == "" || r.ProcessID == turns[0].ProcessID || r.BackendID != backendID {
		t.Fatal(r)
	}
	s.checkPrivate()
}

// Engine previews expose only text deltas. A reasoning event remains
// private and the validated answer supplies the next turn's context.
// Verifies: F1.13.
func TestReasoningPrivacy(t *testing.T) {
	s := newSandbox(t)
	dir, path, host := engineSetup(t, s, 30)
	write(t, path, host)
	script(t, dir, "docker-agent", engineStart+`
echo '{"type":"agent_choice_reasoning","content":"secret-thought"}'
echo '{"type":"agent_choice","content":"hello"}'
echo '{"type":"token_usage","usage":{"last_message":{"input_tokens":10,"output_tokens":5},"cost":0.001}}'
`+engineStop)
	out := s.input(`{"version":1,"request_id":"c1","input":{"prompt":"hi"}}`, "session", "chat", "--json")
	contains(t, out, `"type":"delta"`, `"text":"hello"`, `"result":"hello"`)
	if strings.Contains(out, "secret") {
		t.Fatal("leaked internal reasoning")
	}
	contains(t, s.run("stats", "--by", "model"), "docker-agent/anthropic/claude-sonnet-4-5", "0.001")
	s.checkPrivate()
}

// Hold the provider open until the client sees its message. A buffered
// implementation would deadlock here and hit the context deadline.
// Verifies: F1.13.
func TestSessionStreamsBeforeCompletion(t *testing.T) {
	s := newSandbox(t)
	path := s.register("chat", "docker-agent")
	dir := t.TempDir()
	body := strings.Replace(chatCLI, `echo '{"type":"token_usage"`, `count=0
while ! test -f "$DOCKER_AGENT_DATA_DIR/continue"; do
  count=$((count+1))
  test "$count" -lt 150 || exit 9
  sleep 0.02
done
echo '{"type":"token_usage"`, 1)
	exe := script(t, dir, "docker-agent", body)
	write(t, path, fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, accounts: [main]}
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
	for _, kind := range []string{"session", "started", "delta", "result"} {
		if !lines.Scan() || !strings.Contains(lines.Text(), `"type":"`+kind+`"`) {
			t.Fatal("expected", kind, lines.Text(), lines.Err())
		}
		if kind == "delta" {
			if s.registry().Live("chat") == nil {
				t.Fatal("message was buffered")
			}
			contains(t, s.run("ps"), "SESSIONS", "1 registered", "1 online, 0 ready, 0 blocked", "1 working, 0 idle")
			write(t, filepath.Join(dir, "continue"), "")
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}
