package tests

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Verifies: S1.21.1, S1.21.2.
// Two distinct runners exercise the real CLI, provider adapter, MCP server
// and private shells. No real Docker or provider account is used.
func TestReviewHandoff(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS development sandbox")
	}
	s := newSandbox(t)
	parent, err := filepath.EvalSymlinks(filepath.Dir(s.home))
	if err != nil {
		t.Fatal(err)
	}
	s.home = filepath.Join(parent, "state")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = root
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + root, "GIT_CONFIG_NOSYSTEM=1"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	git("init", "-b", "feature/example")
	commit := func() {
		git("-c", "user.name=Tester", "-c", "user.email=t@localhost", "commit", "--allow-empty", "-m", "example")
	}
	commit()
	provider := filepath.Join(root, "fixture")
	if out, err := exec.Command("go", "build", "-o", provider, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	sock := s.exe + ".sock"
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	s.dir = filepath.Join(root, "team")
	if err := os.CopyFS(s.dir, os.DirFS("../examples/shell")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.dir, "compose.yaml")
	team, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	write(t, file, string(team)+"    runner_instances: true\n")
	s.run("compose", "apply")
	path := s.run("connection", "path")
	write(t, path, fmt.Sprintf(`version: 1
connections:
  builder:
    actor: builder
    identity: team
    role: builder
    driver: docker-agent
    model: openai/gpt-5
    executable: %q
    config_dir: %q
    networks: [local]
    mcp: {manager: [shell]}
    shell: {persist: true, executable: /usr/bin/false, socket: %q, image: "sha256:%s"}
    development:
      app: {root: %q, branch: feature/example}
      other: {root: %q, branch: feature/example}
`, provider, root, sock, strings.Repeat("a", 64), root, root))
	contains(t, s.run("inspect", "builder", "--json"), `"supports_review_handoff": true`)
	red, blue := strings.Repeat("a", 64), strings.Repeat("b", 64)
	capture := fmt.Sprintf(`{"version":1,"request_id":"build","project":"app","workspace_id":%q,"capture_changes":true,"input":{"prompt":"handoff fixture"}}`, red)
	first := s.task("builder", capture, true)
	if len(first.ChangeID) != 64 {
		t.Fatalf("capture: %+v", first)
	}
	commit() // The upstream branch can move without changing the review.
	check := fmt.Sprintf(`{"version":1,"request_id":"review","project":"app","workspace_id":%q,"review":{"process_id":%q,"workspace_id":%q,"change_id":%q},"input":{"prompt":"git diff --cached handoff fixture"}}`, blue, first.ProcessID, red, first.ChangeID)
	if got := s.task("builder", check, true); got.ChangeID != first.ChangeID || string(got.Result) != `"isolated"` {
		t.Fatal(got)
	}
	verify := strings.Replace(check, `"review","project"`, `"checked","verify_changes":true,"project"`, 1)
	got := s.task("builder", verify, true)
	if len(got.Candidate) != 40 || got.Checks != "passed" || got.ChangeID != first.ChangeID {
		t.Fatal(got)
	}
	bundle := filepath.Join(filepath.Dir(path), "workspaces", got.Candidate+".bundle")
	git("bundle", "verify", bundle)
	git("fetch", bundle, "refs/heads/candidate")
	git("cat-file", "-e", got.Candidate+":untracked")
	git("diff", "--exit-code", "HEAD")
	bad := strings.Replace(capture, `"build"`, `"invalid","verify_changes":true`, 1)
	if result := s.task("builder", bad, false); result.ProcessID != "" || result.Candidate != "" {
		t.Fatal(result)
	}
	if got := s.task("builder", strings.ReplaceAll(strings.Replace(check, `"review","project"`, `"skipped","project"`, 1), "git diff --cached", "skip"), false); got.Error != "review_incomplete" {
		t.Fatal(got)
	}
	for i, bad := range []string{
		strings.Replace(check, red, blue, 1), strings.Replace(check, blue, red, 1),
		strings.Replace(check, first.ChangeID, red, 1), strings.Replace(check, `"app"`, `"other"`, 1),
	} {
		got := s.task("builder", strings.Replace(bad, `"review","project"`, fmt.Sprintf(`"bad-%d","project"`, i), 1), false)
		if got.Error != "handoff_unavailable" || got.ProcessID != "" {
			t.Fatal(got)
		}
	}
	wrong := strings.Replace(capture, `"build"`, `"mismatch","previous_change":"`+red+`"`, 1)
	if result := s.task("builder", wrong, false); result.Error != "handoff_unavailable" {
		t.Fatal(result)
	}
	later := strings.Replace(capture, `"build"`, `"later","previous_change":"`+first.ChangeID+`"`, 1)
	s.task("builder", strings.Replace(later, "handoff fixture", "skip handoff fixture", 1), true)
	if got := s.task("builder", strings.Replace(check, `"review","project"`, `"stale","project"`, 1), false); got.Error != "handoff_unavailable" {
		t.Fatal(got)
	}
	if files, err := filepath.Glob(filepath.Join(filepath.Dir(path), "workspaces", "*-review-*")); err != nil || len(files) > 0 {
		t.Fatal("review files retained", files, err)
	}
	if strings.Contains(s.run("list"), "private-shell-result") {
		t.Fatal("source in registry")
	}
}
