package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"manager/internal/driver"
	"manager/runtime"
)

func (s sandbox) task(name, body string, success bool) runtime.TaskResponse {
	s.t.Helper()
	cmd := s.command(s.t.Context(), "run", name, "--json")
	cmd.Env = append(cmd.Env, "ANTHROPIC_API_KEY=ambient-secret", "UNRELATED_API_KEY=unrelated", "CORTEXOS_SOCKET=wrong")
	cmd.Stdin = strings.NewReader(body)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var res runtime.TaskResponse
	if (err == nil) != success || json.Unmarshal(out, &res) != nil || (success != (res.Error == "")) ||
		strings.Contains(stderr.String(), "secret") || strings.Contains(string(out), "private-error") {
		s.t.Fatalf("task output %s stderr %s error %v", out, stderr.String(), err)
	}
	return res
}

func (s sandbox) checkPrivate() {
	s.t.Helper()
	err := filepath.WalkDir(s.home, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		// What an engine said about a failed run stays in its own private
		// file, which may hold any of it.
		if strings.HasSuffix(path, ".engine") {
			if info, err := d.Info(); err != nil || info.Mode().Perm() != 0600 {
				s.t.Errorf("engine output %s is not private", path)
			}
			return nil
		}
		b, err := os.ReadFile(path)
		if bytes.Contains(b, []byte("secret")) || bytes.Contains(b, []byte("private-error")) || bytes.Contains(b, []byte("engine-words")) {
			s.t.Errorf("task content leaked to %s", path)
		}
		return err
	})
	if err != nil {
		s.t.Fatal(err)
	}
}

// An idle Actor runs separate tasks. A repeated request returns status
// without replaying the answer or reserving a new Process.
// Verifies: F1.7.
func TestOneTask(t *testing.T) {
	s := newSandbox(t)
	s.run("compose", "apply")
	body := `{"version":1,"request_id":"r1","input":{"text":"secret"}}`
	one := s.task("bob-review", body, true)
	if one.Status != "succeeded" || one.ProcessID == "" || string(one.Result) != `{"text":"secret"}` {
		t.Fatal(one)
	}
	again := s.task("bob-review", body, false)
	if again.ProcessID != one.ProcessID || again.Error != "duplicate_request" || again.Status != "succeeded" || again.Result != nil {
		t.Fatal(again)
	}
	if r := s.task("alice-dev", body, false); r.Error != "request_conflict" || r.ProcessID != "" {
		t.Fatal(r)
	}
	two := s.task("bob-review", strings.Replace(body, "r1", "r2", 1), true)
	if one.ProcessID == two.ProcessID || len(s.registry().Processes) != 2 {
		t.Fatal(two)
	}
	for _, bad := range []string{"", body + body, strings.Repeat("x", 1<<20+1), `{"version":2,"request_id":"x","input":{}}`,
		`{"version":1,"request_id":"x","input":{},"connection":"other"}`, `{"version":1,"request_id":"a b","input":{}}`} {
		if r := s.task("bob-review", bad, false); r.ProcessID != "" || r.Error != "invalid_request" {
			t.Fatal(r)
		}
	}
	s.run("up", "alice-dev")
	if r := s.task("alice-dev", strings.Replace(body, "r1", "r3", 1), false); r.Error != "actor_busy" || r.ProcessID != "" {
		t.Fatal(r)
	}
	s.run("down")
	s.checkPrivate()
}

// providerOf is the provider part of a provider/model name, which an
// account that serves the model declares.
func providerOf(model string) string {
	provider, _, _ := strings.Cut(model, "/")
	return provider
}

func script(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	write(t, p, "#!/bin/sh\nset -eu\n"+body)
	if err := os.Chmod(p, 0700); err != nil {
		t.Fatal(err)
	}
	return p
}

