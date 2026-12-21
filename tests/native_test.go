package tests

import (
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	mgr "manager/runtime"
)

// Exercise the shipped team through the real CLI, without a provider account.
// The two stubs check different client protocols, not a Docker adapter.
// Verifies: S1.9.3, F1.8, S1.9.4, F1.10.
func TestNativeClients(t *testing.T) {
	s := newSandbox(t)
	example := func(name string) string {
		b, err := os.ReadFile(filepath.Join("../examples/native", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, name := range []string{"compose.yaml", "Agentfile.claude", "Agentfile.codex"} {
		write(t, filepath.Join(s.dir, name), example(name))
	}
	s.run("compose", "apply")
	path := s.run("connection", "path")
	dir := t.TempDir()
	binding := strings.ReplaceAll(example("connections.example.yaml"), "/absolute/path/to", dir)
	const common = `
if env | grep -qE '^(ANTHROPIC_API_KEY|UNRELATED_API_KEY|CORTEXOS_SOCKET|MANAGER_HOME)='; then exit 2; fi
if test "$*" = --version; then exit 0; fi
test ! -f compose.yaml
case "$*" in *secret*|*"Work independently"*|*"dangerously"*|*"shell.approval_mode"*) exit 3;; esac
case "$*" in *"__mcp"*) ;; *) exit 4;; esac
case "$(cat)" in *'"role":"Work independently'*'"prompt":"secret"'*) ;; *) exit 5;; esac
echo private-error >&2
`
	script(t, dir, "claude", common+`
test "$CLAUDE_CONFIG_DIR" = "$(dirname "$0")/.claude"
case "$*" in *"--restricted --tools  --strict-mcp-config"*"--model sonnet"*"Choose how to work"*"--allowedTools"*"mcp__manager__board"*) ;; *) exit 6;; esac
echo '{"type":"system","subtype":"init","session_id":"01234567-abcd-1234-dead-0123456789ab","tools":["mcp__manager__board","mcp__manager__inbox"]}'
echo '{"type":"result","session_id":"01234567-abcd-1234-dead-0123456789ab","subtype":"success","stop_reason":"end_turn","is_error":false,"result":"42"}'
`)
	script(t, dir, "codex", common+`
test "$CODEX_HOME" = "$(dirname "$0")/.codex"
grep -q 'Choose how to work' instructions.md
case "$*" in *"--ignore-user-config"*"--ephemeral"*"--sandbox read-only"*"--model gpt-6.3-astra"*"--disable shell_tool"*'mcp_servers.manager.tools.board.approval_mode="approve"'*) ;; *) exit 7;; esac
echo '{"type":"thread.started","thread_id":"01234567-abcd-1234-dead-0123456789ab"}'
echo '{"type":"turn.started"}'
echo '{"type":"item.completed","item":{"type":"agent_message","text":"42","phase":"final_answer"}}'
echo '{"type":"turn.completed"}'
`)
	for _, actor := range []string{"claude", "codex"} {
		if err := os.Mkdir(filepath.Join(dir, "."+actor), 0700); err != nil {
			t.Fatal(err)
		}
		body := `{"version":1,"request_id":"` + actor + `","project":"demo","workspace_id":"` + strings.Repeat("a", 64) + `","scope":"native/check","input":{"prompt":"secret","schema":{"type":"integer"}}}`
		write(t, path, strings.ReplaceAll(binding, "[inbox, board]", "[inbox]"))
		if r := s.task(actor, strings.Replace(body, `"scope":"native/check",`, "", 1), false); r.Error != "connection_denied" || r.ProcessID != "" {
			t.Fatal(r)
		}
		write(t, path, binding)
		// A native connection's account serves its own provider only.
		other := map[string]string{"claude": "openai/gpt-6.3-astra", "codex": "anthropic/sonnet"}[actor]
		if r := s.task(actor, strings.Replace(body, `"version":1`, `"version":1,"model":"`+other+`"`, 1), false); r.Error != "model_unavailable" || r.ProcessID != "" {
			t.Fatal(r)
		}
		s.run("connection", "check", actor)
		if _, err := s.command(t.Context(), "start", actor).CombinedOutput(); err == nil {
			t.Fatal("started resident", actor)
		}
		if r := s.task(actor, body, true); string(r.Result) != "42" || r.BackendID == "" {
			t.Fatal(r)
		}
		bad := strings.NewReplacer(`"request_id":"`, `"request_id":"bad-`, `"integer"`, `"boolean"`).Replace(body)
		if r := s.task(actor, bad, false); r.Error != "invalid_result" || r.Result != nil {
			t.Fatal(r)
		}
	}
	contains(t, s.run("ps", "--check"), "one-shot", "claude-code", "codex-cli")
	s.checkPrivate()
}

// Verifies: S2.7.4, S1.21.7, S1.21.6, F1.21, S1.21.1, S1.21.2, S1.9.3.
func TestNativeDevelopment(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS development sandbox")
	}
	s := newSandbox(t)
	parent, err := filepath.EvalSymlinks(filepath.Dir(s.home))
	if err != nil {
		t.Fatal(err)
	}
	s.home = filepath.Join(parent, "state")
	root := filepath.Join(parent, "source")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "--template=", "-b", "main"}, {"-c", "user.name=fixture", "-c", "user.email=fixture@localhost", "commit", "--allow-empty", "-m", "base"}} {
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = root
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + root, "GIT_CONFIG_NOSYSTEM=1"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	exe := filepath.Join(parent, "fixture")
	if out, err := exec.Command("go", "build", "-o", exe, "./testdata/native").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	example := func(name string) string {
		b, err := os.ReadFile(filepath.Join("../examples/native", name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(b), "[inbox, board]", "[inbox, board, shell, split]")
	}
	for _, name := range []string{"compose.yaml", "Agentfile.claude", "Agentfile.codex"} {
		write(t, filepath.Join(s.dir, name), strings.ReplaceAll(example(name), "networks: [team]", "instances: true, networks: [team]"))
	}
	s.run("compose", "apply")
	path := s.run("connection", "path")
	cfg := example("connections.example.yaml")
	// A granted source folder may not sit inside an account's login folder.
	login := filepath.Join(parent, "login")
	if err := os.Mkdir(login, 0700); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{"codex", "claude"} {
		cfg = strings.NewReplacer("/absolute/path/to/"+actor, exe, "/absolute/path/to/."+actor, login).Replace(cfg)
		peer := "codex"
		if actor == "codex" {
			peer = "claude"
		}
		cfg = strings.Replace(cfg, "    actor: "+actor, "    actor: "+actor+"\n    shell: {persist: true}\n    development:\n      demo: {root: "+root+", branch: main, gate: [/usr/bin/true], review_peer: "+peer+"}", 1)
	}
	ws := strings.Repeat("a", 64)
	body := fmt.Sprintf(`{"version":1,"request_id":"edit","project":"demo","workspace_id":%q,"input":{"prompt":"fixture"}}`, ws)
	write(t, path, cfg)
	contains(t, s.run("inspect", "claude", "--json"), `"supports_review_handoff": true`)
	for _, bad := range []string{strings.Replace(body, "demo", "other", 1), strings.Replace(body, `"workspace_id":"`+ws+`",`, "", 1)} {
		if r := s.task("claude", bad, false); r.ProcessID != "" {
			t.Fatal(r)
		}
	}
	for _, bad := range []string{strings.ReplaceAll(cfg, "persist: true", "persist: false"), strings.ReplaceAll(cfg, "persist: true", "persist: true, executable: /bin/sh"), strings.ReplaceAll(cfg, "[inbox, board, shell, split]", "[inbox, board]")} {
		write(t, path, bad)
		if r := s.task("claude", body, false); r.ProcessID != "" {
			t.Fatal(r)
		}
	}
	write(t, path, cfg)
	first := s.task("claude", strings.Replace(body, `"version":1`, `"version":1,"capture_changes":true`, 1), true)
	if len(first.ChangeID) != 64 {
		t.Fatal(first)
	}
	review := fmt.Sprintf(`{"version":1,"request_id":"check","project":"demo","workspace_id":%q,"review":{"process_id":%q,"workspace_id":%q,"change_id":%q},"verify_changes":true,"input":{"prompt":"verify"}}`, ws, first.ProcessID, ws, first.ChangeID)
	for _, peer := range []string{"claude", "codex"} {
		write(t, path, strings.Replace(cfg, ", review_peer: "+peer, "", 1))
		if got := s.task("codex", review, false); got.Error != "handoff_unavailable" || got.ProcessID != "" {
			t.Fatal(got)
		}
	}
	write(t, path, cfg)
	got := s.task("codex", review, true)
	if got.ChangeID != first.ChangeID || got.Checks != "passed" || len(got.Candidate) != 40 || string(got.Result) != `"verified"` {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(root, "new")); !os.IsNotExist(err) {
		t.Fatal("changed original")
	}
	files, err := filepath.Glob(filepath.Join(filepath.Dir(path), "workspaces", "*.dev", "repo", "new"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	if data, err := os.ReadFile(files[0]); err != nil || string(data) != "evidence\n" {
		t.Fatal("review modified source", err)
	}

	split := strings.NewReplacer(`"edit"`, `"parent"`, `"version":1`, `"version":1,"allow_split":true,"capture_changes":true`, `"fixture"`, `"split fixture"`).Replace(body)
	for _, bad := range []string{strings.Replace(split, `"capture_changes":true,`, "", 1), strings.Replace(review, `"review":`, `"allow_split":true,"review":`, 1)} {
		if got := s.task("claude", bad, false); got.ProcessID != "" {
			t.Fatal(got)
		}
	}
	for _, peer := range []string{"claude", "codex"} {
		write(t, path, strings.Replace(cfg, ", review_peer: "+peer, "", 1))
		if got := s.task("claude", split, false); got.ProcessID != "" {
			t.Fatal(got)
		}
	}
	write(t, path, cfg)
	publish := strings.NewReplacer(`"edit"`, `"publish"`, `"fixture"`, `"publish fixture"`, `"version":1`, `"version":1,"scope":"match/tests"`).Replace(body)
	s.task("codex", publish, true)
	if got := s.task("claude", split, true); len(got.ChangeID) != 64 || got.ChangeID == first.ChangeID {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(files[0]); err != nil || string(data) != "evidence\naddition\n" {
		t.Fatal("parent did not integrate delta", string(data), err)
	}
	if _, err := os.Stat(filepath.Join(root, "child")); !os.IsNotExist(err) {
		t.Fatal("host checkout changed")
	}
	if leftovers, err := filepath.Glob(filepath.Join(filepath.Dir(path), "workspaces", "*-review-*")); err != nil || len(leftovers) != 0 {
		t.Fatal(leftovers, err)
	}
	// An ordinary terminal cannot elevate itself by setting capture flags.
	host, err := mgr.Open(filepath.Dir(path), s.exe)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := host.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	address, err := mgr.BoardAddress("demo", ws)
	if err != nil {
		t.Fatal(err)
	}
	box := host.OpenInbox(&reg, "claude")
	plain, err := host.SessionAt("claude", rand.Text(), reg.Revision, box)
	if err != nil {
		t.Fatal(err)
	}
	if res := plain.Turn(t.Context(), strings.NewReader(strings.Replace(split, `"parent"`, `"ordinary"`, 1)), nil); res.Error != "handoff_unavailable" || res.ProcessID != "" {
		t.Fatal(res)
	}
	if _, err := plain.WorkPatch(t.Context()); err == nil {
		t.Fatal("ordinary chat could read private diff")
	}
	work, peer, err := box.WorkSession(address, rand.Text())
	if err != nil || peer != "codex" {
		t.Fatal(peer, err)
	}
	if res := work.Turn(t.Context(), strings.NewReader(strings.Replace(body, ws, strings.Repeat("b", 64), 1)), nil); res.Error != "session_changed" || res.ProcessID != "" {
		t.Fatal(res)
	}
	chat := strings.Replace(body, `"edit"`, `"work-turn"`, 1)
	if res := work.Turn(t.Context(), strings.NewReader(chat), nil); res.Status != "succeeded" || len(res.ChangeID) != 64 {
		t.Fatal(res)
	}
	// The next turn can opt in to one helper; use a clean runner to avoid
	// a previous test's child file altering the fixture's starting state.
	blue := strings.Repeat("d", 64)
	fresh, _ := mgr.BoardAddress("demo", blue)
	work, _, err = box.WorkSession(fresh, rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	s.task("codex", strings.NewReplacer(ws, blue, `"publish"`, `"work-publish"`).Replace(publish), true)
	if res := work.Turn(t.Context(), strings.NewReader(strings.NewReplacer(ws, blue, `"edit"`, `"work-first"`).Replace(body)), nil); res.Status != "succeeded" {
		t.Fatal(res)
	}
	next := strings.NewReplacer(ws, blue, `"parent"`, `"work-next"`).Replace(split)
	if res := work.Turn(t.Context(), strings.NewReader(next), nil); res.Status != "succeeded" || len(res.ChangeID) != 64 {
		t.Fatal(res)
	}
	patch, err := work.WorkPatch(t.Context())
	if err != nil || !strings.Contains(string(patch), "+contribution") || !strings.Contains(string(patch), "+addition") || strings.Contains(string(patch), "MEMORY.md") {
		t.Fatal("missing integrated patch", err)
	}
	write(t, path, strings.ReplaceAll(cfg, ", review_peer: codex", ""))
	if _, err := work.WorkPatch(t.Context()); err == nil {
		t.Fatal("revoked copy remained readable")
	}

}
