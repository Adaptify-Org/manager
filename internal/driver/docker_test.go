package driver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A Docker Agent account is checked by the engine's own doctor, in the
// environment a task gets and without a prompt. A credential found reads
// ready and a missing one login_required. A slow, failed or unreadable
// answer never reads ready, and nothing of the answer leaves the check.
// Verifies: F2.14, S1.20.3.
func TestAgentLogin(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(dir, "agent.env")
	exe := filepath.Join(dir, "docker-agent")
	for path, body := range map[string]string{
		env: "PROVIDER_KEY=fixture\n",
		// The stand-in notes how it was started, then gives the case's answer.
		exe: `#!/bin/sh
printf '%s\n' "$@" >"$DOCKER_AGENT_DATA_DIR/args"
for team; do :; done
cat "$team" >"$DOCKER_AGENT_DATA_DIR/team"
cat >"$DOCKER_AGENT_DATA_DIR/stdin"
env >"$DOCKER_AGENT_DATA_DIR/environment"
. "$DOCKER_AGENT_DATA_DIR/answer"
`,
	} {
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(env, 0600); err != nil {
		t.Fatal(err)
	}
	c := connection{Driver: "docker-agent", Executable: exe, ConfigDir: dir, Model: "chatgpt/gpt-5.6"}
	report := func(found string) string {
		return fmt.Sprintf(`echo '{"user_config":{"path":"secret-path"},"agent_file":{"ref":"secret-ref","requirements":`+
			`[{"env_var":"CHATGPT_OAUTH_TOKEN","required_by":"models","found":%s,"source":"chatgpt-login"}]}}'`, found)
	}
	for _, tc := range []struct{ name, answer, want string }{
		{"signed in", report("true"), ""},
		{"signed out", report("false") + "; exit 1", "login_required"},
		// An issue of no concern to the provider, with nothing to find.
		{"nothing to find", `echo '{"agent_file":{"ref":"x"},"issues":["no usable model"]}'; exit 1`, ""},
		{"unreadable", "echo secret-output", "engine_unavailable"},
		{"no agent file", `echo '{"providers":[]}'`, "engine_unavailable"},
		{"no found flag", `echo '{"agent_file":{"requirements":[{"env_var":"X"}]}}'`, "engine_unavailable"},
		{"crashed", report("true") + "; exit 2", "engine_unavailable"},
		{"too large", "head -c 3000000 /dev/zero | tr '\\0' ' '; " + report("true"), "engine_unavailable"},
		{"slow", "exec sleep 15", "check_interrupted"},
	} {
		if err := os.WriteFile(filepath.Join(dir, "answer"), []byte(tc.answer), 0600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		if tc.name == "slow" {
			ctx, cancel = context.WithTimeout(t.Context(), 300*time.Millisecond)
		}
		err := c.ready(ctx)
		cancel()
		if got := fmt.Sprint(err); err == nil && tc.want != "" || err != nil && got != tc.want {
			t.Fatal(tc.name, err)
		}
	}

	// The doctor read the account's env file and a team that names only
	// the provider's model, got no input and ran in a temporary home that
	// is gone afterwards, with the login folder as its data folder.
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	args := strings.Split(strings.TrimSpace(read("args")), "\n")
	if len(args) != 5 || strings.Join(args[:4], " ") != "doctor --json --env-from-file "+env || filepath.Base(args[4]) != "check.yaml" {
		t.Fatal(args)
	}
	home := filepath.Dir(args[4])
	if read("team") != `{"agents":{"root":{"model":"chatgpt/gpt-5.6"}}}` || read("stdin") != "" ||
		!strings.Contains(read("environment"), "DOCKER_AGENT_DATA_DIR="+dir+"\n") || !strings.Contains(read("environment"), "HOME="+home+"\n") {
		t.Fatal("the doctor ran unlike a task")
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatal("the check left its home", err)
	}
}