func (s sandbox) register(name, driver string) string {
	s.t.Helper()
	if driver == "docker-agent" {
		driver += "\nmodel: openai/gpt-5"
	}
	write(s.t, filepath.Join(s.dir, "compose.yaml"), fmt.Sprintf(`version: 1
identities: {app: {}}
roles: {%[1]s: {brief: Registered instructions.}}
assignments: {app: [%[1]s]}
actors:
  %[1]s: {identity: app, role: %[1]s, connection: approved, agentfile: Agentfile}
`, name))
	write(s.t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: "+driver+"\n")
	s.run("compose", "apply")
	return s.run("connection", "path")
}

// agentDoctor answers the readiness check as Docker Agent's doctor does.
// A login folder holding signed-out lacks the provider's credential.
const agentDoctor = `if test "$1" = doctor; then
  found=true; test ! -f "$DOCKER_AGENT_DATA_DIR/signed-out" || found=false
  for team; do :; done
  printf '{"agent_file":{"ref":"%s","requirements":[{"env_var":"PROVIDER_KEY","required_by":"models","found":%s}]}}\n' "$team" "$found"
  test "$found" = true; exit
fi
`

// A protocol fixture for the standalone Docker Agent binary. Its input
// checks exercise the actual host binding, flags and private team document.
const engineStart = `
` + agentDoctor + `case "$*" in "run --exec --json --session-db :memory: --safety restricted "*"agent.yaml -") ;; *) exit 5;; esac
case "$*" in *secret*) exit 6;; esac
test ! -f compose.yaml
test -n "$DOCKER_AGENT_DATA_DIR"
config=$(cat agent.yaml)
case "$config" in *secret*|*harness*|*'"type":"shell"'*) exit 3;; esac
input=$(cat)
echo '{"type":"stream_started","session_id":"01234567-abcd-1234-dead-0123456789ab"}'
`

const engineStop = `
echo '{"type":"stream_stopped","reason":"normal","finish_reason":"stop","session_id":"01234567-abcd-1234-dead-0123456789ab"}'
`

const schemaEngine = `
if env | grep -E '^(ANTHROPIC_API_KEY|UNRELATED_API_KEY|CORTEXOS_SOCKET)='; then exit 5; fi
if test "$1" = doctor; then test -f "$DOCKER_AGENT_DATA_DIR/ready"; fi
` + engineStart + `
case "$input" in *"Registered instructions."*"secret-policy"*"schema"*) ;; *) exit 4;; esac
echo hit >> "$DOCKER_AGENT_DATA_DIR/hits"
case "$input" in
  *'"prompt":"secret-prompt"'*|*'"prompt":"valid"'*) echo '{"type":"agent_choice","content":"{\"reply\":\"secret-answer\"}"}';;
  *'"prompt":"bad"'*) echo '{"type":"agent_choice","content":"{\"reply\":42}"}';;
  *'"prompt":"wait"'*) exec sleep 15;;
  *) echo secret-private-error >&2; echo secret-private-error; exit 7;;
esac
` + engineStop

func engineSetup(t *testing.T, s sandbox, timeout int) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	path := s.register("chat", fmt.Sprintf("docker-agent\nmodel: anthropic/claude-sonnet-4-5\ntimeout_seconds: %d", timeout))
	exe := script(t, dir, "docker-agent", schemaEngine)
	host := fmt.Sprintf(`version: 3
accounts:
  main:
    provider: anthropic
    driver: docker-agent
    executable: %q
    config_dir: %q
connections:
  approved:
    accounts: [main]
    actor: chat
    identity: app
    role: chat
`, exe, dir)
	return dir, path, host
}

func chatRequest(id, prompt string) string {
	return fmt.Sprintf(`{"version":1,"request_id":%q,"input":{"system":"secret-policy","prompt":%q,"schema":{"type":"object","properties":{"reply":{"type":"string"}},"required":["reply"]}}}`, id, prompt)
}

