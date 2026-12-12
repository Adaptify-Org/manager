package driver

import (
	"slices"
	"strings"
	"testing"
)

// A Claude transcript must end with the right session, no incomplete
// calls and no tool outside the approved Manager tools.
// Verifies: F1.12.
func TestClaudeTranscript(t *testing.T) {
	const use = `{"type":"assistant","session_id":"abc","message":{"content":[{"type":"tool_use","id":"a","name":"mcp__manager__list"}]}}`
	const reply = `{"type":"user","session_id":"abc","message":{"content":[{"type":"tool_result","tool_use_id":"a","is_error":false}]}}`
	const end = `{"type":"result","subtype":"success","session_id":"abc","result":"93"}`
	const quota = `{"type":"result","session_id":"abc","is_error":true,"api_error_status":429,"num_turns":1}`
	for _, tc := range []struct{ stream, code string }{
		{use + reply + end, ""},
		{strings.Replace(use, "__list", "__send", 1) + reply + end, "unexpected_tool"},
		{strings.Replace(use, "mcp__manager__list", "Bash", 1) + reply + end, "unexpected_tool"},
		{strings.Replace(use, "__manager__", "__outside__", 1) + reply + end, "unexpected_tool"},
		{use + strings.Replace(reply, "false", "true", 1) + end, "tool_failed"},
		{use + end, "invalid_response"},
		{reply + end, "invalid_response"},
		{use + reply, "invalid_response"},
		{use + reply + strings.Replace(end, "abc", "def", 1), "invalid_response"},
		{end + end, "invalid_response"},
		{quota, "quota_refused"},
		{use + reply + quota, "driver_failed"},
	} {
		usage := new(Usage)
		result, err := claudeStream([]byte(tc.stream), "abc", []string{"list"}, nil, usage)
		if tc.code == "" {
			if err != nil || string(result) != `"93"` || usage.Tools["manager.list"] != 1 {
				t.Fatal(err, string(result))
			}
		} else if err == nil || err.Error() != tc.code || result != nil {
			t.Fatalf("want %s, got %v", tc.code, err)
		}
	}
}

// An untrusted team cannot select a credential or add arbitrary tools.
// Verifies: F1.12.
func TestClaudeGrants(t *testing.T) {
	for _, c := range []connection{
		{Driver: "claude", Keychain: "bad name", Executable: "/bin/sh", ConfigDir: t.TempDir()},
		{Driver: "codex", Keychain: "a", Executable: "/bin/sh", ConfigDir: t.TempDir()},
	} {
		if c.validate() == nil {
			t.Fatal("invalid keychain entry accepted")
		}
	}
	m := MCP{Executable: "/private/manager", Args: []string{"__mcp", "/private/project", "a", "id"}, Tools: []string{"list"}}
	args := m.claudeArgs("abc")
	if !slices.Contains(args, "mcp__manager__list") || slices.Contains(args, "mcp__manager__send") ||
		!slices.Contains(args, "--strict-mcp-config") || !slices.Contains(args, "dontAsk") {
		t.Fatal(args)
	}
	if slices.Contains((MCP{}).claudeArgs("abc"), "--allowedTools") {
		t.Fatal("granted tools to a delegated task")
	}
}
