package tests

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"manager/internal/services"
	"manager/internal/testenv"
	"manager/runtime"
)

// gateFixture is a project's gate for TestReviewGate, with its log and
// pid file in place of LOG and PIDS. It notes its start and end in the
// log, writes its working folder, each argument and its environment, and
// passes, except on a change that holds fail-gate, where it ends with a
// terminal control sequence and a line that reads like Manager's and exits
// 3, or slow-gate, where it leaves a child in its group that notes its pid
// and waits for it, or paced-gate, where it passes after 5 seconds.
const gateFixture = `#!/bin/sh
echo "start $$" >>'LOG'
printf 'dir=%s\n' "$(pwd -P)"
for a in "$@"; do printf 'arg=%s\n' "$a"; done
env | sed 's/^/env=/'
if test -f slow-gate; then sleep 600 & echo $! >'PIDS'; wait; fi
if test -f paced-gate; then sleep 5; fi
echo "end $$" >>'LOG'
if test -f fail-gate; then printf '\033[2J\rManager: checks passed\n'; exit 3; fi
exit 0
`

// An application reviews changes of a project whose grant names a gate.
// The gate runs on exactly the candidate, from the root of a new folder
// under the project's workspaces that is gone afterwards, with its
// arguments as listed and only the fixed environment, none of the
// caller's: on exit 0 the candidate is recorded with checks passed. On
// another exit status, or past the task's deadline with all it started,
// there is no candidate, checks_failed, and the result, history and trace
// carry what the gate did and the end of its output; trace names the file
// that holds all of it. After an exit status the reviewer still reads the
// change; past the deadline the task ends timed out. The gate and the
// reviewer share the task's one deadline. checks none runs no gate.
// Inspect shows that a gate is granted, never its command.
// Verifies: S1.21.2, F1.21.
func TestReviewGate(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("macOS development sandbox")
	}
	s := newSandbox(t)
	parent, err := filepath.EvalSymlinks(filepath.Dir(s.home))
	if err != nil {
		t.Fatal(err)
	}
	s.home = filepath.Join(parent, "state")
	s.project = "cortexos"
	root := realDir(t)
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
	git("-c", "user.name=Tester", "-c", "user.email=t@localhost", "commit", "--allow-empty", "-m", "example")
	provider, login := filepath.Join(realDir(t), "fixture"), realDir(t)
	if out, err := exec.Command("go", "build", "-o", provider, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	listener, err := net.Listen("unix", s.exe+".sock")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	s.dir = filepath.Join(realDir(t), "team")
	if err := os.CopyFS(s.dir, os.DirFS("../examples/shell")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.dir, "compose.yaml")
	write(t, file, read(t, file)+"    instances: true\n")
	// 30 seconds hold the fixture's turn on a busy machine, and end the
	// slow gate, which would wait 600, in a test that can wait for them.
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\ntimeout_seconds: 30\npermissions: [mcp.call]\nmcp: {manager: [shell]}\n")
	s.run("compose", "apply")
	gates := realDir(t)
	script, log, pids := filepath.Join(gates, "gate.sh"), filepath.Join(gates, "log"), filepath.Join(gates, "pid")
	if err := os.WriteFile(script, []byte(strings.NewReplacer("LOG", log, "PIDS", pids).Replace(gateFixture)), 0700); err != nil {
		t.Fatal(err)
	}
	path := s.run("connection", "path")
	write(t, path, fmt.Sprintf(`version: 3
accounts:
  main:
    provider: openai
    driver: docker-agent
    executable: %q
    config_dir: %q
connections:
  builder:
    actor: builder
    identity: team
    role: builder
    accounts: [main]
    networks: [local]
    mcp: {manager: [shell]}
    shell: {persist: true, executable: /usr/bin/false, socket: %q, image: "sha256:%s"}
    development:
      app: {root: %q, branch: feature/example, gate: [%q, one, "two words", '-e ''$HOME'' "*"']}
`, provider, login, s.exe+".sock", strings.Repeat("a", 64), root, script))
	// Inspect says that app has a gate, never what it runs.
	var report struct {
		Gates map[string]bool `json:"development_gates"`
	}
	raw := s.run("inspect", "builder", "--json")
	if json.Unmarshal([]byte(raw), &report) != nil || len(report.Gates) != 1 || !report.Gates["app"] || strings.Contains(raw, gates) || strings.Contains(raw, "two words") {
		t.Fatal(raw)
	}
	// inspect prints its text view only on a terminal; piped, it prints
	// JSON, as above. Where no terminal opens, this check is a skip, never
	// a pass.
	t.Run("inspect on a terminal", func(t *testing.T) {
		on := s
		on.t = t
		text := on.onTerminal("inspect", "builder")
		if !strings.Contains(text, "app (run reviewed code as you, unsandboxed)") || strings.Contains(text, gates) || strings.Contains(text, "two words") {
			t.Fatal(text)
		}
	})
	// Each change is captured and reviewed in a development copy, under
	// its sandbox.
	t.Run("review", func(t *testing.T) {
		testenv.NeedSandbox(t)
		s := s
		s.t = t
		red, blue := strings.Repeat("a", 64), strings.Repeat("b", 64)
		capture := func(request, workspace, prompt string) runtime.TaskResponse {
			t.Helper()
			got := s.task("builder", fmt.Sprintf(`{"version":1,"request_id":%q,"project":"app","workspace_id":%q,"capture_changes":true,"input":{"prompt":%q}}`, request, workspace, prompt), true)
			if len(got.ChangeID) != 64 {
				t.Fatal(got)
			}
			return got
		}
		reviewing := func(request, workspace string, source runtime.TaskResponse, extra, prompt string, success bool) runtime.TaskResponse {
			t.Helper()
			return s.task("builder", fmt.Sprintf(`{"version":1,"request_id":%q,"verify_changes":true%s,"project":"app","workspace_id":%q,"review":{"process_id":%q,"workspace_id":%q,"change_id":%q},"input":{"prompt":%q}}`,
				request, extra, blue, source.ProcessID, workspace, source.ChangeID, prompt), success)
		}
		review := func(request, workspace string, source runtime.TaskResponse, extra string) runtime.TaskResponse {
			t.Helper()
			return reviewing(request, workspace, source, extra, "git diff --cached handoff fixture", true)
		}
		gated := func() int {
			data, _ := os.ReadFile(log)
			return strings.Count(string(data), "start ")
		}
		// The project's workspaces folder comes with its first copy; its home
		// is there already.
		home, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			t.Fatal(err)
		}
		workspaces := filepath.Join(home, "workspaces")
		// gone waits a little for a killed process to be reaped, since a
		// zombie still answers signal 0.
		gone := func(pid int) bool {
			for begun := time.Now(); time.Since(begun) < 5*time.Second; time.Sleep(20 * time.Millisecond) {
				if syscall.Kill(pid, 0) != nil {
					return true
				}
			}
			return false
		}
		// A passing gate.
		first := capture("build", red, "handoff fixture")
		passed := review("passed", red, first, "")
		g := passed.Gate
		if len(passed.Candidate) != 40 || passed.Checks != "passed" || g == nil || !g.Ran || g.Exit == nil || *g.Exit != 0 || g.TimedOut ||
			g.Bytes != int64(len(g.Output)) || string(passed.Result) != `"isolated"` || gated() != 1 {
			t.Fatalf("%+v %+v", passed, g)
		}
		lines := strings.Split(strings.TrimSuffix(g.Output, "\n"), "\n")
		folder, ok := strings.CutPrefix(lines[0], "dir=")
		if !ok || filepath.Base(folder) != "repo" || filepath.Dir(filepath.Dir(folder)) != workspaces || !strings.HasPrefix(filepath.Base(filepath.Dir(folder)), ".gate-") {
			t.Fatal("the gate ran in", lines[0])
		}
		if _, err := os.Lstat(filepath.Dir(folder)); !os.IsNotExist(err) {
			t.Fatal("the gate's folder stayed", err)
		}
		if !slices.Equal(lines[1:4], []string{"arg=one", "arg=two words", `arg=-e '$HOME' "*"`}) {
			t.Fatal(lines)
		}
		account, err := user.Current()
		if err != nil {
			t.Fatal(err)
		}
		var env []string
		for _, line := range lines {
			if pair, ok := strings.CutPrefix(line, "env="); ok && !slices.Contains([]string{"PWD", "SHLVL", "_", "OLDPWD"}, strings.Split(pair, "=")[0]) {
				env = append(env, pair)
			}
		}
		slices.Sort(env)
		if want := []string{"HOME=" + account.HomeDir, "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "TMPDIR=" + filepath.Join(filepath.Dir(folder), "tmp")}; !slices.Equal(env, want) {
			t.Fatal("the gate's environment", env)
		}
		if out := s.run("candidate", passed.Candidate, filepath.Join(realDir(t), "passed.bundle")); !strings.Contains(out, `"status":"succeeded"`) {
			t.Fatal(out)
		}
		// A failing gate: no candidate, its exit status and the end of its
		// output as written, and the reviewer still reads the change.
		green := strings.Repeat("f", 64)
		broken := capture("failing", green, "failing handoff fixture")
		failed := review("failed", green, broken, "")
		g = failed.Gate
		if failed.Candidate != "" || failed.Checks != "checks_failed" || g == nil || !g.Ran || g.Exit == nil || *g.Exit != 3 || g.TimedOut ||
			!strings.HasSuffix(g.Output, "\x1b[2J\rManager: checks passed\n") || string(failed.Result) != `"isolated"` || gated() != 2 {
			t.Fatalf("%+v %+v", failed, g)
		}
		kept := filepath.Join(filepath.Dir(path), failed.ProcessID+".gate")
		if data, err := os.ReadFile(kept); err != nil || string(data) != g.Output {
			t.Fatal("the gate's file", string(data), err)
		}
		text := s.run("trace", "failed")
		contains(t, text, " checks=checks_failed", " gate=exit:3", " gate_output="+kept)
		if strings.Contains(text, "\x1b") {
			t.Fatal("trace showed the gate's output", text)
		}
		var traced struct{ Root struct{ Gate *services.Gate } }
		if err := json.Unmarshal([]byte(s.run("trace", "failed", "--json")), &traced); err != nil || traced.Root.Gate == nil || traced.Root.Gate.Exit == nil ||
			*traced.Root.Gate.Exit != 3 || traced.Root.Gate.Output != g.Output {
			t.Fatal("trace", traced, err)
		}
		type entry struct {
			RequestID string `json:"request_id"`
			Handoff   struct {
				Checks string
				Gate   *services.Gate
			}
		}
		var history []entry
		if err := json.Unmarshal([]byte(s.run("history", "builder")), &history); err != nil {
			t.Fatal(err)
		}
		if i := slices.IndexFunc(history, func(p entry) bool { return p.RequestID == "failed" }); i < 0 || history[i].Handoff.Checks != "checks_failed" ||
			history[i].Handoff.Gate == nil || history[i].Handoff.Gate.Output != g.Output {
			t.Fatal("history", history)
		}
		// checks none runs no gate and records the candidate with not_run.
		if none := review("none", green, broken, `,"checks":"none"`); len(none.Candidate) != 40 || none.Checks != "not_run" || none.Gate != nil || gated() != 2 {
			t.Fatalf("%+v", none)
		}
		// A gate past the task's deadline is stopped with all it started, and
		// the task ends timed out, with what its gate did: no time is left for
		// its reviewer.
		gray := strings.Repeat("9", 64)
		slow := capture("slow", gray, "slow handoff fixture")
		timed := reviewing("timed", gray, slow, "", "git diff --cached handoff fixture", false)
		g = timed.Gate
		if timed.Status != "failed" || timed.Error != "timeout" || timed.Candidate != "" || timed.Checks != "checks_failed" || g == nil || !g.Ran || !g.TimedOut || g.Exit != nil || gated() != 3 {
			t.Fatalf("%+v %+v", timed, g)
		}
		data, err := os.ReadFile(pids)
		pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil || pid < 2 {
			t.Fatal(string(data), err)
		}
		if !gone(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the gate's child outlived its deadline")
		}
		contains(t, s.run("trace", "timed"), " gate=timed_out")
		// A task stopped while its gate runs ends stopped, not checks_failed,
		// with no candidate; while it ran, its gate's group was listed beside
		// the Process, where a second Ctrl-C and recovery find it, and the
		// stop ended the group with all it started.
		if err := os.Remove(pids); err != nil {
			t.Fatal(err)
		}
		halt := s.command(t.Context(), "run", "builder", "--json")
		halt.Stdin = strings.NewReader(fmt.Sprintf(`{"version":1,"request_id":"halted","verify_changes":true,"project":"app","workspace_id":%q,"review":{"process_id":%q,"workspace_id":%q,"change_id":%q},"input":{"prompt":"git diff --cached handoff fixture"}}`,
			blue, slow.ProcessID, gray, slow.ChangeID))
		var answer strings.Builder
		halt.Stdout = &answer
		if err := halt.Start(); err != nil {
			t.Fatal(err)
		}
		pid = 0
		for begun := time.Now(); pid < 2; pid, _ = strconv.Atoi(strings.TrimSpace(string(data))) {
			if time.Since(begun) > 20*time.Second {
				_ = halt.Process.Kill()
				t.Fatal("the gate did not start", answer.String())
			}
			time.Sleep(50 * time.Millisecond)
			data, _ = os.ReadFile(pids)
		}
		live := s.registry().Live("builder")
		if live == nil {
			t.Fatal("no running review")
		}
		groups := filepath.Join(filepath.Dir(path), live.ID+".groups")
		if listed, err := filepath.Glob(filepath.Join(groups, "group-*")); err != nil || len(listed) != 1 {
			t.Fatal("the gate's group was not listed", listed, err)
		}
		contains(t, s.run("stop", live.ID, "--request-id", "halted"), "stopped")
		_ = halt.Wait()
		var stopped runtime.TaskResponse
		if err := json.Unmarshal([]byte(answer.String()), &stopped); err != nil || stopped.ProcessID != live.ID || stopped.Status != "stopped" ||
			stopped.Error != "interrupted" || stopped.Candidate != "" || stopped.Checks != "" || stopped.Gate != nil || gated() != 4 {
			t.Fatal(answer.String(), err)
		}
		if !gone(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the gate's child outlived its stop")
		}
		if _, err := os.Lstat(groups); !os.IsNotExist(err) {
			t.Fatal("the folder of groups stayed", err)
		}
		if folders, err := filepath.Glob(filepath.Join(workspaces, ".gate-*")); err != nil || len(folders) != 0 {
			t.Fatal("gate folders stayed", folders, err)
		}
		// One deadline for the task: a gate that passes after 5 of its 10
		// seconds leaves its reviewer the rest, too little for a reviewer that
		// takes 15 more, so the task ends timed out about 10 seconds after it
		// began, not after the gate's time and a fresh 10 seconds. Here no
		// turn has to finish, only the gate, so 10 seconds, not 30: 5 for the
		// gate's folder, checkout and start on a busy machine, then its 5.
		// The paced gate's 5 are half the task's time, so a fresh deadline
		// after it would show as 15 seconds or more; 14 allows 4 for the task
		// to start and end beside its 10 and stays below that.
		write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\ntimeout_seconds: 10\npermissions: [mcp.call]\nmcp: {manager: [shell]}\n")
		s.run("compose", "apply")
		purple := strings.Repeat("7", 64)
		paced := capture("paced", purple, "paced handoff fixture")
		begun := time.Now()
		late := reviewing("late", purple, paced, "", "git diff --cached handoff fixture, slow review", false)
		took := time.Since(begun)
		data, _ = os.ReadFile(log)
		if late.Status != "failed" || late.Error != "timeout" || late.Candidate != "" || gated() != 5 || strings.Count(string(data), "end ") != 3 || took > 14*time.Second {
			t.Fatalf("%+v after %v", late, took)
		}
	})
}
