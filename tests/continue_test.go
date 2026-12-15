package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"manager/runtime"
)

// continueDocker keeps one container's /work in a host directory and runs
// its commands there with HOME set to it, as Docker would inside the
// container.
const continueDocker = `W=%q
shift 4
case "$*" in
image*) for last; do :; done; echo "$last ok linux";;
"run "*) rm -rf "$W"; mkdir -p "$W"; echo ready; read -r done || exit 0;;
*"test -x /bin/tar") ;;
*"/bin/tar -xf -") tar -xf - -C "$W";;
*"/bin/tar -cf - .") cd "$W"; COPYFILE_DISABLE=1 tar -cf - .;;
*"/bin/sh -s 2>&1") cd "$W"; HOME="$W"; export HOME; printf .; exec /bin/sh -s 2>&1;;
*) exit 9;;
esac
`

// An Actor with a saved workspace ends a run on its notes and the same task
// goes on in a fresh run, through Docker Agent or a fresh Claude CLI
// process: one Process, one reply, usage summed. Only the
// last reply counts, the stream keeps its shape, and a chain past 8 runs
// still ends at a daily limit, the deadline or a stop.
// Verifies: F1.24.
func TestActorContinues(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "provider")
	if out, err := exec.Command("go", "build", "-o", exe, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	sockets, err := os.MkdirTemp("/tmp", "mgr-continue-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockets)
	listener, err := net.Listen("unix", filepath.Join(sockets, "docker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	shell := fmt.Sprintf(`{persist: true, executable: %q, socket: %q, image: "sha256:%s"}`,
		script(t, dir, "docker", fmt.Sprintf(continueDocker, filepath.Join(dir, "work"))), filepath.Join(sockets, "docker.sock"), strings.Repeat("a", 64))
	compose := `version: 1
identities: {app: {}}
roles: {builder: {brief: Registered instructions., permissions: [mcp.call]}}
assignments: {app: [builder]}
networks: {local: {services: [manager]}}
actors:
  builder: {identity: app, role: builder, connection: approved, agentfile: Agentfile, networks: [local]}
`
	process := func(s sandbox, request string) (found []runtime.Process) {
		for _, p := range s.registry().Processes {
			if p.RequestID == request {
				found = append(found, p)
			}
		}
		return found
	}
	// chain runs a task that continues once through the given engine.
	chain := func(t *testing.T, account, model string) sandbox {
		s := newSandbox(t)
		write(t, filepath.Join(s.dir, "compose.yaml"), compose)
		write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: "+model+"\npermissions: [mcp.call]\nmcp: {manager: [shell]}\n")
		s.run("compose", "apply")
		write(t, s.run("connection", "path"), fmt.Sprintf(`version: 2
accounts:
  main: {driver: %s, executable: %q, config_dir: %q}
connections:
  approved: {actor: builder, identity: app, role: builder, providers: [{name: codex, account: main, model: %s}], networks: [local], mcp: {manager: [shell]}, shell: %s}
`, account, exe, realDir(t), model, shell))
		res := s.task("builder", `{"version":1,"request_id":"chain","input":{"prompt":"continue fixture"}}`, true)
		runs := process(s, "chain")
		if string(res.Result) != `"final reply"` || len(runs) != 1 || runs[0].Status != "succeeded" {
			t.Fatal(res, runs)
		}
		if u := runs[0].Usage; u.ModelRuns != 2 || u.ModelCalls != 2 || u.Tokens.Input != 22 || u.Tokens.Output != 8 || u.Tools["manager.continue"] != 2 || u.Partial {
			t.Fatal(u)
		}
		contains(t, s.run("trace", "chain"), "model_runs=2")
		// A session turn streams no new event type and ends on one result. Text
		// before continue stays a preview; the dropped reply is never streamed.
		events := strings.Split(s.input(`{"version":1,"request_id":"talk","input":{"prompt":"continue fixture"}}`, "session", "builder", "--json"), "\n")
		var preview strings.Builder
		for i, line := range events[1:] {
			var e struct{ Type, Result, Text string }
			if json.Unmarshal([]byte(line), &e) != nil || !strings.Contains(" started tool delta message result ", " "+e.Type+" ") ||
				(e.Type == "result") != (i == len(events)-2) || e.Type == "result" && e.Result != "final reply" {
				t.Fatal(events)
			}
			if e.Type == "delta" {
				preview.WriteString(e.Text)
			}
		}
		if preview.String() != "Saving notes. Saving notes. final reply" {
			t.Fatal("preview", events)
		}
		filepath.WalkDir(s.home, func(path string, d os.DirEntry, err error) error {
			if data, _ := os.ReadFile(path); err == nil && d.Type().IsRegular() && strings.Contains(string(data), "discarded-reply") {
				t.Error("an earlier run's reply was stored", path)
			}
			return err
		})
		return s
	}
	// A claude account runs each run as a fresh Claude CLI process. With a
	// schema the last run's structured output is the answer, never the
	// object of the run that continued.
	t.Run("claude", func(t *testing.T) {
		s := chain(t, "claude", "anthropic/claude-sonnet-4-5")
		res := s.task("builder", `{"version":1,"request_id":"shaped","input":{"prompt":"continue fixture","schema":{"type":"object","properties":{"reply":{"type":"string"}},"required":["reply"]}}}`, true)
		if u := process(s, "shaped")[0].Usage; string(res.Result) != `{"reply":"final reply"}` || u.ModelRuns != 2 || u.Tools["manager.continue"] != 2 || len(u.Tools) != 2 {
			t.Fatal(res, u)
		}
	})
	s := chain(t, "docker-agent", "openai/gpt-5")
	// An Agent kept online runs each run as a fresh engine session.
	t.Run("online", func(t *testing.T) {
		s := newSandbox(t)
		path := s.register("chat", "docker-agent")
		test, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [shell]}\n")
		engine := script(t, dir, "online", fmt.Sprintf("if test \"$*\" = version; then exit 0; fi\nexec %q -test.run=^TestResidentEndpoint$ -- \"$@\"", test))
		write(t, path, fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, providers: [{name: codex, account: main, model: openai/gpt-5}], networks: [team], mcp: {manager: [shell]}, shell: %s}
`, engine, t.TempDir(), shell))
		write(t, filepath.Join(s.dir, "compose.yaml"), lifetimeTeam(""))
		s.run("compose", "apply")
		s.run("up")
		res := s.task("chat", `{"version":1,"request_id":"online","input":{"prompt":"continue fixture"}}`, true)
		worker, runs := s.registry().Live("chat"), 0
		for _, p := range s.registry().Processes {
			if p.ID == res.ProcessID {
				runs = p.Usage.ModelRuns
			}
		}
		if string(res.Result) != `"final reply"` || worker == nil || !worker.Resident() || runs != 2 {
			t.Fatal(res, runs)
		}
	})
	// A daily limit reached between runs ends a chain past 8 runs, which
	// fails and keeps its usage. Each run spends 15 tokens.
	var used int64
	for _, p := range s.registry().Processes {
		used += p.Usage.Tokens.Input + p.Usage.Tokens.Output
	}
	write(t, filepath.Join(s.dir, "compose.yaml"), fmt.Sprintf("limits: {tokens: %d}\n", used+150)+compose)
	s.run("compose", "apply")
	res := s.task("builder", `{"version":1,"request_id":"over","input":{"prompt":"continue fixture forever"}}`, false)
	if over := process(s, "over"); res.Error != "token_limit" || len(over) != 1 || over[0].Usage.ModelRuns != 10 || over[0].Usage.Tokens.Input != 110 {
		t.Fatal("limit between runs", res, over)
	}
	// A stop in a chain past 8 runs ends the whole task, and its tool
	// server lets go of the workspace.
	write(t, filepath.Join(s.dir, "compose.yaml"), fmt.Sprintf("limits: {tokens: %d}\n", used+1000)+compose)
	s.run("compose", "apply")
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	run := s.command(ctx, "run", "builder", "--json")
	run.Stdin = strings.NewReader(`{"version":1,"request_id":"halt","input":{"prompt":"continue fixture forever, held in run 10"}}`)
	var out strings.Builder
	run.Stdout = &out
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	for p := s.registry().Live("builder"); p == nil || p.Usage == nil || p.Usage.ModelRuns != 10; p = s.registry().Live("builder") {
		if ctx.Err() != nil {
			t.Fatal("no tenth run", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	contains(t, s.run("stop", s.registry().Live("builder").ID, "--request-id", "halt", "--json"), "stopped")
	_ = run.Wait()
	if halt := process(s, "halt"); len(halt) != 1 || halt[0].Status != "stopped" || halt[0].Failure != "interrupted" || halt[0].Usage.ModelRuns != 10 {
		t.Fatal("stop in a chain", halt)
	}
	locks, _ := filepath.Glob(filepath.Join(filepath.Dir(s.run("connection", "path")), "workspaces", "*.lock"))
	for _, path := range locks {
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		for err == nil && syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			if ctx.Err() != nil {
				t.Fatal("the workspace stayed held", path)
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	if len(locks) != 1 {
		t.Fatal("workspace locks", locks)
	}
	// The deadline ends a chain past 8 runs.
	write(t, filepath.Join(s.dir, "compose.yaml"), fmt.Sprintf("limits: {tokens: %d, duration: 10s}\n", used+1000)+compose)
	s.run("compose", "apply")
	res = s.task("builder", `{"version":1,"request_id":"late","input":{"prompt":"continue fixture forever, held in run 10"}}`, false)
	if late := process(s, "late"); res.Error != "timeout" || len(late) != 1 || late[0].Usage.ModelRuns != 10 {
		t.Fatal("deadline in a chain", res, late)
	}
}

// An Actor in a development copy ends a run on its notes in $HOME/MEMORY.md,
// outside the repository, and the same task goes on in a fresh run of the
// same Process that starts on them, through the real sandbox, the Docker
// Agent and Claude CLI paths alike, with no container or snapshot. Empty
// notes refuse continue. A task that captures its changes captures once,
// after the last run, so the change holds every run's work.
// Verifies: F1.24, F1.23.
func TestDevelopmentContinues(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("macOS development sandbox")
	}
	for _, account := range []string{"docker-agent", "claude"} {
		t.Run(account, func(t *testing.T) { developmentContinues(t, account) })
	}
}

func developmentContinues(t *testing.T, account string) {
	s := newSandbox(t)
	parent, err := filepath.EvalSymlinks(filepath.Dir(s.home))
	if err != nil {
		t.Fatal(err)
	}
	s.home = filepath.Join(parent, "state")
	root, dir := realDir(t), realDir(t)
	for _, args := range [][]string{{"init", "-b", "feature/example"}, {"-c", "user.name=Tester", "-c", "user.email=t@localhost", "commit", "--allow-empty", "-m", "example"}} {
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = root
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + root, "GIT_CONFIG_NOSYSTEM=1"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	exe := filepath.Join(dir, "provider")
	if out, err := exec.Command("go", "build", "-o", exe, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	listener, err := net.Listen("unix", s.exe+".sock")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	model := "openai/gpt-5"
	if account == "claude" {
		model = "anthropic/claude-sonnet-4-5"
	}
	write(t, filepath.Join(s.dir, "compose.yaml"), `version: 1
identities: {app: {}}
roles: {builder: {brief: Registered instructions., permissions: [mcp.call]}}
assignments: {app: [builder]}
networks: {local: {services: [manager]}}
actors:
  builder: {identity: app, role: builder, connection: approved, agentfile: Agentfile, networks: [local], runner_instances: true}
`)
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: "+model+"\npermissions: [mcp.call]\nmcp: {manager: [shell]}\n")
	s.run("compose", "apply")
	path := s.run("connection", "path")
	// Any Docker call fails, so a save that started a container would refuse continue.
	write(t, path, fmt.Sprintf(`version: 2
accounts:
  main: {driver: %s, executable: %q, config_dir: %q}
connections:
  approved: {actor: builder, identity: app, role: builder, providers: [{name: codex, account: main, model: %s}], networks: [local], mcp: {manager: [shell]}, shell: {persist: true, executable: /usr/bin/false, socket: %q, image: "sha256:%s"}, development: {app: {root: %q, branch: feature/example}}}
`, account, exe, dir, model, s.exe+".sock", strings.Repeat("a", 64), root))
	request := `{"version":1,"request_id":%q,"project":"app","workspace_id":"` + strings.Repeat("b", 64) + `","capture_changes":true%s,"input":{"prompt":%q}}`
	res := s.task("builder", fmt.Sprintf(request, "chain", "", "continue fixture"), true)
	var chain []runtime.Process
	for _, p := range s.registry().Processes {
		if p.RequestID == "chain" {
			chain = append(chain, p)
		}
	}
	if string(res.Result) != `"final reply"` || len(chain) != 1 || chain[0].Usage.ModelRuns != 2 || chain[0].Usage.Tools["manager.continue"] != 2 || len(res.ChangeID) != 64 {
		t.Fatal(res, chain)
	}
	workspaces := filepath.Join(filepath.Dir(path), "workspaces")
	notes, _ := filepath.Glob(filepath.Join(workspaces, "*.dev", "home", "MEMORY.md"))
	inRepo, _ := filepath.Glob(filepath.Join(workspaces, "*.dev", "repo", "MEMORY.md"))
	snapshots, _ := filepath.Glob(filepath.Join(workspaces, "*.snapshot"))
	if len(notes) != 1 || len(inRepo) != 0 || len(snapshots) != 0 {
		t.Fatal("notes outside $HOME or a snapshot", notes, inRepo, snapshots)
	}
	if data, err := os.ReadFile(notes[0]); err != nil || string(data) != "private-notes-5150" {
		t.Fatal("notes", string(data), err)
	}
	// The copy still holds the captured change, so it was taken after the
	// fresh run's work.
	if next := s.task("builder", fmt.Sprintf(request, "next", `,"previous_change":"`+res.ChangeID+`"`, "skip handoff fixture"), true); next.Status != "succeeded" {
		t.Fatal("the change missed a run's work", next)
	}
}

// residentContinue stands in for an online Docker Agent: its first run ends
// on its notes through the session's own Manager tools, its next replies.
func residentContinue(ctx context.Context, teams, team, wd, content string) string {
	var doc struct {
		Agents map[string]struct {
			Toolsets []struct {
				Command string
				Args    []string
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(teams, team+".yaml"))
	if err != nil || json.Unmarshal(data, &doc) != nil || team != "codex-tools-continue" || !strings.Contains(string(data), `"session_compaction":false`) {
		return "wrong team"
	} else if strings.Contains(content, "This is run 2 of the same task") && strings.Contains(content, "private-notes-5150") {
		return "final reply"
	}
	set := doc.Agents["root"].Toolsets[0]
	cmd := exec.Command(set.Command, set.Args...)
	cmd.Dir = wd
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "engine", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		return "no connection"
	}
	defer cs.Close()
	cs.CallTool(ctx, &mcp.CallToolParams{Name: "shell", Arguments: map[string]string{"command": "printf private-notes-5150 >$HOME/MEMORY.md"}})
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "continue", Arguments: map[string]string{}})
	if err != nil || res.IsError || !strings.HasPrefix(res.Content[0].(*mcp.TextContent).Text, "Kept your workspace and notes.") {
		return "not continued"
	}
	return "discarded-reply-8812"
}
