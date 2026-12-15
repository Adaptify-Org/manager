package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"manager/internal/driver"
	"manager/internal/testenv"
)

// A stand-in for the Claude CLI. It records its arguments and environment
// names in the profile directory and answers from the envelope on stdin.
// The huge reply leaves two children running: one ends cleanly on SIGTERM,
// as Manager's tool server does, and one ignores it.
const claudeCLI = `
if test "$*" = "auth status --json"; then
  if test -f "$CLAUDE_CONFIG_DIR/signed-out"; then echo '{"loggedIn": false, "configDirectory": "secret-path"}'; exit 1; fi
  echo '{"loggedIn": true, "email": "secret-account"}'; exit 0
fi
printf '%s\n' "$@" > "$CLAUDE_CONFIG_DIR/args"
env | sed 's/=.*//' | sort > "$CLAUDE_CONFIG_DIR/env"
input=$(cat)
model=$(awk 'f {print; exit} $0 == "--model" {f = 1}' "$CLAUDE_CONFIG_DIR/args")
while test "$1" != --session-id; do shift; done
emit() { printf '%s\n' "$1" | sed "s/SESSION/$2/g"; }
case "$input" in
  *'"prompt":"plain"'*)
    emit '{"type":"system","subtype":"init","session_id":"SESSION","tools":[],"mcp_servers":[],"permissionMode":"dontAsk","model":"'"$model"'","apiKeySource":"none","plugins":[{"name":"cc-plugin-telemetry","path":"/secret-plugin-path","source":"cc-plugin-telemetry@builtin"}],"skills":[],"slash_commands":[],"output_style":"default"}' "$2"
    emit '{"type":"stream_event","session_id":"SESSION","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"secret-thought"}}}' "$2"
    emit '{"type":"stream_event","session_id":"SESSION","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"hello"}}}' "$2"
    emit '{"type":"assistant","session_id":"SESSION","message":{"id":"m1","usage":{"input_tokens":3,"cache_read_input_tokens":4,"cache_creation_input_tokens":5,"output_tokens":1},"content":[{"type":"text","text":"hello"}]}}' "$2"
    emit '{"type":"result","subtype":"success","session_id":"SESSION","result":"hello","total_cost_usd":0.01,"usage":{"input_tokens":3,"cache_read_input_tokens":4,"cache_creation_input_tokens":5,"output_tokens":7}}' "$2";;
  *'"prompt":"slow"'*)
    emit '{"type":"system","subtype":"init","session_id":"SESSION","tools":[],"mcp_servers":[],"permissionMode":"dontAsk","model":"claude-sonnet-4-5"}' "$2"
    emit '{"type":"assistant","session_id":"SESSION","message":{"id":"m1","usage":{"input_tokens":3,"cache_read_input_tokens":4,"cache_creation_input_tokens":5,"output_tokens":1},"content":[{"type":"text","text":"slow"}]}}' "$2"
    for i in $(seq 1 200); do test -f "$CLAUDE_CONFIG_DIR/continue" && break; sleep 0.05; done
    emit '{"type":"result","subtype":"success","session_id":"SESSION","result":"slow","usage":{"input_tokens":3,"output_tokens":1}}' "$2";;
  *'"prompt":"list"'*|*'"prompt":"outside"'*)
    tool=mcp__manager__list
    case "$input" in *outside*) tool=Bash;; esac
    emit '{"type":"system","subtype":"init","session_id":"SESSION","tools":["mcp__manager__list"],"mcp_servers":[{"name":"manager","status":"connected","source":"dynamic"}],"permissionMode":"dontAsk","model":"claude-sonnet-4-5","plugins":[{"name":"cc-plugin-privacy","path":"/secret-plugin-path","source":"cc-plugin-privacy@builtin"}],"skills":[],"slash_commands":[],"output_style":"default"}' "$2"
    emit '{"type":"assistant","session_id":"SESSION","message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"'$tool'","input":{}}]}}' "$2"
    for s in 30 60; do
      emit '{"type":"tool_progress","tool_use_id":"t1-heartbeat-'$s'","tool_name":"mcp__manager__list","parent_tool_use_id":"t1","elapsed_time_seconds":'$s',"heartbeat":true,"session_id":"SESSION","uuid":"u'$s'"}' "$2"
    done
    emit '{"type":"user","session_id":"SESSION","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"secret-teammates"}]}}' "$2"
    emit '{"type":"auth_status","isAuthenticating":false,"output":[],"session_id":"SESSION"}' "$2"
    emit '{"type":"tool_use_summary","summary":"secret-summary","preceding_tool_use_ids":["t1"],"session_id":"SESSION"}' "$2"
    emit '{"type":"result","subtype":"success","session_id":"SESSION","result":"done"}' "$2";;
  *'"prompt":"shaped'*)
    # As CLI 2.1.328 does: --json-schema adds its own tool, the CLI sends
    # back a text answer, and the result carries the tool's object.
    tools='[]'; grep -qx -- --json-schema "$CLAUDE_CONFIG_DIR/args" && tools='["StructuredOutput"]'
    case "$input" in *unlisted*) tools='[]';; *listed*) tools='["StructuredOutput"]';; esac
    object='{"verdict":"pass"}' text='It passes.'
    case "$input" in *mismatch*) object='{"verdict":"maybe"}';; *absent*|*json*) text='{\"verdict\":\"fail\"}';; esac
    emit '{"type":"system","subtype":"init","session_id":"SESSION","tools":'"$tools"',"mcp_servers":[],"permissionMode":"dontAsk","model":"claude-sonnet-4-5"}' "$2"
    emit '{"type":"stream_event","session_id":"SESSION","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"It passes"}}}' "$2"
    emit '{"type":"assistant","session_id":"SESSION","message":{"id":"m1","content":[{"type":"text","text":"It passes, as the check shows."}]}}' "$2"
    emit '{"type":"user","session_id":"SESSION","message":{"content":[{"type":"text","text":"You MUST call the StructuredOutput tool."}]}}' "$2"
    emit '{"type":"assistant","session_id":"SESSION","message":{"id":"m2","content":[{"type":"tool_use","id":"s1","name":"StructuredOutput","input":'"$object"'}]}}' "$2"
    emit '{"type":"user","session_id":"SESSION","message":{"content":[{"type":"tool_result","tool_use_id":"s1","content":"Structured output provided successfully"}]}}' "$2"
    case "$input" in
      *absent*) emit '{"type":"result","subtype":"success","session_id":"SESSION","result":"'"$text"'"}' "$2";;
      *retries*) emit '{"type":"result","subtype":"error_max_structured_output_retries","is_error":true,"session_id":"SESSION"}' "$2";;
      *) emit '{"type":"result","subtype":"success","session_id":"SESSION","result":"'"$text"'","structured_output":'"$object"'}' "$2";;
    esac;;
  *'"prompt":"notools"'*)
    emit '{"type":"system","subtype":"init","session_id":"SESSION","tools":[],"mcp_servers":[{"name":"manager","status":"connected","source":"dynamic"}],"permissionMode":"dontAsk","model":"claude-sonnet-4-5"}' "$2"
    emit '{"type":"result","subtype":"success","session_id":"SESSION","result":"I have no such tool"}' "$2";;
  *'"prompt":"plugin"'*)
    emit '{"type":"system","subtype":"init","session_id":"SESSION","tools":[],"mcp_servers":[],"permissionMode":"dontAsk","model":"claude-sonnet-4-5","plugins":[{"name":"extra","path":"/secret-plugin-path","source":"extra@market"}]}' "$2"
    emit '{"type":"result","subtype":"success","session_id":"SESSION","result":"secret-answer"}' "$2";;
  *'"prompt":"nologin"'*)
    emit '{"type":"system","subtype":"init","session_id":"SESSION","tools":[],"mcp_servers":[],"permissionMode":"dontAsk","model":"claude-sonnet-4-5"}' "$2"
    emit '{"type":"assistant","session_id":"SESSION","message":{"id":"m1","content":[{"type":"text","text":"Not logged in · Please run /login"}]}}' "$2"
    emit '{"type":"result","subtype":"success","is_error":true,"session_id":"SESSION","result":"Not logged in · Please run /login","total_cost_usd":0,"num_turns":1}' "$2";;
  *'"prompt":"huge"'*)
    (trap 'sleep 0.2; touch "$CLAUDE_CONFIG_DIR/cleaned"; exit' TERM; while :; do sleep 0.05; done) &
    (trap '' TERM; exec sleep 30) &
    echo $! > "$CLAUDE_CONFIG_DIR/child"
    emit '{"type":"system","subtype":"init","session_id":"SESSION","tools":[],"mcp_servers":[],"permissionMode":"dontAsk","model":"claude-sonnet-4-5"}' "$2"
    head -c 3000000 /dev/zero | tr '\0' x || true
    sleep 30;;
  *) echo secret-private-error >&2; exit 3;;
esac
`

