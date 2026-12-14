package tests

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Verify the operator and model path against the same disposable checkout,
// through Docker Agent and through a claude account's Claude CLI.
// Verifies: S1.19.2, S1.19.3, F1.20, S1.9.2.
func TestActorTerminal(t *testing.T) {
	for _, account := range []string{"docker-agent", "claude"} {
		t.Run(account, func(t *testing.T) { actorTerminal(t, account) })
	}
}

func actorTerminal(t *testing.T, account string) {
	dir := os.Getenv("MANAGER_TEST_BIND")
	if dir == "" {
		t.Skip("set MANAGER_TEST_BIND to a local Docker-shared temporary directory")
	}
	root, err := os.MkdirTemp(dir, "terminal-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	if out, err := exec.Command("git", "init", "--template=", "-b", "feature/test", root).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	s := newSandbox(t)
	provider := filepath.Join(s.dir, "provider")
	if out, err := exec.Command("go", "build", "-o", provider, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	model, login := "chatgpt/gpt-5.6", s.dir
	if account == "claude" {
		model, login = "anthropic/claude-sonnet-4-5", realDir(t)
	}
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: "+model+"\npermissions: [mcp.call]\nmcp: {manager: [shell]}\n")
	write(t, filepath.Join(s.dir, "compose.yaml"), `version: 1
identities: {team: {}}
roles: {builder: {brief: Build., permissions: [mcp.call]}}
assignments: {team: [builder]}
networks: {local: {services: [manager]}}
actors:
  builder: {identity: team, role: builder, agentfile: Agentfile, connection: work, networks: [local], runner_instances: true}
`)
	s.run("compose", "apply")
	id := strings.Repeat("a", 64)
	profile := fmt.Sprintf(`version: 2
accounts:
  main:
    driver: %s
    executable: %q
    config_dir: %q
connections:
  work:
    actor: builder
    identity: team
    role: builder
    providers: [{name: codex, account: main, model: %s}]
    networks: [local]
    mcp: {manager: [shell]}
    shell: {persist: true, executable: %q, socket: %q, image: %q}
    terminals:
      red: {workspace_id: %q, root: %q, branch: feature/test}
`, account, provider, login, model, os.Getenv("MANAGER_TEST_DOCKER"), os.Getenv("MANAGER_TEST_SOCKET"), os.Getenv("MANAGER_TEST_IMAGE"), id, root)
	path := s.run("connection", "path")
	write(t, path, profile)
	report := s.run("inspect", "builder", "--json")
	contains(t, report, `"live": true`, `"network": false`)
	if strings.Contains(report, root) || strings.Contains(report, id) {
		t.Fatal("private terminal information in inspect")
	}
	run := func(script string) {
		t.Helper()
		cmd := s.command(t.Context(), "shell", "builder", "red")
		cmd.Stdin = strings.NewReader("set -ex\n" + script + "\n")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	run(`test "$PWD" = /repo
test "$(ls /sys/class/net)" = lo
test -r .git/HEAD
if touch .git/forbidden; then exit 1; fi
test ! -e /var/run/docker.sock
printf live >hello
printf resumed >/work/item`)
	if data, err := os.ReadFile(filepath.Join(root, "hello")); err != nil || string(data) != "live" {
		t.Fatal("missing live write", err)
	}
	if len(s.registry().Processes) != 0 {
		t.Fatal("operator terminal started a model")
	}
	if _, err := os.Lstat(filepath.Join(root, ".git", "forbidden")); !os.IsNotExist(err) {
		t.Fatal("checkout metadata was writable")
	}
	run(`test "$(cat /work/item)" = resumed`)
	input := `{"version":1,"request_id":"terminal","project":"red","workspace_id":"` + id + `","input":{"prompt":"run scratch check saved workspace"}}`
	s.task("builder", input, true)
	run(`test "$(cat /work/MEMORY.md)" = private-handoff && test ! -e /repo/MEMORY.md`)
	other := strings.Replace(strings.Replace(input, id, strings.Repeat("b", 64), 1), "terminal", "other", 1)
	if got := s.task("builder", other, false); got.Error != "terminal_unavailable" || got.ProcessID != "" {
		t.Fatal("wrong workspace admitted", got)
	}
	if _, err := os.Stat(filepath.Join(root, "note")); err != nil {
		t.Fatal("MCP missed live write", err)
	}
	held, err := os.Open(root)
	if err != nil || syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		t.Fatal("could not simulate another writer", err)
	}
	if s.command(t.Context(), "shell", "builder", "red").Run() == nil {
		t.Fatal("concurrent writer accepted")
	}
	held.Close()
	for _, args := range [][]string{{"builder", "other"}, {"reviewer", "red"}} {
		if s.command(t.Context(), "shell", args[0], args[1]).Run() == nil {
			t.Fatal("wrong project or Actor", args)
		}
	}
	t.Run("additional checkout", func(t *testing.T) { checkAdditional(t, s, path, profile, root, id) })
	for _, invalid := range []string{strings.Replace(profile, "feature/test", "main", 1), strings.Replace(profile, "feature/test", "feature/wrong", 1)} {
		write(t, path, invalid)
		if s.command(t.Context(), "shell", "builder", "red").Run() == nil {
			t.Fatal("accepted a different branch")
		}
	}
}

// Verifies: S1.19.3
func checkAdditional(t *testing.T, s sandbox, path, profile, root, id string) {
	dir, err := os.MkdirTemp(filepath.Dir(root), "sdk-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if out, err := exec.Command("git", "init", "--template=", "-b", "feature/sdk", dir).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	write(t, filepath.Join(dir, "version"), "fixture")
	config := strings.Replace(profile, "branch: feature/test}", fmt.Sprintf("branch: feature/test, volumes: {sdk: {root: %q, branch: feature/sdk, mode: rw}}}", dir), 1)
	write(t, path, config)
	s.t = t
	run := func(key, mode, decision string) string {
		t.Helper()
		cmd := s.command(t.Context(), "run", "builder", "--json")
		cmd.Stdin = strings.NewReader(fmt.Sprintf(`{"version":1,"request_id":%q,"project":"red","workspace_id":%q,"input":{"prompt":"attach sdk %s"}}`, key, id, mode))
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if decision != "" {
			q := pending(t, s)
			if q.Tool != "manager.shell" || q.Volume != "sdk" || q.Project != "red" || q.Mode != mode || q.RunnerID == "" || q.Target != "/mnt/sdk" || strings.Contains(q.Preview.Content, dir) {
				t.Fatal("bad decision", q)
			}
			if decision == "deny" {
				s.run("deny", q.ID)
			} else if decision == "always" {
				s.run("approve", q.ID, "--always", "--confirm", q.Preview.Confirm)
			} else {
				s.run("approve", q.ID)
			}
			key = q.ID
		}
		if err := cmd.Wait(); err != nil {
			t.Fatal(key, out.String(), err)
		}
		expected := "received"
		if decision == "deny" {
			expected = "declined"
		}
		contains(t, out.String(), expected)
		return key
	}
	run("denied", "rw", "deny")
	if _, err := os.Stat(filepath.Join(root, "compared")); !os.IsNotExist(err) {
		t.Fatal("command ran after denial")
	}
	run("read", "ro", "once")
	saved := run("saved", "ro", "always")
	run("again", "ro", "")
	if _, err := os.Stat(filepath.Join(dir, "edit")); !os.IsNotExist(err) {
		t.Fatal("read-only mount wrote a file")
	}
	run("write", "rw", "once")
	if b, err := os.ReadFile(filepath.Join(dir, "edit")); err != nil || string(b) != "edited\n" {
		t.Fatal("missing approved edit", err)
	}
	s.run("revoke", saved)
	run("revoked", "ro", "deny")
	write(t, path, strings.Replace(config, "mode: rw", "mode: ro", 1))
	s.task("builder", fmt.Sprintf(`{"version":1,"request_id":"ceiling","project":"red","workspace_id":%q,"input":{"prompt":"attach sdk rw"}}`, id), false)
	if binary := os.Getenv("MANAGER_TEST_AGENT"); binary != "" && strings.Contains(profile, "driver: docker-agent") {
		testAgentMount(t, s, config, root, id, binary)
	}
}
