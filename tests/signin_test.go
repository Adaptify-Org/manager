package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The operator signs a Docker Agent account in to ChatGPT with one command:
// the engine's own setup runs on the terminal with the account's reserved
// folder as its config folder, Manager leaves only the sign-in there, and
// the chatgpt/ provider then reads ready from the file alone, apart from a
// provider that shares the account on a key.
// Verifies: S1.10.1.
func TestChatGPTSignIn(t *testing.T) {
	s := newSandbox(t)
	engineHost(t, s)
	dir := realDir(t)
	// The stand-in's doctor finds the key provider's credential. Its setup
	// reads the operator's answer, signs in and leaves a settings file.
	exe := script(t, dir, "docker-agent", `env >"$DOCKER_AGENT_DATA_DIR/environment"
case "$1" in
doctor)
	for team; do :; done
	echo '{"agent_file":{"ref":"'"$team"'","requirements":[{"env_var":"OPENAI_API_KEY","found":true}]}}'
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
	write(t, s.run("connection", "path"), fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, providers: [{name: codex, account: main, model: openai/gpt-5}, {name: gpt, account: main, model: chatgpt/gpt-5}]}
`, exe, dir))
	readiness := func() string {
		t.Helper()
		var r struct {
			Readiness map[string]struct{ State, Reason string } `json:"engine_readiness"`
		}
		raw := s.run("inspect", "chat", "--check", "--json")
		if json.Unmarshal([]byte(raw), &r) != nil {
			t.Fatal(raw)
		}
		return fmt.Sprint(r.Readiness["codex"], r.Readiness["gpt"])
	}
	if got := readiness(); got != "{ready } {blocked login_required}" {
		t.Fatal("signed out", got)
	}
	if out, err := s.command(t.Context(), "connection", "check", "chat").CombinedOutput(); err == nil || !strings.Contains(string(out), "login_required") {
		t.Fatalf("a signed-out sign-in passed the check: %s", out)
	}

	login := s.command(t.Context(), "connection", "login", "main")
	login.Stdin = strings.NewReader("operator\n")
	out, err := login.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "signed in as operator") || !strings.HasSuffix(strings.TrimSpace(string(out)), "\nready") {
		t.Fatalf("%s %v", out, err)
	}
	folder := filepath.Join(dir, "chatgpt")
	entries, err := os.ReadDir(folder)
	if err != nil || len(entries) != 1 || entries[0].Name() != "chatgpt-auth.json" {
		t.Fatal("the sign-in left", entries, err)
	}
	if read(t, filepath.Join(dir, "args")) != "setup\n" || !strings.Contains(read(t, filepath.Join(dir, "environment")), "DOCKER_AGENT_CONFIG_DIR="+folder+"\n") {
		t.Fatal("the setup ran without the reserved folder")
	}
	if got := readiness(); got != "{ready } {ready }" || s.run("connection", "check", "chat") != "ready" {
		t.Fatal("signed in", got)
	}

	for want, args := range map[string][]string{"account_unknown": {"login", "nosuch"}, "manager connection login ACCOUNT": {"login"}} {
		if out, err := s.command(t.Context(), append([]string{"connection"}, args...)...).CombinedOutput(); err == nil || !strings.Contains(string(out), want) {
			t.Fatalf("%v: %s", args, out)
		}
	}
}
