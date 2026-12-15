package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A display name does not change the selector used by an existing client.
// A local Actor takes precedence. An observer must qualify duplicate names.
// Verifies: F2.13, F2.15.
func TestDisplayAndInspect(t *testing.T) {
	s := newSandbox(t)
	s.run("-p", "reviews-codex", "compose", "apply")
	dir := filepath.Dir(s.run("-p", "reviews-codex", "connection", "path"))
	registry := filepath.Join(dir, "registry.json")
	before, err := os.ReadFile(registry)
	if err != nil {
		t.Fatal(err)
	}
	s.run("rename", "reviews-codex", "Reviews")
	contains(t, s.run("ps", "--details"), "PROJECT  Reviews  (named)", "key=reviews-codex")
	contains(t, s.run("-p", "reviews-codex", "ps", "--json"), `"project": "reviews-codex"`, `"display_name": "Reviews"`)
	for _, name := range []string{"Reviews", "reviews-codex"} {
		contains(t, s.run("ps", "--filter", "project="+name), "3 registered", "Reviews")
	}
	contains(t, s.run("inspect", "alice-review", "--json=false"), "Reviews/alice-review", "Check a change", "workbench", "text.uppercase", "review")
	contains(t, s.run("inspect", "Reviews/alice-review", "--json"), `"process": null`, `"project_id": "`+filepath.Base(dir)+`"`, "reviewer")
	contains(t, s.run("inspect", "Reviews/alice-dev", "--json=false"), "Skills", "none")
	after, err := os.ReadFile(registry)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("rename or inspect modified the registry")
	}
	s.run("compose", "apply")
	contains(t, s.run("inspect", "alice-review", "--json=false"), "team/alice-review")
	for _, name := range []string{"Reviews", "reviews-codex", "bad/name", "legacy", "p-1111111111111111"} {
		if s.command(t.Context(), "rename", "team", name).Run() == nil {
			t.Fatal("unexpected label", name)
		}
	}
	observer := s
	observer.dir = filepath.Dir(s.home)
	if out, err := observer.command(t.Context(), "inspect", "alice-review").CombinedOutput(); err == nil || !strings.Contains(string(out), "ambiguous") {
		t.Fatal(err, string(out))
	}
	if s.command(t.Context(), "-p", "missing", "inspect", "alice-review").Run() == nil {
		t.Fatal("explicit selector fell back to another project")
	}
	s.run("archive", "Reviews")
	contains(t, observer.run("inspect", "alice-review", "--json=false"), "team/alice-review")
	contains(t, observer.run("inspect", "Reviews/alice-review", "--json=false"), "[archived]")
	s.run("restore", "reviews-codex")
	s.run("rename", "Reviews", "reviews-codex")
	contains(t, s.run("ps"), "PROJECT  reviews-codex  (named)")
}

// A check probes the selected engine only. Neither provider diagnostics
// nor credentials, executable names or profile directories enter output.
// Verifies: F2.13, F2.14, F2.15.
func TestReadinessIsOptIn(t *testing.T) {
	s := newSandbox(t)
	path := s.register("chat", "docker-agent")
	dir := t.TempDir()
	exe := script(t, dir, "private-cli", `echo "$1" >> "$DOCKER_AGENT_DATA_DIR/calls"
echo secret-message >&2
test "$1" = doctor
for team; do :; done
printf '{"user_config":{"path":"secret-provider-output"},"agent_file":{"ref":"%s","requirements":[{"env_var":"SECRET_KEY","found":true,"source":"secret-source"}]}}\n' "$team"`)
	write(t, path, fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, providers: [{name: codex, account: main, model: openai/gpt-5}]}
`, exe, dir))
	s.run("rename", "team", "Company")
	calls := filepath.Join(dir, "calls")
	s.run("ps")
	s.run("inspect", "chat")
	s.run("ps", "--check", "--filter", "actor=elsewhere")
	s.run("archive", "Company")
	s.run("ps", "--check")
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Fatal("unexpected probe", err)
	}
	s.run("restore", "Company")
	for _, args := range [][]string{{"ps", "--check", "--json"}, {"inspect", "Company/chat", "--check", "--json"}} {
		out := s.run(args...)
		contains(t, out, `"state": "ready"`, `"connection": "approved"`)
		if !json.Valid([]byte(out)) || strings.Contains(out, "secret") || strings.Contains(out, dir) || strings.Contains(out, "private-cli") {
			t.Fatal("unsafe or malformed report")
		}
	}
	data, err := os.ReadFile(calls)
	if err != nil || string(data) != "doctor\ndoctor\n" || len(s.registry().Processes) != 0 {
		t.Fatal("unexpected provider calls", string(data), err)
	}
	if s.command(t.Context(), "ps", "--check", "-q").Run() == nil {
		t.Fatal("quiet mode concealed check results")
	}
}
