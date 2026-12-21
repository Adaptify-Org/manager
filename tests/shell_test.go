package tests

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"manager/agent"
	"manager/internal/testenv"
)

// Verify two model configurations, the actual MCP transport, and per-Process
// disposal with a real local image. No external provider login is needed.
// Verifies: F1.19, F1.20, S1.20.1, S2.6.1, S1.9.2.
func TestShellProvider(t *testing.T) {
	docker, socket, image := os.Getenv("MANAGER_TEST_DOCKER"), os.Getenv("MANAGER_TEST_SOCKET"), os.Getenv("MANAGER_TEST_IMAGE")
	// Without the three, each account's run skips itself, so the run
	// reports each account's case as skipped, not as unrun.
	unset := docker == "" && socket == "" && image == ""
	dir := t.TempDir()
	provider := filepath.Join(dir, "provider")
	if !unset {
		if out, err := exec.Command("go", "build", "-o", provider, "./testdata/permission").CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	// The last runs through the Claude CLI engine of a claude account.
	for _, account := range []string{"docker-agent openai/gpt-5", "docker-agent anthropic/claude-sonnet-4-5", "claude anthropic/claude-sonnet-4-5"} {
		engine, model, _ := strings.Cut(account, " ")
		t.Run(account, func(t *testing.T) {
			if unset {
				t.Skip("set MANAGER_TEST_DOCKER, MANAGER_TEST_SOCKET and MANAGER_TEST_IMAGE")
			}
			s := newSandbox(t)
			s.dir = filepath.Join(dir, engine+"-"+filepath.Base(model))
			if err := os.CopyFS(s.dir, os.DirFS("../examples/shell")); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(s.dir, "Agentfile")
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			write(t, file, strings.Replace(string(data), "model: openai/gpt-5", "model: "+model, 1))
			s.run("compose", "apply")
			binding := fmt.Sprintf(`version: 3
accounts:
  main:
    provider: %s
    driver: %s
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
    shell: {executable: %q, socket: %q, image: %q}
`, providerOf(model), engine, provider, realDir(t), docker, socket, image)
			path := s.run("connection", "path")
			for _, bad := range []string{
				strings.Replace(binding, "[shell]", "[]", 1),
				strings.Split(binding, "    shell:")[0],
				strings.Replace(binding, image, "untrusted:latest", 1),
			} {
				write(t, path, bad)
				if s.command(t.Context(), "connection", "check", "builder").Run() == nil {
					t.Fatal("accepted incomplete shell grant")
				}
			}
			write(t, path, binding)
			contains(t, s.run("inspect", "builder", "--json=false"), "Shell workspace", "temporary")
			for _, id := range []string{"one", "two"} {
				out := s.task("builder", fmt.Sprintf(`{"version":1,"request_id":"%s","input":{"prompt":"run scratch check"}}`, id), true)
				if string(out.Result) != `"isolated"` {
					t.Fatal(out)
				}
			}
			trace := s.run("trace", "two", "--json")
			contains(t, trace, `"manager.shell": 2`, `"results": 2`)
			for _, private := range []string{"private-shell-result", "cat note", socket, image} {
				if strings.Contains(trace+s.run("list"), private) {
					t.Fatal("private shell data leaked into history")
				}
			}
			persistent := strings.ReplaceAll(binding, "shell: {", "shell: {persist: true, ")
			write(t, path, persistent)
			contains(t, s.run("inspect", "builder", "--json"), `"shell_workspace": "persistent"`, `"supports_workspace_id": true`)
			for i, tc := range []struct{ project, action string }{
				{"alpha", "new saved workspace"},
				{"beta", "new saved workspace"},
				{"", "new saved workspace"},
				{"alpha", "resume saved workspace"},
				{"beta", "resume saved workspace"},
			} {
				body := fmt.Sprintf(`{"version":1,"request_id":"saved-%d","project":%q,"input":{"prompt":"run scratch check %s"}}`, i, tc.project, tc.action)
				if got := s.task("builder", body, true); string(got.Result) != `"isolated"` {
					t.Fatal(got)
				}
			}
			// Two instances and the unscoped caller share one Actor and project.
			// Save via run, then resume each from a new interactive session.
			red, blue := strings.Repeat("a", 64), strings.Repeat("b", 64)
			for i, tc := range []struct{ id, instance, action string }{
				{red, "red", "new"}, {blue, "blue", "new"},
				{red, "red", "resume"}, {blue, "blue", "resume"},
			} {
				body := fmt.Sprintf(`{"version":1,"request_id":"instance-%d","project":"alpha","workspace_id":%q,"input":{"prompt":"run scratch check %s saved workspace instance %s"}}`, i, tc.id, tc.action, tc.instance)
				if tc.action == "new" {
					s.task("builder", body, true)
				} else {
					contains(t, s.input(body, "session", "builder", "--json"), `"result":"isolated"`)
				}
			}
			report := s.run("list") + s.run("trace", "instance-2", "--json") + s.run("logs", "builder", "--json") + s.run("inspect", "builder", "--json")
			feed := s.run("events", "--request-id", "instance-2", "--json")
			contains(t, feed, `"event":"tool_calls"`, `"tool":"manager.shell"`, `"count":2`)
			report += feed
			for _, private := range []string{"private-shell-result", "private-handoff", "cat MEMORY.md", socket, image, red, blue, "workspace_scope"} {
				if strings.Contains(report, private) {
					t.Fatal("private workspace data leaked into metadata")
				}
			}
			write(t, path, binding)
			s.task("builder", `{"version":1,"request_id":"temporary","project":"alpha","input":{"prompt":"run scratch check"}}`, true)
			write(t, path, persistent)
			s.task("builder", `{"version":1,"request_id":"restored","project":"alpha","input":{"prompt":"run scratch check resume saved workspace"}}`, true)
		})
	}
}

// workDocker keeps one container's /work in a host directory and runs
// its commands there with HOME set to it, as Docker would inside the
// container.
const workDocker = `W=%q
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

// Two shell calls that a model sends at once both answer in full through
// Manager's tool server, one after the other, in a container and in a
// development copy. Neither ends the run on a busy shell.
// Verifies: F1.19.
func TestParallelShell(t *testing.T) {
	dir := t.TempDir()
	provider := filepath.Join(dir, "provider")
	if out, err := exec.Command("go", "build", "-o", provider, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	sockets, err := os.MkdirTemp(testenv.Temp(), "mgr-parallel-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockets)
	socket := filepath.Join(sockets, "docker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	image := "sha256:" + strings.Repeat("a", 64)
	// parallel runs one task whose model sends two shell calls at once.
	parallel := func(t *testing.T, actor, shell, request string) {
		s := newSandbox(t)
		parent, err := filepath.EvalSymlinks(filepath.Dir(s.home))
		if err != nil {
			t.Fatal(err)
		}
		s.home = filepath.Join(parent, "state")
		write(t, filepath.Join(s.dir, "compose.yaml"), `version: 1
identities: {app: {}}
roles: {builder: {brief: Registered instructions., permissions: [mcp.call]}}
assignments: {app: [builder]}
networks: {local: {services: [manager]}}
actors:
  builder: {identity: app, role: builder, connection: approved, agentfile: Agentfile, networks: [local]`+actor+`}
`)
		write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [shell]}\n")
		s.run("compose", "apply")
		write(t, s.run("connection", "path"), fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: builder, identity: app, role: builder, accounts: [main], networks: [local], mcp: {manager: [shell]}, shell: %s}
`, provider, realDir(t), shell))
		res := s.task("builder", request, true)
		calls := 0
		for _, p := range s.registry().Processes {
			if p.ID == res.ProcessID && p.Usage != nil {
				calls = p.Usage.Tools["manager.shell"]
			}
		}
		if string(res.Result) != `"parallel"` || calls != 2 {
			t.Fatal(res, calls)
		}
	}
	t.Run("container", func(t *testing.T) {
		docker := script(t, t.TempDir(), "docker", fmt.Sprintf(workDocker, filepath.Join(t.TempDir(), "work")))
		parallel(t, "", fmt.Sprintf(`{executable: %q, socket: %q, image: %q}`, docker, socket, image),
			`{"version":1,"request_id":"parallel","input":{"prompt":"parallel shell fixture"}}`)
	})
	t.Run("development", func(t *testing.T) {
		if goruntime.GOOS != "darwin" {
			t.Skip("macOS development sandbox")
		}
		testenv.NeedSandbox(t)
		root := realDir(t)
		for _, args := range [][]string{{"init", "-b", "feature/example"}, {"-c", "user.name=Tester", "-c", "user.email=t@localhost", "commit", "--allow-empty", "-m", "example"}} {
			cmd := exec.Command("/usr/bin/git", args...)
			cmd.Dir = root
			cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + root, "GIT_CONFIG_NOSYSTEM=1"}
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatal(string(out), err)
			}
		}
		parallel(t, ", instances: true", fmt.Sprintf(`{persist: true, executable: /usr/bin/false, socket: %q, image: %q}, development: {app: {root: %q, branch: feature/example}}`, socket, image, root),
			`{"version":1,"request_id":"parallel","project":"app","workspace_id":"`+strings.Repeat("b", 64)+`","input":{"prompt":"parallel shell fixture"}}`)
	})
}

// An external MCP client or an echo worker has no shell. A missing
// mcp.call grant on the Role removes the tool from effective access.
// Verifies: F1.19.
func TestShellAccess(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../examples/shell")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "compose.yaml")
	team, err := agent.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(team.AccessFor("builder").MCP["manager"]) != 1 {
		t.Fatal("missing tool")
	}
	team.Roles["builder"] = agent.Role{Brief: "No access"}
	if len(team.AccessFor("builder").MCP) != 0 {
		t.Fatal("Role did not restrict tools")
	}
	for _, driver := range []string{"mcp", "echo"} {
		write(t, filepath.Join(dir, "Agentfile"), "version: 1\ndriver: "+driver+"\npermissions: [mcp.call]\nmcp: {manager: [shell]}\n")
		if _, err := agent.Load(file); err == nil || !strings.Contains(err.Error(), "manager.shell") {
			t.Fatal("wrong rejection", err)
		}
	}
}
