package tests

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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

// Text mode keeps standard output byte for byte as it was before it showed
// commands and a meter, because scripts read answers there: a tool call in
// the middle of an answer line, and an answer that ends in a line break,
// print what they always printed. The tool and the meter go to standard
// error.
// Verifies: F1.13, S1.13.1.
func TestSessionAnswerBytes(t *testing.T) {
	s := newSandbox(t)
	write(t, filepath.Join(s.dir, "compose.yaml"), `version: 1
identities: {app: {}}
roles: {chat: {brief: Registered instructions., permissions: [mcp.call]}}
assignments: {app: [chat]}
networks: {team: {services: [manager]}}
actors:
  chat: {identity: app, role: chat, agentfile: Agentfile, connection: approved, networks: [team]}
`)
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [list]}\n")
	s.run("compose", "apply")
	dir := t.TempDir()
	exe := script(t, dir, "docker-agent", engineStart+`
case "$input" in
  *mid-answer*)
    echo '{"type":"agent_choice","content":"Let me look"}'
    echo '{"type":"tool_call","tool_call":{"id":"a","function":{"name":"list"}}}'
    echo '{"type":"tool_call_response","tool_call_id":"a","result":{"output":"[]"}}'
    echo '{"type":"agent_choice","content":"No one else."}';;
  *) printf '%s\n' '{"type":"agent_choice","content":"Ends in a line break.\n"}';;
esac
echo '{"type":"token_usage","usage":{"last_message":{"input_tokens":11,"output_tokens":4}}}'
`+engineStop)
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, accounts: [main], networks: [team], mcp: {manager: [list]}}
`, exe, dir))
	cmd := s.command(t.Context(), "session", "chat")
	cmd.Stdin = strings.NewReader("line break\nmid-answer\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err, stdout.String(), stderr.String())
	}
	// What master 3da98de printed for these two turns.
	if got := stdout.String(); got != "Ends in a line break.\n\nLet me lookNo one else.\nNo one else.\n" {
		t.Fatalf("%q", got)
	}
	if got := stderr.String(); !regexp.MustCompile(`^Manager meter: .*\n\nmanager\.list\nManager meter: .*\n$`).MatchString(got) {
		t.Fatalf("%q", got)
	}
}

// Ctrl-C with no turn running ends a text session at once and cleanly,
// even while its input stays open. This is new for text mode: before, the
// session ended only at its next line.
// Verifies: F1.13, S1.13.1.
func TestSessionIdleInterrupt(t *testing.T) {
	s := newSandbox(t)
	chatHost(t, s)
	// Long enough for a busy machine to start the session and run a turn;
	// a session that waits for its next line instead runs until then.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := s.command(ctx, "session", "chat")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	var notes bytes.Buffer
	cmd.Stderr = &notes
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	io.WriteString(stdin, "is this new?\n")
	// The answer prints once its result has ended the turn.
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "fresh\n" {
		t.Fatal(line, err)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil || ctx.Err() != nil {
		t.Fatal("Ctrl-C did not end an idle session cleanly", err, notes.String())
	}
}

// The end of input while a turn runs lets the turn finish and print its
// answer first, as before, and then ends the session cleanly. A last line
// with no line break is a turn too.
// Verifies: F1.13, S1.13.1.
func TestSessionEndOfInput(t *testing.T) {
	s := newSandbox(t)
	path := s.register("chat", "docker-agent")
	dir := t.TempDir()
	// The engine holds its turn open until the test lets it go on, for at
	// most ten seconds: 500 waits of 20 ms.
	body := strings.Replace(chatCLI, `echo '{"type":"token_usage"`, `count=0
