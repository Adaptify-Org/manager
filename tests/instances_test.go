package tests

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Verifies: S1.20.2.
func TestInstances(t *testing.T) {
	s := newSandbox(t)
	path := s.register("chat", "docker-agent")
	dir := t.TempDir()
	body := strings.Replace(chatCLI, "input=$(cat)", `input=$(cat)
case "$input" in *hold*)
  i=0
  until test -f "$DOCKER_AGENT_DATA_DIR/release"; do
    i=$((i+1))
    test "$i" -lt 500 || exit 6
    sleep 0.02
  done;;
esac`, 1)
	exe := script(t, dir, "docker-agent", body)
	write(t, path, fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, accounts: [main]}
`, exe, dir))
	file := filepath.Join(s.dir, "compose.yaml")
	base, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	write(t, file, strings.Replace(string(base), "agentfile: Agentfile", "agentfile: Agentfile, instances: true, limits: {concurrency: 2}", 1))
	s.run("compose", "apply")
	contains(t, s.run("inspect", "chat", "--json"), `"supports_instances": true`, `"instance_capacity": 2`)
	if got := s.task("chat", chatRequest("missing", "no instance"), false); got.Error != "workspace_required" {
		t.Fatal("unscoped turn on a dedicated instance", got)
	}
	if len(s.registry().Processes) != 0 {
		t.Fatal("inspection started an instance")
	}
	work := strings.Repeat("a", 64)
	turn := func(id, project, scope, prompt string) string {
		return fmt.Sprintf(`{"version":1,"request_id":%q,"project":%q,"workspace_id":%q,"input":{"prompt":%q}}`, id, project, scope, prompt)
	}
	want := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf(`["manager-runner-v1","chat","app","chat","one",%q]`, work))))
	cmd := s.command(t.Context(), "run", "chat", "--json")
	cmd.Stdin = strings.NewReader(turn("a", "one", work, "hold"))
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			write(t, filepath.Join(dir, "release"), "")
			_ = cmd.Wait()
		}
	}()
	for end := time.Now().Add(4 * time.Second); s.registry().Live("chat") == nil; {
		if time.Now().After(end) {
			t.Fatal("first instance missing")
		}
		time.Sleep(10 * time.Millisecond)
	}
	first := s.registry().Live("chat")
	if first.InstanceID != want {
		t.Fatal("unexpected identity", first.InstanceID)
	}
	if got := s.task("chat", turn("duplicate", "one", work, "hi"), false); got.Error != "instance_busy" || got.ProcessID != "" {
		t.Fatal("same instance admitted", got)
	}
	other := s.task("chat", turn("b", "two", work, "hi"), true)
	second := s.task("chat", turn("c", "one", strings.Repeat("b", 64), "hi"), true)
	if other.InstanceID == "" || second.InstanceID == "" || other.InstanceID == want || second.InstanceID == want || second.InstanceID == other.InstanceID {
		t.Fatal("different projects or workspaces shared an instance")
	}
	write(t, filepath.Join(dir, "release"), "")
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	contains(t, out.String(), want, "succeeded")
	outcome := s.input(turn("again", "one", work, "hi"), "session", "chat", "--json")
	contains(t, outcome, want, "succeeded")
	r := s.registry()
	if r.Live("chat") != nil || len(r.Processes) != 4 || len(r.Actors) != 1 || r.Processes[3].ID == first.ID || r.Processes[3].InstanceID != want {
		t.Fatal("instance did not release and resume")
	}
	if strings.Contains(s.run("history", "chat", "--json"), work) {
		t.Fatal("raw workspace stored in history")
	}
}

// Verifies: S1.20.2.
func TestInstanceApproval(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "provider")
	if out, err := exec.Command("go", "build", "-o", exe, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	s := newSandbox(t)
	doc := strings.Replace(messageTeam, "actors:\n", "actors:\n  runner: {identity: app, role: builder, instances: true, agentfile: Runner, connection: work, networks: [team]}\n", 1)
	write(t, filepath.Join(s.dir, "Runner"), "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\npermissions: [mcp.call]\nmcp: {manager: [request]}\n")
	messageSetup(s, doc)
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
connections:
  work: {actor: runner, identity: app, role: builder, accounts: [main], networks: [team], mcp: {manager: [request]}}
`, exe, dir))
	ask := func(id, workspace string, remember bool) {
		t.Helper()
		cmd := s.command(t.Context(), "run", "runner", "--json")
		cmd.Stdin = strings.NewReader(fmt.Sprintf(`{"version":1,"request_id":%q,"project":"one","workspace_id":%q,"input":{"prompt":"check"}}`, id, strings.Repeat(workspace, 64)))
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if remember {
			q := pending(t, s)
			if q.InstanceID == "" || q.InstanceID != s.registry().Live("runner").InstanceID || q.RequestID != id {
				t.Fatal("permission belongs to another instance")
			}
			s.run("approve", q.ID, "--always", "--confirm", q.Preview.Confirm)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatal(err, out.String())
		}
	}
	ask("first", "a", true)
	ask("other", "b", true)
	ask("again", "a", false)
	if len(s.registry().Permissions(false)) != 2 {
		t.Fatal("remembered permission crossed instances or was lost")
	}
}
