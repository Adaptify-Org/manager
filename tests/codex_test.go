package tests

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// The registered Role supplies the style for the host-owned profile.
// A tool event, failed or unfinished turn,
// invalid thread ID or malformed answer cannot become an application result.
// Verifies: F1.9.
func TestCodexTasks(t *testing.T) {
	s := newSandbox(t)
	path := s.register("chat", "codex")
	dir := t.TempDir()
	exe := script(t, dir, "codex", fakeCodex)
	write(t, path, fmt.Sprintf(`version: 1
connections:
  approved:
    driver: codex
    actor: chat
    identity: app
    role: chat
    executable: %q
    config_dir: %q
`, exe, dir))
	if got := s.task("chat", chatRequest("login", "valid"), false); got.Error != "login_required" || got.ProcessID != "" {
		t.Fatal(got)
	}
	write(t, filepath.Join(dir, "ready"), "")
	if s.run("connection", "check", "chat") != "ready" {
		t.Fatal("login check failed")
	}
	r := s.task("chat", chatRequest("first", "valid"), true)
	if r.BackendID != "01234567-abcd-1234-dead-0123456789ab" || string(r.Result) != `{"reply":"secret-answer"}` {
		t.Fatal(r)
	}
	if !strings.Contains(s.run("history", "chat"), r.BackendID) {
		t.Fatal("provider ID missing")
	}
	for _, tc := range []struct{ name, code string }{
		{"unfinished", "invalid_response"}, {"tool", "unexpected_tool"},
		{"bad", "invalid_result"}, {"invalid-id", "invalid_response"},
		{"failure", "driver_failed"},
	} {
		got := s.task("chat", chatRequest(tc.name, tc.name), false)
		if got.Error != tc.code || got.Result != nil || got.Status != "failed" {
			t.Fatal(tc.name, got)
		}
	}
	s.checkPrivate()
}

const fakeCodex = `
test -n "$CODEX_HOME"
if env | grep -E '^(ANTHROPIC_API_KEY|UNRELATED_API_KEY|CORTEXOS_SOCKET|CLAUDE_CONFIG_DIR)='; then exit 5; fi
if test "$*" = "login status"; then test -f "$CODEX_HOME/ready"; exit; fi
test ! -f compose.yaml
case "$*" in *secret*) exit 7;; esac
case "$*" in *"-a never exec --ephemeral --json"*"--ignore-user-config --sandbox read-only"*"--disable shell_tool"*"--disable apps"*"--disable plugins"*) ;; *) exit 8;; esac
case "$*" in *'-c personality="none"'*'-c features.sleep_tool=false'*) ;; *) exit 10;; esac
request=$(cat)
case "$request" in *"Registered instructions."*"secret-policy"*"schema"*) ;; *) exit 9;; esac
id=01234567-abcd-1234-dead-0123456789ab
case "$request" in *invalid-id*) id=secret-do-not-store;; esac
printf '{"type":"thread.started","thread_id":"%s"}\n' "$id"
echo '{"type":"turn.started"}'
case "$request" in
  *unfinished*) exit 0;;
  *'"prompt":"tool"'*) echo '{"type":"item.completed","item":{"type":"mcp_tool_call"}}';;
  *failure*) echo secret-private-error >&2; exit 3;;
esac
case "$request" in
  *'"prompt":"bad"'*) echo '{"type":"item.completed","item":{"type":"agent_message","text":"{}"}}';;
  *) printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"reply\":\"secret-answer\"}"}}';;
esac
echo '{"type":"turn.completed"}'
`
