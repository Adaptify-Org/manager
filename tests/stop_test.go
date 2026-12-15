package tests

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"manager/internal/testenv"
)

// A run stopped during a long command in its development copy leaves
// nothing running and frees the workspace for the next turn. A second call
// that waits its turn meanwhile ends with the stop, and its command never
// runs. With either engine a stop or a timeout sends SIGTERM to the
// engine's whole group, Manager's tool server included, and the run's end
// ends what is left of it, a child the engine started too. The server ends
// the command's own group, then exits. A server killed before it can end
// its command leaves the group listed, and the run's end kills it, the
// command's child too, though the command ignores SIGTERM. Neither engine's
// login folder, HOME or host file is readable there, and the folder where
// the server lists command groups cannot be written. Each run's record
// ends with its end entry, however it ended.
// Verifies: F1.21, S1.9.2, F1.19, F1.25, S1.13.1.
func TestStopDevelopment(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("macOS development sandbox")
	}
	testenv.NeedSandbox(t)
	testenv.NeedUserName(t)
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
	for _, args := range [][]string{{"init", "-b", "feature/example"}, {"-c", "user.name=Tester", "-c", "user.email=t@localhost", "commit", "--allow-empty", "-m", "example"}} {
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = root
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + root, "GIT_CONFIG_NOSYSTEM=1"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	provider := filepath.Join(root, "fixture")
	if out, err := exec.Command("go", "build", "-o", provider, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	listener, err := net.Listen("unix", s.exe+".sock")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	s.dir = filepath.Join(root, "team")
	if err := os.CopyFS(s.dir, os.DirFS("../examples/shell")); err != nil {
		t.Fatal(err)
	}
	team, err := os.ReadFile(filepath.Join(s.dir, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.dir, "compose.yaml"), string(team)+"    instances: true\n")
	s.run("compose", "apply")
	path := s.run("connection", "path")
	agentLogin := realDir(t)
	host := fmt.Sprintf(`version: 3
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
      app: {root: %q, branch: feature/example}
`, provider, agentLogin, s.exe+".sock", strings.Repeat("a", 64), root)
	write(t, path, host)
	pid := func(file string) int {
		data, err := os.ReadFile(file)
		n, _ := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil {
			return 0
		}
		return n
	}
	serverFile := filepath.Join(agentLogin, "server")
	commandFiles := filepath.Join(filepath.Dir(path), "workspaces", "*.dev", "home", "command")
	childFiles := filepath.Join(filepath.Dir(path), "workspaces", "*.dev", "home", "child")
	afterFiles := filepath.Join(filepath.Dir(path), "workspaces", "*.dev", "home", "after")
	// The same workspace each time: a lock left behind would refuse the next.
	body := `{"version":1,"request_id":%q,"project":"app","workspace_id":"` + strings.Repeat("b", 64) + `","input":{"prompt":"stop long command"}}`
	stop := func(how string) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		run := s.command(ctx, "run", "builder", "--json")
		run.Stdin = strings.NewReader(fmt.Sprintf(body, how))
		if err := run.Start(); err != nil {
			t.Fatal(err)
		}
		engineFile := filepath.Join(filepath.Dir(serverFile), "engine-child")
		timeout := strings.HasSuffix(how, "timeout")
		var server, command, child, engine int
		for server <= 0 || command <= 0 || child <= 0 || engine <= 0 {
			if ctx.Err() != nil {
				t.Fatal(how, "the long command did not start")
			}
			time.Sleep(20 * time.Millisecond)
			server, engine = pid(serverFile), pid(engineFile)
			if files, _ := filepath.Glob(commandFiles); len(files) == 1 {
				command = pid(files[0])
			}
			if files, _ := filepath.Glob(childFiles); len(files) == 1 {
				child = pid(files[0])
			}
		}
		t.Cleanup(func() {
			if t.Failed() {
				_ = syscall.Kill(-command, syscall.SIGKILL)
				_ = syscall.Kill(engine, syscall.SIGKILL)
			}
		})
		// The probe, the long command and the call waiting its turn. A
		// timeout comes on its own, so that run does not wait here.
		for p := s.registry().Live("builder"); !timeout && (p == nil || p.Usage == nil || p.Usage.Tools["manager.shell"] < 3); p = s.registry().Live("builder") {
			if ctx.Err() != nil {
				t.Fatal(how, "the second call never reached Manager")
			}
			time.Sleep(20 * time.Millisecond)
		}
		switch how {
		case "signal":
			if err := syscall.Kill(server, syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
		case "kill":
			if err := syscall.Kill(server, syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
		case "timeout", "agent-timeout":
		default:
			contains(t, s.run("stop", s.registry().Live("builder").ID, "--request-id", how, "--json"), "stopped")
		}
		_ = run.Wait()
		for _, p := range []int{command, child, server, engine} {
			for syscall.Kill(p, 0) == nil {
				if ctx.Err() != nil {
					t.Fatal(how, "left process", p, "running")
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		if after, _ := filepath.Glob(afterFiles); len(after) != 0 {
			t.Fatal(how, "a waiting command ran after the stop")
		}
		files, _ := filepath.Glob(commandFiles)
		children, _ := filepath.Glob(childFiles)
		for _, file := range append(append(files, children...), serverFile, engineFile) {
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
		}
	}
	stop("stop")
	stop("signal")
	stop("again")
	stop("kill")
	agentfile := func(model, timeout string) {
		write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: "+model+"\ntimeout_seconds: "+timeout+"\npermissions: [mcp.call]\nmcp: {manager: [shell]}\n")
		s.run("compose", "apply")
	}
	agentfile("openai/gpt-5", "5")
	stop("agent-timeout")
	// The same Actor on a claude account, stopped, then timed out.
	claude := func(timeout string) { agentfile("anthropic/claude-sonnet-4-5", timeout) }
	login := realDir(t)
	serverFile = filepath.Join(login, "server")
	claude("90")
	write(t, path, strings.NewReplacer("driver: docker-agent", "driver: claude", fmt.Sprintf("config_dir: %q", agentLogin), fmt.Sprintf("config_dir: %q", login),
		"provider: openai", "provider: anthropic").Replace(host))
	stop("claude-stop")
	claude("5")
	stop("timeout")
	stop("claude-again")
	for _, p := range s.registry().Processes {
		if p.RequestID == "claude-stop" && p.Status != "stopped" || strings.HasSuffix(p.RequestID, "timeout") && p.Failure != "timeout" {
			t.Fatal(p.RequestID, p.Status, p.Failure)
		}
		got := readRecord(t, recordOf(t, filepath.Dir(path), p.ID))
		if len(got) < 4 || got[len(got)-1] != endEntry(p.Status, p.Failure, p.Cause) || slices.ContainsFunc(got, func(e recordEntry) bool { return e.kind == "answer" }) {
			t.Fatalf("%s %q", p.RequestID, got)
		}
	}
}
