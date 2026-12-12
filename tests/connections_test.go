package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One Process tries logins in order. Only an explicit first-turn quota
// refusal may advance the list after submission.
// Verifies: F1.10.
func TestConnectionOrder(t *testing.T) {
	s := newSandbox(t)
	path := s.register("chat", "codex")
	compose := filepath.Join(s.dir, "compose.yaml")
	base, err := os.ReadFile(compose)
	if err != nil {
		t.Fatal(err)
	}
	set := func(order string) {
		write(t, compose, strings.Replace(string(base), "connection: approved", "connection: "+order, 1))
	}
	for _, bad := range []string{"[]", "[work, work]", "[work, {}]", "[../other]", "[work, null]"} {
		set(bad)
		if s.command(t.Context(), "compose", "check").Run() == nil {
			t.Fatal("accepted", bad)
		}
	}
	set("[work, backup]")
	s.run("compose", "apply")
	dir := t.TempDir()
	work, backup := filepath.Join(dir, "work"), filepath.Join(dir, "backup")
	for _, d := range []string{work, backup} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	exe := script(t, dir, "codex", fallbackCLI)
	host := fmt.Sprintf(`version: 1
connections:
  work: {actor: chat, identity: app, role: chat, driver: codex, executable: %q, config_dir: %q}
  backup: {actor: chat, identity: app, role: chat, driver: codex, executable: %q, config_dir: %q}
`, exe, work, exe, backup)
	write(t, path, strings.Replace(host, "backup: {actor: chat", "backup: {actor: other", 1))
	if r := s.task("chat", chatRequest("denied", "valid"), false); r.Error != "connection_denied" || r.ProcessID != "" {
		t.Fatal(r)
	}
	write(t, path, host)
	if r := s.task("chat", chatRequest("out", "valid"), false); r.Error != "login_required" || r.ProcessID != "" {
		t.Fatal(r)
	}
	write(t, filepath.Join(backup, "ready"), "")
	s.run("connection", "check", "chat")
	contains(t, s.run("ps", "--check"), "1 of 1 ready locally", "backup", "quota is unknown")
	contains(t, s.run("inspect", "chat", "--check", "--json=false"), "work -> backup", "ready via backup", "quota unknown")
	s.task("chat", chatRequest("logged-out", "valid"), true)
	write(t, filepath.Join(work, "ready"), "")
	s.task("chat", chatRequest("priority", "valid"), true)
	s.task("chat", chatRequest("declined", "quota"), true)
	s.task("chat", chatRequest("declined", "quota"), false)
	for _, prompt := range []string{"partial", "ambiguous", "invalid", "timeout", "exhausted"} {
		r := s.task("chat", chatRequest(prompt, prompt), false)
		if prompt == "exhausted" && r.Error != "quota_refused" {
			t.Fatal(r)
		}
	}
	p := s.registry().Processes
	if len(p) != 8 || p[0].Connection != "backup" || p[1].Connection != "work" || p[2].Connection != "backup" {
		t.Fatal(p)
	}
	if p[0].Usage.Attempts != 1 || p[2].Usage.Attempts != 2 {
		t.Fatal("fallback attempts counted incorrectly")
	}
	hits, err := os.ReadFile(filepath.Join(dir, "hits"))
	if err != nil || string(hits) != "backup\nwork\nwork\nbackup\nwork\nwork\nwork\nwork\nwork\nbackup\n" {
		t.Fatalf("unexpected profile attempts %q %v", hits, err)
	}
	s.checkPrivate()
}

const fallbackCLI = `
if test "$*" = "login status"; then test -f "$CODEX_HOME/ready"; exit; fi
profile=$(basename "$CODEX_HOME")
echo "$profile" >> "$CODEX_HOME/../hits"
input=$(cat)
echo '{"type":"thread.started","thread_id":"01234567-abcd-1234-dead-0123456789ab"}'
echo '{"type":"turn.started"}'
case "$input" in
  *partial*) echo '{"type":"item.completed","item":{"type":"reasoning"}}';;
  *ambiguous*) echo private-error >&2; exit 1;;
  *timeout*) echo '{"type":"turn.failed","error":{"message":"timeout"}}'; exit 1;;
  *invalid*) echo '{"type":"item.completed","item":{"type":"agent_message","text":"{}"}}'; echo '{"type":"turn.completed"}'; exit;;
esac
case "$profile $input" in
  work*quota*|*exhausted*|*partial*)
    echo '{"type":"error","message":"You\u0027ve hit your usage limit."}'
    echo '{"type":"turn.failed","error":{"code":"usage_limit_reached"}}'
    exit 1;;
esac
echo '{"type":"item.completed","item":{"type":"agent_message","text":"{\"reply\":\"ok\"}"}}'
echo '{"type":"turn.completed"}'
`

// Claude uses its own profile directory and a fresh session on fallback.
// Verifies: F1.10.
func TestClaudeFallback(t *testing.T) {
	s := newSandbox(t)
	dir, path, host := claudeSetup(t, s, 30)
	backup := t.TempDir()
	compose := filepath.Join(s.dir, "compose.yaml")
	base, err := os.ReadFile(compose)
	if err != nil {
		t.Fatal(err)
	}
	write(t, compose, strings.Replace(string(base), "connection: approved", "connection: [approved, second]", 1))
	s.run("compose", "apply")
	write(t, filepath.Join(dir, "ready"), "")
	write(t, filepath.Join(backup, "ready"), "")
	decline := script(t, dir, "decline", `
if test "$1" = auth; then echo '{"loggedIn":true}'; exit; fi
cat >/dev/null
echo '{"type":"result","is_error":true,"num_turns":1,"api_error_status":429,"total_cost_usd":0,"usage":{"output_tokens":0}}'
exit 1
`)
	host = strings.Replace(host, filepath.Join(dir, "claude"), decline, 1)
	host += fmt.Sprintf("  second: {actor: chat, identity: app, role: chat, driver: claude, executable: %q, config_dir: %q}\n", filepath.Join(dir, "claude"), backup)
	write(t, path, host)
	r := s.task("chat", chatRequest("one", "secret-prompt"), true)
	if r.BackendID == "" || s.registry().Processes[0].Connection != "second" {
		t.Fatal(r)
	}
	s.checkPrivate()
}