while ! test -f "$DOCKER_AGENT_DATA_DIR/continue"; do
  count=$((count+1))
  test "$count" -lt 500 || exit 9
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
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := s.command(ctx, "session", "chat")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var notes bytes.Buffer
	cmd.Stderr = &notes
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	io.WriteString(stdin, "is this new?\n")
	// The answer's first word shows the turn running; the input ends then.
	answer := bufio.NewReader(stdout)
	if word, err := answer.Peek(len("fresh")); err != nil || string(word) != "fresh" {
		t.Fatal(string(word), err)
	}
	stdin.Close()
	write(t, filepath.Join(dir, "continue"), "")
	rest, _ := io.ReadAll(answer)
	if err := cmd.Wait(); err != nil || string(rest) != "fresh\n" || !regexp.MustCompile(`^Manager meter: .*\n$`).MatchString(notes.String()) {
		t.Fatalf("%v %q %q", err, rest, notes.String())
	}
	answers, meters := s.chat("is this new?\nlast words, no line break", "session", "chat")
	if answers != "fresh\nfresh" || strings.Count(meters, "Manager meter: ") != 2 {
		t.Fatalf("%q %q", answers, meters)
	}
}

// With --resume the turn runs in the detached session's own process, which
// no signal to the attached Manager reaches. Ctrl-C there closes the
// connection, and the session ends the turn when it sees that. Manager
// says so, names manager stop with the turn's Process ID and claims to
// have killed nothing; a second Ctrl-C, with the turn no longer waited
// for, ends the attached Manager cleanly, and the session goes on.
// Verifies: F1.13, S1.13.1.
func TestSessionResumeInterrupt(t *testing.T) {
	s := newSandbox(t)
	path := s.register("chat", "docker-agent")
	dir := t.TempDir()
	// The engine holds its turn open until the test lets it go on, for at
	// most ten seconds: 500 waits of 20 ms.
	body := strings.Replace(chatCLI, `echo '{"type":"token_usage"`, `count=0
while ! test -f "$DOCKER_AGENT_DATA_DIR/continue"; do
  count=$((count+1))
  test "$count" -lt 500 || exit 9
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
	id := s.run("session", "chat", "--detach")
	t.Cleanup(func() { s.command(context.Background(), "session", "chat", "--close", id).Run() })
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := s.command(ctx, "session", "chat", "--resume", id)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	io.WriteString(stdin, "is this new?\n")
	// The session's ID comes first, then the answer's first word shows the
	// turn running.
	answer := bufio.NewReader(stdout)
	if first, err := answer.ReadString('\n'); err != nil || first != id+"\n" {
		t.Fatal(first, err)
	}
	if word, err := answer.Peek(len("fresh")); err != nil || string(word) != "fresh" {
		t.Fatal(string(word), err)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	notes := bufio.NewReader(stderr)
	line, err := notes.ReadString('\n')
	said := regexp.MustCompile(`^interrupted: this turn runs in detached session ` + id + `, which Ctrl-C here does not reach; closing the connection asks the session to end the turn\. To stop it, run manager stop (\S+)\n$`).FindStringSubmatch(line)
	if err != nil || said == nil {
		t.Fatalf("%q %v", line, err)
	}
	// The session has ended the turn, though the engine was never let go on.
	for ended := false; !ended; {
		if ctx.Err() != nil {
			t.Fatal("the detached session did not end the turn", said[1])
		}
		time.Sleep(20 * time.Millisecond)
		for _, p := range s.registry().Processes {
			ended = ended || p.ID == said[1] && p.Status != "running"
		}
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(notes)
	if err := cmd.Wait(); err != nil || strings.Contains(string(rest), "killed") {
		t.Fatalf("%v %q", err, rest)
	}
	write(t, filepath.Join(dir, "continue"), "")
	contains(t, s.input("is this new?", "session", "chat", "--resume", id), "fresh")
}

// A JSON client's stream keeps its bytes and its ending as master 3da98de
// wrote them: the events of two turns, with their IDs left out, and at the
// end of input a clean exit. Ctrl-C between turns still waits for the next
// line, which is refused before the session ends.
// Verifies: F1.13, S1.13.1.
func TestSessionJSONUnchanged(t *testing.T) {
	s := newSandbox(t)
	chatHost(t, s)
	ids := regexp.MustCompile(`"(session_id|process_id)":"[A-Z2-7]{26}"`)
	cmd := s.command(t.Context(), "session", "chat", "--json")
	cmd.Stdin = strings.NewReader(`{"version":1,"request_id":"one","input":{"prompt":"secret-original"}}
{"version":1,"request_id":"two","input":{"prompt":"follow-up"}}
`)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil || stderr.Len() != 0 {
		t.Fatal(err, stderr.String())
	}
	if got := ids.ReplaceAllString(stdout.String(), `"$1":"ID"`); got != `{"type":"session","session_id":"ID","status":""}
{"type":"started","process_id":"ID","status":""}
{"type":"delta","text":"secret-response","status":""}
{"type":"result","account":"main","model":"openai/gpt-5","request_id":"one","process_id":"ID","backend_id":"01234567-abcd-1234-dead-0123456789ab","status":"succeeded","result":"secret-response"}
{"type":"started","process_id":"ID","status":""}
{"type":"delta","text":"remembered","status":""}
{"type":"result","account":"main","model":"openai/gpt-5","request_id":"two","process_id":"ID","backend_id":"01234567-abcd-1234-dead-0123456789ab","status":"succeeded","result":"remembered"}
` {
		t.Fatal(got)
	}

	// Long enough for a busy machine to start the session.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd = s.command(ctx, "session", "chat", "--json")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stderr.Reset()
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || !strings.Contains(line, `"type":"session"`) {
		t.Fatal(line, err)
	}
	done := make(chan error, 1)
	go func() {
		rest, _ := io.ReadAll(out)
		stdout.Reset()
		stdout.Write(rest)
		done <- cmd.Wait()
	}()
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	// Half a second lets the signal arrive; the stream must still be open
	// after it.
	select {
	case err := <-done:
		t.Fatal("Ctrl-C ended an idle JSON session at once", err)
	case <-time.After(500 * time.Millisecond):
	}
	io.WriteString(stdin, `{"version":1,"request_id":"three","input":{"prompt":"is this new?"}}`+"\n")
	if err := <-done; err == nil || ctx.Err() != nil ||
		stdout.String() != `{"type":"result","request_id":"three","status":"refused","error":"check_interrupted","cause":{"reason":"interrupted","account":"main"}}`+"\n" ||
		stderr.String() != "read /dev/stdin: file already closed\n" {
		t.Fatal(err, stdout.String(), stderr.String())
	}
}

// Each conversation keeps its own messages in memory and checks the team
// revision and host binding again on every turn, even after reattachment.
// Verifies: F1.13, F2.7, F2.10, S1.20.3.
func TestSessions(t *testing.T) {
	s := newSandbox(t)
	path := chatHost(t, s)
	// Text mode prints each answer, and after every turn that ran, a failed
	// one too, one meter line.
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

// Verifies: S1.9.4, F1.13.
func TestFreehandHistoryNotice(t *testing.T) {
	s := newSandbox(t)
	dir, path, profile := engineSetup(t, s, 30)
	write(t, path, profile)
	script(t, dir, "docker-agent", engineStart+`
case "$input" in
 *'"history_truncated":true'*) text=incomplete;;
 *) text=normal;;
esac
printf '{"type":"agent_choice","content":"%s"}\n' "$text"
`+engineStop)
	// The successful oversized exchange evicts itself too. A fresh session
	// must not inherit the flag, and direct keeps its old envelope.
	entry := filepath.Join(s.dir, "Agentfile")
	original, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	turns := "first\n" + strings.Repeat("a", 65536) + "\nlast\n"
	if out, _ := s.chat(turns, "session", "chat"); out != "normal\nnormal\nincomplete" {
		t.Fatal(out)
	}
	if out, _ := s.chat("fresh\n", "session", "chat"); out != "normal" {
		t.Fatal(out)
	}
	write(t, entry, string(original)+"workflow: direct\n")
	s.run("compose", "apply")
	if out, _ := s.chat(turns, "session", "chat"); out != "normal\nnormal\nnormal" {
		t.Fatal(out)
	}
}
