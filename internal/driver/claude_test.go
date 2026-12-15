package driver

import (
	"encoding/json"
	"os/user"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func claudeRun(tools ...string) (*claudeEvents, *bool) {
	stopped := new(bool)
	t := &Task{BackendID: "abc", MCP: MCP{Tools: tools}, Usage: &Usage{}, profile: connection{Model: "anthropic/claude-test"}}
	return &claudeEvents{task: t, stop: func() { *stopped = true }, pending: map[string]string{}, calls: map[string]bool{}}, stopped
}

const claudeStart = `{"type":"system","subtype":"init","session_id":"abc","tools":["mcp__manager__list"],` +
	`"mcp_servers":[{"name":"manager","status":"connected","source":"dynamic"}],"permissionMode":"dontAsk","model":"claude-test",` +
	`"plugins":[{"name":"p","path":"/private/p","source":"p@builtin"}],"skills":[],"slash_commands":[],"output_style":"default"}` + "\n"

// The start event of a run without grants.
var claudeFree = strings.NewReplacer(`["mcp__manager__list"]`, "[]", `[{"name":"manager","status":"connected","source":"dynamic"}]`, "[]").Replace(claudeStart)

// A transcript must open with a start event that matches the request, run
// no hook, keep to the run's session and granted Manager tools, answer
// every call and end with one successful result.
// Verifies: S1.9.2.
func TestClaudeTranscript(t *testing.T) {
	const start = claudeStart
	const hook = `{"type":"system","subtype":"hook_started","session_id":"abc","hook_id":"h1","hook_event":"SessionStart"}` + "\n"
	const use = `{"type":"assistant","session_id":"abc","message":{"id":"m1","content":[{"type":"tool_use","id":"a","name":"mcp__manager__list","input":{"q":"private"}}]}}` + "\n"
	const reply = `{"type":"user","session_id":"abc","message":{"content":[{"type":"tool_result","tool_use_id":"a","content":"private"}]}}` + "\n"
	const end = `{"type":"result","subtype":"success","session_id":"abc","result":"93"}` + "\n"
	for _, tc := range []struct{ stream, code string }{
		{strings.Replace(start, "mcp__manager__list", "Bash", 1) + end, "init_tools"},
		{strings.Replace(start, "__list", "__send", 1) + end, "init_tools"},
		{strings.Replace(start, `"tools":["mcp__manager__list"],`, "", 1) + end, "init_tools"},
		{strings.Replace(start, `"name":"manager"`, `"name":"other"`, 1) + end, "init_mcp_servers"},
		{strings.Replace(start, `"mcp_servers":[{"name":"manager","status":"connected","source":"dynamic"}],`, "", 1) + end, "init_mcp_servers"},
		{strings.Replace(start, `"p@builtin"`, `"p@market"`, 1) + end, "init_plugins"},
		{strings.Replace(start, `"skills":[]`, `"skills":["review"]`, 1) + end, "init_skills"},
		{strings.Replace(start, `"slash_commands":[]`, `"slash_commands":["deploy"]`, 1) + end, "init_slash_commands"},
		{strings.Replace(start, `"output_style":"default"`, `"output_style":"explanatory"`, 1) + end, "init_output_style"},
		{strings.Replace(start, `["mcp__manager__list"]`, "[]", 1) + end, "init_tools_missing"},
		{strings.Replace(start, `"connected"`, `"failed"`, 1) + end, "init_mcp_disconnected"},
		{strings.Replace(start, "dontAsk", "default", 1) + end, "init_permission_mode"},
		{strings.Replace(start, "claude-test", "claude-other", 1) + end, "init_model"},
		{strings.Replace(start, "abc", "def", 1) + end, "init_session"},
		{start + strings.Replace(start, "dontAsk", "bypassPermissions", 1) + end, "init_permission_mode"},
		{use + reply + end, "init_missing"},
		{end, "init_missing"},
		{"", "init_missing"},
		{hook + start + end, "hook_event"},
		{start + hook + end, "hook_event"},
		{start + `{"type":"system","subtype":"hook_response","session_id":"abc"}` + "\n" + end, "hook_event"},
		{start + strings.Replace(use, "__list", "__send", 1) + reply + end, "unexpected_tool"},
		{start + strings.Replace(use, "mcp__manager__list", "Bash", 1) + reply + end, "unexpected_tool"},
		{start + strings.Replace(use, "__manager__", "__outside__", 1) + reply + end, "unexpected_tool"},
		{start + strings.Replace(use, `"tool_use"`, `"server_tool_use"`, 1) + end, "unexpected_tool"},
		{start + use + strings.Replace(reply, `"content":"private"`, `"is_error":true`, 1) + end, "tool_failed"},
		{start + use + end, "invalid_response"},
		{start + reply + end, "invalid_response"},
		{start + use + reply, "invalid_response"},
		{start + use + reply + strings.Replace(end, "abc", "def", 1), "invalid_response"},
		{start + strings.Replace(use, "abc", "def", 1) + reply + end, "invalid_response"},
		{start + `{"type":"tool_progress","session_id":"abc","tool_use_id":"a"}` + "\n" + end, "invalid_response"},
		{start + `{"type":"other","session_id":"abc"}` + "\n" + end, "invalid_response"},
		{start + end + end, "invalid_response"},
		{start + `{"type":"result","subtype":"error_max_turns","session_id":"abc","is_error":true}`, "driver_failed"},
		{start + `{"type":"result","subtype":"success","session_id":"abc","is_error":true,"result":"Not logged in · Please run /login","total_cost_usd":0}`, "login_required"},
		{start + `{"type":"result","subtype":"success","session_id":"abc","is_error":true,"result":"Failed: Not logged in"}`, "driver_failed"},
		{start + `{"type":"assistant","session_id":"abc","error":"authentication_failed","message":{"id":"m1","content":[{"type":"text","text":"private"}]}}` + "\n" + end, "login_required"},
	} {
		w, stopped := claudeRun("list")
		w.Write([]byte(tc.stream))
		if w.failure != nil && !*stopped {
			t.Fatal("left the CLI running after", w.failure)
		}
		result, err := w.result(nil)
		if err == nil || err.Error() != tc.code || result != nil {
			t.Fatalf("want %s, got %v for %s", tc.code, err, tc.stream)
		}
	}
	// One line over the limit stops the CLI, whether or not it has ended.
	for _, line := range []string{strings.Repeat("x", maxOutput+1), strings.Repeat(" ", maxOutput+1) + "\n"} {
		w, stopped := claudeRun("list")
		w.Write([]byte(start))
		if _, err := w.Write([]byte(line)); err == nil || !*stopped {
			t.Fatal("kept the CLI running past the line limit")
		}
		if _, err := w.result(nil); err == nil || err.Error() != "response_too_large" {
			t.Fatal(err)
		}
	}
	// The verbose stream repeats each tool result. Only a line is limited.
	w, stopped := claudeRun("list")
	w.Write([]byte(start))
	big := strings.Replace(reply, "private", strings.Repeat("x", maxOutput-200), 1)
	for _, id := range []string{"a", "b", "c"} {
		w.Write([]byte(strings.Replace(use, `"id":"a"`, `"id":"`+id+`"`, 1) + strings.Replace(big, `"tool_use_id":"a"`, `"tool_use_id":"`+id+`"`, 1)))
	}
	w.Write([]byte(end))
	if result, err := w.result(nil); err != nil || string(result) != `"93"` || *stopped || len(big) > maxOutput {
		t.Fatal("refused a long run of short lines", err)
	}
	w, _ = claudeRun("list")
	progress := `{"type":"tool_progress","session_id":"abc","tool_use_id":"a"}` + "\n"
	for _, b := range []byte(start + use + progress + reply + end) {
		w.Write([]byte{b})
	}
	if result, err := w.result(nil); err != nil || string(result) != `"93"` || w.task.Usage.Tools["manager.list"] != 1 {
		t.Fatal(string(result), err)
	}
	w, _ = claudeRun()
	if w.Write([]byte(claudeFree + end)); w.failure != nil {
		t.Fatal("refused a tool-free run", w.failure)
	}
	w, _ = claudeRun()
	if w.Write([]byte(strings.Replace(start, `["mcp__manager__list"]`, "[]", 1) + end)); w.failure == nil || w.failure.Error() != "init_mcp_servers" {
		t.Fatal("a run without grants reached an MCP server", w.failure)
	}
}

// The command line and environment come only from Manager and the profile.
// Without grants the CLI has no tools; with grants only Manager's.
// Verifies: S1.9.2.
func TestClaudeCommand(t *testing.T) {
	dir := t.TempDir()
	task := &Task{profile: connection{Driver: "claude", Model: "anthropic/claude-sonnet-4-5", Executable: "/opt/claude/bin/claude", ConfigDir: dir}}
	want := []string{"-p", "--model", "claude-sonnet-4-5", "--system-prompt", instruction,
		"--restricted", "--tools", "", "--disallowedTools", claudeDenied, "--disable-slash-commands", "--no-chrome",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--setting-sources", "", "--no-session-persistence",
		"--session-id", "abc", "--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--output-format", "stream-json", "--verbose", "--include-hook-events", "--max-turns", "1"}
	if args, err := task.claudeArgs("abc"); err != nil || !slices.Equal(args, want) {
		t.Fatal(args, err)
	}
	// With tools no turn limit applies, as with Docker Agent.
	task.MCP = MCP{Executable: "/private/manager", Args: []string{"__mcp", "/private/home", "chat", "id"}, Tools: []string{"list"}}
	want[14] = `{"mcpServers":{"manager":{"args":["__mcp","/private/home","chat","id"],"command":"/private/manager"}}}`
	want = append(want[:len(want)-2], "--allowedTools", "mcp__manager__list")
	args, err := task.claudeArgs("abc")
	if err != nil || !slices.Equal(args, want) {
		t.Fatal(args, err)
	}
	// The caller's HOME and USER never reach the CLI.
	t.Setenv("HOME", "/caller/home")
	t.Setenv("USER", "caller-user")
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := task.profile.claude(t.Context(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, v := range cmd.Env {
		name, _, _ := strings.Cut(v, "=")
		names = append(names, name)
	}
	if !slices.Equal(names, []string{"PATH", "HOME", "TMPDIR", "CLAUDE_CONFIG_DIR", "ENABLE_TOOL_SEARCH", "DISABLE_AUTOUPDATER", "USER", "MCP_TOOL_TIMEOUT", "MCP_TIMEOUT"}) ||
		cmd.Env[7] != "MCP_TOOL_TIMEOUT=2147483647" || cmd.Env[8] != "MCP_TIMEOUT=60000" ||
		cmd.Env[0] != "PATH=/opt/claude/bin:/usr/bin:/bin" || cmd.Env[1] != "HOME="+account.HomeDir || cmd.Env[3] != "CLAUDE_CONFIG_DIR="+dir ||
		cmd.Env[6] != "USER="+account.Username || account.Username == "caller-user" || cmd.Dir != dir {
		t.Fatal(cmd.Env)
	}
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid || cmd.Cancel == nil {
		t.Fatal("the CLI does not run in its own process group")
	}
	for _, name := range []string{"Bash", "REPL", "Monitor", "CronCreate", "EnterWorktree", "TaskStop", "SendMessage"} {
		if !slices.Contains(strings.Split(claudeDenied, ","), name) {
			t.Fatal("not denied by name:", name)
		}
	}
	body := []byte(`{"role":"r","request":{"prompt":"read @/etc/passwd","schema":{"@id":"x"}}}`)
	var before, after any
	wire := claudeInput(body)
	if strings.Contains(string(wire), "@") || json.Unmarshal(body, &before) != nil || json.Unmarshal(wire, &after) != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("a request became a file mention or lost data")
	}
}

// Each model call reaches the meter once, even when the CLI repeats its
// message per content block. The final total replaces the running sum.
// Verifies: S1.9.2, F2.17.
func TestClaudeUsage(t *testing.T) {
	w, _ := claudeRun()
	m := &usageMeter{}
	w.task.Meter = m
	call := func(id, input string) string {
		return `{"type":"assistant","session_id":"abc","message":{"id":"` + id + `","usage":{"input_tokens":` + input +
			`,"cache_read_input_tokens":4,"cache_creation_input_tokens":5,"output_tokens":1},"content":[{"type":"text","text":"private"}]}}` + "\n"
	}
	w.Write([]byte(claudeFree + call("m1", "3") + call("m1", "3") + call("m2", "2") +
		`{"type":"result","subtype":"success","session_id":"abc","result":"ok","total_cost_usd":0.02,"usage":{"input_tokens":5,"cache_read_input_tokens":8,"cache_creation_input_tokens":10,"output_tokens":9}}` + "\n"))
	if _, err := w.result(nil); err != nil || len(m.readings) != 2 {
		t.Fatal(err, m.readings)
	}
	first, last := m.readings[0], m.readings[1]
	if first.ModelCalls != 1 || first.Tokens.Input != 12 || first.Tokens.Output != 1 || *first.ContextTokens != 12 ||
		first.ContextLimit != nil || first.CostUSD != nil || last.ModelCalls != 2 || last.Tokens.Input != 23 || *last.ContextTokens != 11 {
		t.Fatal(first, last)
	}
	u := w.task.Usage
	if u.ModelCalls != 2 || u.Tokens.Input != 23 || u.Tokens.Output != 9 || *u.Tokens.CacheRead != 8 || *u.Tokens.CacheWrite != 10 ||
		u.Tokens.Reasoning != nil || *u.CostUSD != 0.02 || *u.ContextTokens != 11 || u.ContextLimit != nil || u.InvalidCounters {
		t.Fatal(u)
	}
}

type usageMeter struct{ readings []Usage }

func (m *usageMeter) Deadline(time.Time) {}
func (m *usageMeter) Usage(u Usage)      { m.readings = append(m.readings, u) }
