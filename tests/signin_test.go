package tests

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"manager/internal/testenv"
)

// The operator signs a chatgpt account on Docker Agent in to ChatGPT with
// one command: the engine's own setup runs on the terminal with the
// account's reserved folder as its config folder, Manager leaves only the
// sign-in there, and the account then reads ready from the file alone,
// apart from an openai account that shares its login folder on a key. Of
// the operator's environment the setup gets only the terminal's settings.
// An account of another provider has no sign-in.
// Verifies: S1.10.1, F2.14.
func TestChatGPTSignIn(t *testing.T) {
	s := newSandbox(t)
	accountHost(t, s)
	dir := realDir(t)
	// The stand-in's doctor finds the key provider's credential unless told
	// there is none. Its setup reads the operator's answer, signs in and
	// leaves a settings file.
	exe := script(t, dir, "docker-agent", `env >"$DOCKER_AGENT_DATA_DIR/environment"
case "$1" in
doctor)
	for team; do :; done
	found=true
	[ -e "$DOCKER_AGENT_DATA_DIR/nokey" ] && found=false
	echo '{"agent_file":{"ref":"'"$team"'","requirements":[{"env_var":"OPENAI_API_KEY","found":'$found'}]}}'
	exit 0 ;;
setup)
	printf '%s\n' "$@" >"$DOCKER_AGENT_DATA_DIR/args"
	read -r answer
	cd "$DOCKER_AGENT_CONFIG_DIR"
	umask 077
	echo '{}' >chatgpt-auth.json
	echo 'settings: {}' >config.yaml
	echo "signed in as $answer"
	exit 0 ;;
esac
exit 1
`)
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
  plus: {provider: chatgpt, driver: docker-agent, executable: %[1]q, config_dir: %[2]q}
connections:
  approved: {actor: chat, identity: app, role: chat, accounts: [main, plus]}
`, exe, dir))
	readiness := func() string {
		t.Helper()
		var r struct {
			Accounts []struct {
				Name      string
				Readiness struct{ State, Reason string }
			}
		}
		raw := s.run("inspect", "chat", "--check", "--json")
		if json.Unmarshal([]byte(raw), &r) != nil || len(r.Accounts) != 2 || r.Accounts[0].Name != "main" || r.Accounts[1].Name != "plus" {
			t.Fatal(raw)
		}
		return fmt.Sprint(r.Accounts[0].Readiness, r.Accounts[1].Readiness)
	}
	if got := readiness(); got != "{ready } {blocked login_required}" {
		t.Fatal("signed out", got)
	}
	if out, err := s.command(t.Context(), "connection", "check", "chat").CombinedOutput(); err == nil || !strings.Contains(string(out), "login_required") ||
		!strings.Contains(string(out), "account=plus") {
		t.Fatalf("a signed-out sign-in passed the check: %s", out)
	}

	login := s.command(t.Context(), "connection", "login", "plus")
	login.Stdin = strings.NewReader("operator\n")
	login.Env = append(login.Env, "TERM=xterm-test", "LC_ALL=C", "OPENAI_API_KEY=not-a-key")
	out, err := login.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "signed in as operator") || !strings.HasSuffix(strings.TrimSpace(string(out)), "\nready") {
		t.Fatalf("%s %v", out, err)
	}
	folder := filepath.Join(dir, "chatgpt")
	entries, err := os.ReadDir(folder)
	if err != nil || len(entries) != 1 || entries[0].Name() != "chatgpt-auth.json" {
		t.Fatal("the sign-in left", entries, err)
	}
	env := read(t, filepath.Join(dir, "environment"))
	if read(t, filepath.Join(dir, "args")) != "setup\n" || !strings.Contains(env, "DOCKER_AGENT_CONFIG_DIR="+folder+"\n") {
		t.Fatal("the setup ran without the reserved folder")
	}
	if !strings.Contains(env, "TERM=xterm-test\n") || !strings.Contains(env, "LC_ALL=C\n") || strings.Contains(env, "OPENAI_API_KEY") {
		t.Fatal("the setup got other than the terminal's settings")
	}
	if got := readiness(); got != "{ready } {ready }" || s.run("connection", "check", "chat") != "ready" {
		t.Fatal("signed in", got)
	}
	// The key is checked on its own as well.
	write(t, filepath.Join(dir, "nokey"), "")
	if got := readiness(); got != "{blocked login_required} {ready }" {
		t.Fatal("no key", got)
	}
	if out, err := s.command(t.Context(), "connection", "check", "chat").CombinedOutput(); err == nil || !strings.Contains(string(out), "login_required") {
		t.Fatalf("a missing key passed the check: %s", out)
	}
	if err := os.Remove(filepath.Join(dir, "nokey")); err != nil {
		t.Fatal(err)
	}

	for want, args := range map[string][]string{"account_unknown": {"login", "nosuch"}, "connection_invalid": {"login", "main"}, "manager connection login ACCOUNT": {"login"}} {
		if out, err := s.command(t.Context(), append([]string{"connection"}, args...)...).CombinedOutput(); err == nil || !strings.Contains(string(out), want) {
			t.Fatalf("%v: %s", args, out)
		}
	}
}

// A command that an engine on a ChatGPT sign-in runs through Manager's tool
// server holds no descriptor past the standard three, so neither it nor a
// process it leaves running holds the folder's lock: while that process
// runs, the next start finds the folder idle and cleans it.
// Verifies: S1.10.1, F1.19.
func TestChatGPTShellLock(t *testing.T) {
	dir := t.TempDir()
	provider := filepath.Join(dir, "provider")
	if out, err := exec.Command("go", "build", "-o", provider, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	sockets, err := os.MkdirTemp(testenv.Temp(), "mgr-lock-")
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
	work := filepath.Join(t.TempDir(), "work")
	docker := script(t, t.TempDir(), "docker", fmt.Sprintf(workDocker, work))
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
  builder: {identity: app, role: builder, connection: approved, agentfile: Agentfile, networks: [local]}
`)
	write(t, filepath.Join(s.dir, "Agentfile"), "version: 1\ndriver: docker-agent\nmodel: chatgpt/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [shell]}\n")
	s.run("compose", "apply")
	login := realDir(t)
	folder := filepath.Join(login, "chatgpt")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(folder, "chatgpt-auth.json"), "{}")
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 3
accounts:
  main: {provider: chatgpt, driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: builder, identity: app, role: builder, accounts: [main], networks: [local], mcp: {manager: [shell]}, shell: {executable: %q, socket: %q, image: %q}}
`, provider, login, docker, socket, "sha256:"+strings.Repeat("a", 64)))
	if res := s.task("builder", `{"version":1,"request_id":"first","input":{"prompt":"run scratch check descriptor check"}}`, true); string(res.Result) != `"isolated"` {
		t.Fatal(res)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(read(t, filepath.Join(work, "leftover"))))
	if err != nil || syscall.Kill(pid, 0) != nil {
		t.Fatal("no process was left running", err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	write(t, filepath.Join(folder, "config.yaml"), "settings: {}")
	if res := s.task("builder", `{"version":1,"request_id":"second","input":{"prompt":"run scratch check"}}`, true); string(res.Result) != `"isolated"` {
		t.Fatal(res)
	}
	entries, err := os.ReadDir(folder)
	if err != nil || len(entries) != 1 || entries[0].Name() != "chatgpt-auth.json" || syscall.Kill(pid, 0) != nil {
		t.Fatal("the folder stayed live or the process ended first", entries, err)
	}
}