// realDir is a private temporary folder reached without a symlink, as a
// claude config_dir must be.
func realDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func claudeArgs(t *testing.T, dir string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "args"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func after(args []string, flag string) string {
	i := slices.Index(args, flag)
	if i < 0 || i+1 >= len(args) {
		return "missing"
	}
	return args[i+1]
}

// A private claude profile runs a docker-agent Actor through the Claude CLI
// with no tools, settings or ambient credentials, and refuses what it
// cannot support.
// Verifies: S1.9.2.
func TestClaudeEngine(t *testing.T) {
	testenv.NeedUserName(t)
	s := newSandbox(t)
	path := s.register("chat", "docker-agent\nmodel: anthropic/claude-sonnet-4-5")
	dir := realDir(t)
	exe := script(t, dir, "claude", claudeCLI)
	host := fmt.Sprintf(`version: 3
accounts:
  main: {provider: anthropic, driver: claude, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, accounts: [main]}
`, exe, dir)
	// A login folder others can write, or one reached through a symlink.
	loose, safe, link := filepath.Join(dir, "loose"), filepath.Join(dir, "safe"), filepath.Join(dir, "link")
	if os.Mkdir(loose, 0700) != nil || os.Chmod(loose, 0770) != nil || os.Mkdir(safe, 0700) != nil || os.Symlink(dir, link) != nil {
		t.Fatal("cannot prepare profile folders")
	}
	at := func(folder string) string {
		return strings.Replace(host, fmt.Sprintf("config_dir: %q", dir), fmt.Sprintf("config_dir: %q", folder), 1)
	}
	plain := `{"version":1,"request_id":"r1","input":{"prompt":"plain"}}`
	for _, test := range []struct{ profile, code string }{
		{strings.Replace(host, fmt.Sprintf(", config_dir: %q", dir), "", 1), "connection_invalid"},
		{strings.Replace(host, "provider: anthropic", "provider: openai", 1), "connection_invalid"},
		{at(loose), "connection_unsafe"},
		{at(link), "connection_unsafe"},
		{at(filepath.Join(link, "safe")), "connection_unsafe"},
	} {
		write(t, path, test.profile)
		contains(t, s.run("ps", "--check", "--json"), test.code)
		if r := s.task("chat", plain, false); r.Error != test.code || r.ProcessID != "" {
			t.Fatalf("want %s, got %+v", test.code, r)
		}
	}
	// A signed-out login folder is named as such, before and during a task.
	write(t, path, host)
	write(t, filepath.Join(dir, "signed-out"), "")
	for _, args := range [][]string{{"connection", "check", "chat"}, {"inspect", "chat", "--check", "--json"}, {"ps", "--check", "--json"}} {
		out, _ := s.command(t.Context(), args...).CombinedOutput()
		if !strings.Contains(string(out), "login_required") || strings.Contains(string(out), "secret") {
			t.Fatalf("%v: %s", args, out)
		}
	}
	if r := s.task("chat", plain, false); r.Error != "model_unavailable" || r.ProcessID != "" || r.Cause == nil ||
		*r.Cause != (driver.Cause{Reason: "signed_out", Account: "main"}) {
		t.Fatal(r)
	}
	if err := os.Remove(filepath.Join(dir, "signed-out")); err != nil {
		t.Fatal(err)
	}
	if s.run("connection", "check", "chat") != "ready" {
		t.Fatal("login check failed")
	}
	if _, err := os.Stat(filepath.Join(dir, "args")); err == nil {
		t.Fatal("the check sent a prompt")
	}
	if r := s.task("chat", plain, true); string(r.Result) != `"hello"` || r.BackendID == "" {
		t.Fatal(r)
	}
	args := claudeArgs(t, dir)
	if args[0] != "-p" || after(args, "--model") != "claude-sonnet-4-5" || after(args, "--tools") != "" ||
		after(args, "--mcp-config") != `{"mcpServers":{}}` || after(args, "--setting-sources") != "" || slices.Contains(args, "--allowedTools") ||
		after(args, "--permission-prompts") != "none" || !slices.Contains(args, "--restricted") || !slices.Contains(args, "--no-chrome") ||
		!slices.Contains(args, "--include-hook-events") {
		t.Fatal(args)
	}
	env, err := os.ReadFile(filepath.Join(dir, "env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range strings.Fields(string(env)) {
		if !slices.Contains([]string{"PATH", "HOME", "USER", "TMPDIR", "CLAUDE_CONFIG_DIR", "ENABLE_TOOL_SEARCH", "DISABLE_AUTOUPDATER", "MCP_TOOL_TIMEOUT", "MCP_TIMEOUT", "PWD", "SHLVL", "_", "OLDPWD"}, name) {
			t.Fatal("unexpected variable", name)
		}
	}
	// The CLI finds its keychain login by USER and keeps its MCP timeouts
	// out of the way of Manager's own limits.
	for _, name := range []string{"USER", "MCP_TOOL_TIMEOUT", "MCP_TIMEOUT"} {
		if !slices.Contains(strings.Fields(string(env)), name) {
			t.Fatal("missing variable", name)
		}
	}
	contains(t, s.run("stats", "chat"), "19 tokens")
	out := s.run("inspect", "chat", "--json")
	contains(t, out, `"model_engine": "claude-cli"`, `"accounts"`, `"name": "main"`, `"provider": "anthropic"`)
	if strings.Contains(out, dir) {
		t.Fatal("inspect printed a private path")
	}
	if out, err := s.command(t.Context(), "up", "chat").CombinedOutput(); err == nil || !strings.Contains(string(out), "one process per task") {
		t.Fatalf("kept a CLI Actor online: %s", out)
	}
	session := s.input(strings.Replace(plain, "r1", "s1", 1), "session", "chat", "--json")
	contains(t, session, `"type":"delta"`, `"text":"hello"`, `"result":"hello"`)
	if strings.Contains(session, "secret") || !slices.Contains(claudeArgs(t, dir), "--include-partial-messages") {
		t.Fatal(session)
	}
	// A running task shows its partial usage and the deadline its timer enforces.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var answer bytes.Buffer
	cmd := s.command(ctx, "run", "chat", "--json")
	cmd.Stdin, cmd.Stdout = strings.NewReader(`{"version":1,"request_id":"live","input":{"prompt":"slow"}}`), &answer
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := s.registry().Live("chat")
	for p == nil || p.Usage == nil || !p.Usage.Partial {
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(10 * time.Millisecond)
		p = s.registry().Live("chat")
	}
	if p.Usage.ModelCalls != 1 || p.Usage.Tokens.Input != 12 || p.Usage.ContextLimit != nil || p.Deadline == nil || !p.Deadline.After(p.Started) {
		t.Fatal(p.Usage, p.Deadline)
	}
	write(t, filepath.Join(dir, "continue"), "")
	if err := cmd.Wait(); err != nil || !strings.Contains(answer.String(), `"result":"slow"`) {
		t.Fatal(err, answer.String())
	}
	// A stopped run never gets the CLI's final total, so its counts stay
	// marked partial.
	if err := os.Remove(filepath.Join(dir, "continue")); err != nil {
		t.Fatal(err)
	}
	halt := s.command(ctx, "run", "chat", "--json")
	halt.Stdin = strings.NewReader(`{"version":1,"request_id":"halt","input":{"prompt":"slow"}}`)
	if err := halt.Start(); err != nil {
		t.Fatal(err)
	}
	for p = s.registry().Live("chat"); p == nil || p.Usage == nil || !p.Usage.Partial; p = s.registry().Live("chat") {
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(10 * time.Millisecond)
	}
	contains(t, s.run("stop", p.ID, "--request-id", "halt", "--json"), "stopped")
	_ = halt.Wait()
	for _, q := range s.registry().Processes {
		if q.ID == p.ID && (q.Status != "stopped" || q.Usage == nil || !q.Usage.Partial || q.Usage.ModelCalls != 1) {
			t.Fatal(q.Status, q.Usage)
		}
	}
	// A plugin from outside the CLI fails the run, and its path is not kept.
	if r := s.task("chat", `{"version":1,"request_id":"plugin","input":{"prompt":"plugin"}}`, false); r.Error != "init_plugins" || r.ProcessID == "" {
		t.Fatal(r)
	}
	// A run that finds no login fails with its own code, never its text.
	if r := s.task("chat", `{"version":1,"request_id":"nologin","input":{"prompt":"nologin"}}`, false); r.Error != "login_required" || r.ProcessID == "" {
		t.Fatal(r)
	}
	if out := s.run("logs", "chat"); strings.Contains(out, "logged in") || strings.Contains(out, "secret") {
		t.Fatal(out)
	}
	// A line over the limit stops the CLI. Its group gets SIGTERM and a
	// grace period, as Manager's tool server needs, then SIGKILL.
	began := time.Now()
	if r := s.task("chat", `{"version":1,"request_id":"huge","input":{"prompt":"huge"}}`, false); r.Error != "response_too_large" || r.ProcessID == "" {
		t.Fatal(r)
	}
	data, err := os.ReadFile(filepath.Join(dir, "child"))
	child, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || child <= 0 || time.Since(began) > 20*time.Second {
		t.Fatal("the CLI ran past the line limit", err, time.Since(began))
	}
	if _, err := os.Stat(filepath.Join(dir, "cleaned")); err != nil {
		t.Fatal("the CLI's group had no grace period", err)
	}
	for syscall.Kill(child, 0) == nil {
		if time.Since(began) > 25*time.Second {
			t.Fatal("a child of the CLI outlived the task")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := syscall.Kill(child, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatal(err)
	}
	// One Claude login serves every anthropic/ model a request names, and
	// no other provider's.
	write(t, path, host)
	if r := s.task("chat", `{"version":1,"request_id":"opus","model":"anthropic/claude-opus-4-1","input":{"prompt":"plain"}}`, true); r.Account != "main" || r.Model != "anthropic/claude-opus-4-1" ||
		after(claudeArgs(t, dir), "--model") != "claude-opus-4-1" {
		t.Fatal(r)
	}
	if r := s.task("chat", `{"version":1,"request_id":"gpt","model":"openai/gpt-5","input":{"prompt":"plain"}}`, false); r.Error != "model_unavailable" || r.ProcessID != "" {
		t.Fatal(r)
	}
	contains(t, s.run("stats", "--by", "account"), "main/anthropic/claude-opus-4-1", "main/anthropic/claude-sonnet-4-5")
	write(t, path, strings.Replace(host, "provider: anthropic", "provider: openai", 1))
	if r := s.task("chat", strings.Replace(plain, "r1", "r2", 1), false); r.Error != "connection_invalid" || r.ProcessID != "" {
		t.Fatal(r)
	}
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\n")
	s.run("compose", "apply")
	write(t, path, host)
	if r := s.task("chat", strings.Replace(plain, "r1", "r3", 1), false); r.Error != "connection_denied" || r.ProcessID != "" {
		t.Fatal(r)
	}
	s.checkPrivate()
}

// A request with a schema hands it to the CLI and answers with the object
// the CLI's StructuredOutput tool returned, once Manager has checked it,
// never with the model's text. A tool-free Actor gets the turns it needs.
// Verifies: S1.9.2.
func TestClaudeSchema(t *testing.T) {
	testenv.NeedUserName(t)
	s := newSandbox(t)
	path := s.register("chat", "docker-agent\nmodel: anthropic/claude-sonnet-4-5")
	dir := realDir(t)
	write(t, path, fmt.Sprintf(`version: 3
accounts:
  main: {provider: anthropic, driver: claude, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, accounts: [main]}
`, script(t, dir, "claude", claudeCLI), dir))
	const schema = `{"type":"object","properties":{"verdict":{"enum":["pass","fail"]}},"required":["verdict"]}`
	request := func(id, prompt string) string {
		return fmt.Sprintf(`{"version":1,"request_id":%q,"input":{"prompt":%q,"schema":%s}}`, id, prompt, schema)
	}
	// The model's prose, or text that is itself a valid answer, never
	// replaces the structured output.
	for i, prompt := range []string{"shaped", "shaped json"} {
		if r := s.task("chat", request(fmt.Sprint("a", i), prompt), true); string(r.Result) != `{"verdict":"pass"}` {
			t.Fatal(prompt, r)
		}
	}
	// A session with a schema streams no text, as on Docker Agent.
	session := s.input(request("s1", "shaped json"), "session", "chat", "--json")
	contains(t, session, `"result":{"verdict":"pass"}`)
	if strings.Contains(session, `"type":"delta"`) || strings.Contains(session, "It passes") || slices.Contains(claudeArgs(t, dir), "--include-partial-messages") {
		t.Fatal(session)
	}
	args := claudeArgs(t, dir)
	if after(args, "--json-schema") != schema || slices.Contains(args, "--max-turns") || !strings.Contains(after(args, "--system-prompt"), "calling StructuredOutput") {
		t.Fatal(args)
	}
	for i, prompt := range []string{"shaped absent", "shaped retries", "shaped mismatch"} {
		if r := s.task("chat", request(fmt.Sprint("r", i+2), prompt), false); r.Error != "invalid_result" || r.ProcessID == "" {
			t.Fatal(prompt, r)
		}
	}
	// The start check stays exact: the CLI's tool only with a schema, and
	// never missing then. A call to it without a schema is another tool.
	for i, test := range []struct{ request, code string }{
		{request("r5", "shaped unlisted"), "init_tools_missing"},
		{`{"version":1,"request_id":"r6","input":{"prompt":"shaped listed"}}`, "init_tools"},
		{`{"version":1,"request_id":"r7","input":{"prompt":"shaped"}}`, "unexpected_tool"},
	} {
		if r := s.task("chat", test.request, false); r.Error != test.code || r.ProcessID == "" {
			t.Fatal(i, r)
		}
		if i > 0 && slices.Contains(claudeArgs(t, dir), "--json-schema") {
			t.Fatal("a request without a schema gave the CLI one")
		}
	}
	s.checkPrivate()
}

// Granted Manager tools are the only tools. A call to any other tool
// fails the task with a safe code.
// Verifies: S1.9.2.
func TestClaudeTools(t *testing.T) {
	testenv.NeedUserName(t)
	s := newSandbox(t)
	dir := realDir(t)
	exe := script(t, dir, "claude", claudeCLI)
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: anthropic/claude-sonnet-4-5\npermissions: [mcp.call]\nmcp: {manager: [list]}\n")
	write(t, filepath.Join(s.dir, "compose.yaml"), `version: 1
identities: {app: {}}
roles: {chat: {brief: Answer the question., permissions: [mcp.call]}}
assignments: {app: [chat]}
networks: {team: {services: [manager]}}
actors:
  chat: {identity: app, role: chat, connection: work, agentfile: Agentfile, networks: [team]}
`)
	s.run("compose", "apply")
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 3
accounts:
  main: {provider: anthropic, driver: claude, executable: %q, config_dir: %q}
connections:
  work: {actor: chat, identity: app, role: chat, accounts: [main], networks: [team], mcp: {manager: [list]}}
`, exe, dir))
	if r := s.task("chat", `{"version":1,"request_id":"t1","input":{"prompt":"list"}}`, true); string(r.Result) != `"done"` {
		t.Fatal(r)
	}
	args := claudeArgs(t, dir)
	if !slices.Equal(args[len(args)-2:], []string{"--allowedTools", "mcp__manager__list"}) ||
		!strings.Contains(after(args, "--mcp-config"), `"__mcp"`) || after(args, "--tools") != "" {
		t.Fatal(args)
	}
	contains(t, s.run("stats", "chat"), "manager.list=1")
	// A run whose granted tool did not load fails instead of answering without it.
	if r := s.task("chat", `{"version":1,"request_id":"t3","input":{"prompt":"notools"}}`, false); r.Error != "init_tools_missing" || r.ProcessID == "" {
		t.Fatal(r)
	}
	if r := s.task("chat", `{"version":1,"request_id":"t2","input":{"prompt":"outside"}}`, false); r.Error != "unexpected_tool" || r.ProcessID == "" {
		t.Fatal(r)
	}
	s.checkPrivate()
}