// The Actor requires an explicit matching host profile. No submission
// reaches the driver before the local check. Provider output is never a diagnostic.
// Verifies: F1.7, F1.8.
func TestEngineConnection(t *testing.T) {
	s := newSandbox(t)
	dir, path, host := engineSetup(t, s, 30)
	body := chatRequest("first", "secret-prompt")
	// A refusal names the rule it broke with a fixed word. A missing
	// connection and one for another Actor, identity or role answer alike.
	for _, test := range []struct{ profile, code, reason, account string }{
		{"", "connection_unavailable", "", ""},
		{strings.Replace(host, "  approved:", "  renamed:", 1), "connection_denied", "unmatched", ""},
		{strings.Replace(host, "identity: app", "identity: other", 1), "connection_denied", "unmatched", ""},
		{strings.Replace(host, "actor: chat", "actor: other", 1), "connection_denied", "unmatched", ""},
		{strings.Replace(host, "role: chat", "role: other", 1), "connection_denied", "unmatched", ""},
		{strings.Replace(host, "driver: docker-agent", "driver: cortexos", 1), "connection_denied", "engine", ""},
		{host + "    token: secret-value\n", "connection_invalid", "format", ""},
		// A check that cannot answer names the account it was for.
		{host, "engine_unavailable", "check_failed", "main"},
	} {
		if test.profile != "" {
			write(t, path, test.profile)
		}
		contains(t, s.run("ps", "--check", "--json"), test.code)
		r := s.task("chat", body, false)
		if r.Error != test.code || r.ProcessID != "" || (r.Cause == nil) != (test.reason == "") || r.Cause != nil && *r.Cause != (driver.Cause{Reason: test.reason, Account: test.account}) {
			t.Fatalf("want %s %s, got %+v", test.code, test.reason, r)
		}
		if test.reason != "" {
			contains(t, s.run("ps", "--check", "--json"), `"cause": {`, `"reason": "`+test.reason+`"`)
		}
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	contains(t, s.run("ps", "--check", "--json"), "connection_unsafe")
	if r := s.task("chat", body, false); r.Error != "connection_unsafe" || r.Cause == nil || *r.Cause != (driver.Cause{Reason: "file"}) {
		t.Fatal(r)
	}
	if out, err := s.command(t.Context(), "connection", "check", "chat").CombinedOutput(); err == nil || !strings.Contains(string(out), "connection_unsafe cause=file") {
		t.Fatal(string(out), err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "ready"), "")
	if s.run("connection", "check", "chat") != "ready" {
		t.Fatal("connection not ready")
	}
	for _, command := range []string{"up", "start", "restart"} {
		if err := s.command(t.Context(), command, "chat").Run(); err == nil {
			t.Fatal(command, "started an engine without serve api support")
		}
	}
	for _, test := range []struct{ request, code, reason string }{
		{strings.Replace(body, `"prompt"`, `"tools":["shell"],"prompt"`, 1), "invalid_input", "fields"},
		{strings.Replace(body, `"secret-prompt"`, `" "`, 1), "invalid_input", "prompt"},
		{strings.Replace(body, `"type":"object"`, `"$ref":"#"`, 1), "invalid_schema", "not_inline"},
		{strings.Replace(body, `"type":"object"`, `"type":7`, 1), "invalid_schema", "keyword"},
		{strings.Replace(body, `"type":"object"`, `"title":"`+strings.Repeat("x", 65536)+`"`, 1), "invalid_schema", "too_large"},
		{strings.Replace(body, `"schema":{"type":"object","properties":{"reply":{"type":"string"}},"required":["reply"]}`, `"schema":[1]`, 1), "invalid_schema", "not_object"},
	} {
		if r := s.task("chat", test.request, false); r.Error != test.code || r.Cause == nil || *r.Cause != (driver.Cause{Reason: test.reason}) {
			t.Fatal(test.reason, r)
		}
	}
	// Each explicit launch records its failure. Rejected tasks must add none.
	history := s.registry().Processes
	if len(history) != 3 {
		t.Fatal("unexpected startup history", history)
	}
	for _, p := range history {
		if !p.Resident() || p.Status != "failed" {
			t.Fatal("unexpected process", p)
		}
	}
	res := s.task("chat", body, true)
	if res.Status != "succeeded" || res.BackendID == "" || string(res.Result) != `{"reply":"secret-answer"}` {
		t.Fatal(res)
	}
	if r := s.task("chat", chatRequest("bad", "bad"), false); r.Error != "invalid_result" {
		t.Fatal(r)
	}
	// The engine's own words stay in the operator's private file.
	if r := s.task("chat", chatRequest("fail", "fail"), false); r.Error != "driver_failed" || r.Cause == nil || r.Cause.Reason != "no_result" {
		t.Fatal(r)
	}
	contains(t, s.engineOutput("fail"), "secret-private-error")
	if r := s.task("chat", body, false); r.Error != "duplicate_request" {
		t.Fatal(r)
	}
	if hits, err := os.ReadFile(filepath.Join(dir, "hits")); err != nil || string(hits) != "hit\nhit\nhit\n" {
		t.Fatal("unexpected attempts", err, string(hits))
	}
	s.checkPrivate()
}

// Keep other callers responsive during a run. Repeated and competing
// requests cannot create a second Process. A timeout releases the Actor.
// Verifies: F1.7, F1.8.
func TestTaskTimeout(t *testing.T) {
	s := newSandbox(t)
	dir, path, host := engineSetup(t, s, 2)
	write(t, path, host)
	write(t, filepath.Join(dir, "ready"), "")
	body := chatRequest("wait", "wait")
	cmd := s.command(t.Context(), "run", "chat", "--json")
	cmd.Stdin = strings.NewReader(body)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	end := time.Now().Add(1500 * time.Millisecond)
	for {
		if _, err := os.Stat(filepath.Join(dir, "hits")); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("task did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if r := s.task("chat", body, false); r.Status != "running" || r.Error != "duplicate_request" {
		t.Fatal(r)
	}
	if r := s.task("chat", chatRequest("other", "secret-prompt"), false); r.Error != "actor_busy" {
		t.Fatal(r)
	}
	if err := cmd.Wait(); err == nil || !strings.Contains(out.String(), `"error":"timeout"`) {
		t.Fatal(err, out.String())
	}
	if r := s.registry(); len(r.Processes) != 1 || r.Live("chat") != nil || r.Processes[0].Failure != "timeout" {
		t.Fatal(r)
	}
	s.task("chat", chatRequest("other", "secret-prompt"), true)
}

// Only the approved review type reaches the operator socket. Completion
// alone cannot substitute for the answer belonging to this exact run.
// Verifies: F1.7, F1.8.
func TestCortexReview(t *testing.T) {
	s := newSandbox(t)
	path := s.register("goldfish", "cortexos")
	dir := filepath.Dir(s.home)
	socket := filepath.Join(dir, "op.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var ids sync.Map
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("name")
		if !strings.HasPrefix(id, "mgr-") {
			t.Error("missing backend id")
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /run":
			data, _ := io.ReadAll(r.Body)
			if r.URL.Query().Get("type") != "goldfish" || string(data) != "secret-plan" {
				t.Error("bad review input")
			}
			if _, loaded := ids.LoadOrStore(id, true); loaded {
				t.Error("reused run")
			}
		case "GET /wait":
			if _, ok := ids.Load(id); !ok {
				t.Error("unknown run")
			}
			fmt.Fprintln(w, "state done")
		default:
			t.Error("unexpected operation")
			w.WriteHeader(404)
		}
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	reader := script(t, dir, "reader", `printf '{"path":"%s","kind":"answer","content_encoding":"utf-8","content":"secret-review"}' "$1"`)
	write(t, path, fmt.Sprintf(`version: 3
connections:
  approved:
    actor: goldfish
    identity: app
    role: goldfish
    socket: %q
    answer_reader: %q
`, socket, reader))
	body := `{"version":1,"request_id":"r1","input":{"prompt":"secret-plan"}}`
	contains(t, s.run("ps", "--check"), "configured", "approved")
	first := s.task("goldfish", body, true)
	next := s.task("goldfish", strings.Replace(body, "r1", "r2", 1), true)
	if first.BackendID == next.BackendID || first.ProcessID == next.ProcessID || !strings.Contains(string(next.Result), "/answers/"+next.BackendID) {
		t.Fatal(first, next)
	}
	script(t, dir, "reader", `echo '{"path":"/answers/old","kind":"answer","content_encoding":"utf-8","content":"secret-review"}'`)
	if r := s.task("goldfish", strings.Replace(body, "r1", "r3", 1), false); r.Error != "invalid_answer" || r.Result != nil {
		t.Fatal(r)
	}
	s.checkPrivate()
}

// Verifies: S1.9.4.
func TestAgentWorkflow(t *testing.T) {
	s := newSandbox(t)
	dir, path, host := engineSetup(t, s, 30)
	write(t, path, host)
	write(t, filepath.Join(dir, "ready"), "yes")
	file := filepath.Join(s.dir, "Agentfile")
	definition, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{string(definition) + "workflow: typo\n", string(definition) + "workflow: direct\npack_repeats: true\n", "version: 1\ndriver: echo\nworkflow: freehand\n"} {
		write(t, file, bad)
		if s.command(t.Context(), "compose", "check").Run() == nil {
			t.Fatal("accepted", bad)
		}
	}
	var defaultBytes int
	for _, tc := range []struct{ id, setting, want string }{
		{"default", "", "freehand"}, {"explicit", "workflow: freehand\n", "freehand"}, {"other", "workflow: direct\n", "direct"},
	} {
		write(t, file, string(definition)+tc.setting)
		s.run("compose", "apply")
		contains(t, s.run("inspect", "chat", "--json"), `"workflow": "`+tc.want+`"`)
		contains(t, s.run("inspect", "chat", "--json=false"), "Workflow", tc.want)
		r := s.task("chat", chatRequest(tc.id, "valid"), true)
		processes := s.registry().Processes
		p := processes[len(processes)-1]
		if p.ID != r.ProcessID || p.Usage == nil || p.Usage.FramingBytes == nil {
			t.Fatal("missing framing usage")
		}
		got := *p.Usage.FramingBytes
		if tc.id == "default" {
			defaultBytes = got
		} else if tc.want == "freehand" && got != defaultBytes || tc.want == "direct" && got >= defaultBytes {
			t.Fatal("wrong workflow framing", tc, got, defaultBytes)
		}
	}
}
