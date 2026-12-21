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
// environment a task gets and without a prompt, on a check file that names
// the account's declared provider and no model of the Actor. Every
// credential found for the check file reads ready, and any one missing
// login_required. An answer that does not prove the file was loaded with
// every credential found, or that its provider needs none, never reads
// ready, nor does a slow, failed or unreadable one, and nothing of the
// answer leaves the check.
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
	c := connection{Driver: "docker-agent", Executable: exe, ConfigDir: dir, provider: "openai"}
	check := func(provider, answer string, wait time.Duration) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "answer"), []byte(answer), 0600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), wait)
		defer cancel()
		c := c
		if provider != "" {
			c.provider = provider
		}
		if err := c.ready(ctx); err != nil {
			return err.Error() + CauseOf(err).Text()
		}
		return "ready"
	}
	// report prints the doctor's answer on the check file, which the
	// stand-in knows as $team, with the given fields and issues.
	report := func(file, issues string) string {
		return `echo '{"user_config":{"path":"secret-path"},"agent_file":{"ref":"'"$team"'"` + file + `}` + issues + `}'`
	}
	needs := func(found ...string) string {
		var list []string
		for i, f := range found {
			list = append(list, fmt.Sprintf(`{"env_var":"KEY_%d","required_by":"models","found":%s,"source":"secret-source"}`, i, f))
		}
		return `,"requirements":[` + strings.Join(list, ",") + "]"
	}
	elsewhere := `,"issues":["no usable model"]`
	for _, tc := range []struct{ name, provider, answer, want string }{
		{"signed in", "", report(needs("true"), ""), "ready"},
		{"signed out", "", report(needs("false"), "") + "; exit 1", "login_required"},
		{"found false with exit 0", "", report(needs("false"), ""), "login_required"},
		// An issue of no concern to the provider.
		{"all found with exit 1", "", report(needs("true", "true"), elsewhere) + "; exit 1", "ready"},
		{"mixed", "", report(needs("true", "false"), "") + "; exit 1", "login_required"},
		{"needs none", "dmr", report("", elsewhere) + "; exit 1", "ready"},
		{"nothing to find", "", report("", elsewhere) + "; exit 1", "engine_unavailable cause=no_credential"},
		{"unknown provider", "nosuch", report("", elsewhere) + "; exit 1", "engine_unavailable cause=no_credential"},
		{"unloadable file", "", "echo 'Error: reading config file' >&2; exit 1", "engine_unavailable cause=check_failed"},
		{"empty agent file", "", `echo '{"agent_file":{},"issues":["no usable model"]}'; exit 1`, "engine_unavailable cause=check_failed"},
		{"another file", "", `echo '{"agent_file":{"ref":"other.yaml"` + needs("true") + `}}'`, "engine_unavailable cause=check_failed"},
		{"tool error", "", report(needs("true")+`,"tool_check_error":"tool env preflight"`, ""), "engine_unavailable cause=check_failed"},
		{"issue on the file", "", report(needs("true"), `,"issues":["'"$team"' cannot run"]`) + "; exit 1", "engine_unavailable cause=check_failed"},
		{"unreadable", "", "echo secret-output", "engine_unavailable cause=check_failed"},
		{"partial", "", report(needs("true"), "") + " | head -c 80", "engine_unavailable cause=check_failed"},
		{"no agent file", "", `echo '{"providers":[]}'`, "engine_unavailable cause=check_failed"},
		{"no found flag", "", report(`,"requirements":[{"env_var":"X"}]`, ""), "engine_unavailable cause=check_failed"},
		{"crashed", "", report(needs("true"), "") + "; exit 2", "engine_unavailable cause=check_failed"},
		{"too large", "", "head -c 3000000 /dev/zero | tr '\\0' ' '; " + report(needs("true"), ""), "engine_unavailable cause=check_failed"},
		{"slow", "", "exec sleep 15", "check_interrupted"},
	} {
		wait := 5 * time.Second
		if tc.name == "slow" {
			wait = 300 * time.Millisecond
		}
		if got := check(tc.provider, tc.answer, wait); got != tc.want {
			t.Fatal(tc.name, got)
		}
	}

	// The doctor read the account's env file and a team that names only
	// the provider's check model, got no input and ran in a temporary home that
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
	if read("team") != `{"agents":{"root":{"model":"openai/account-check"}}}` || read("stdin") != "" ||
		!strings.Contains(read("environment"), "DOCKER_AGENT_DATA_DIR="+dir+"\n") || !strings.Contains(read("environment"), "HOME="+home+"\n") {
		t.Fatal("the doctor ran unlike a task")
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatal("the check left its home", err)
	}

	// Without agent.env the doctor gets no env file. One that others can
	// read is unsafe, and the doctor is not started.
	if err := os.Remove(env); err != nil {
		t.Fatal(err)
	}
	if got := check("", report(needs("true"), ""), 5*time.Second); got != "ready" || strings.Contains(read("args"), "--env-from-file") {
		t.Fatal("without agent.env", got, read("args"))
	}
	if err := os.WriteFile(env, []byte("PROVIDER_KEY=fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(env, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "args")); err != nil {
		t.Fatal(err)
	}
	if got := check("", report(needs("true"), ""), 5*time.Second); got != "engine_unavailable cause=check_failed" {
		t.Fatal("unsafe agent.env", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "args")); !os.IsNotExist(err) {
		t.Fatal("the doctor ran with an unsafe env file", err)
	}
}
