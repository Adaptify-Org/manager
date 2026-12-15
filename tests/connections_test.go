package tests

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
)

// An obsolete or ambiguous profile must never silently select an engine.
// Verifies: F1.9, S1.9.1, F1.10.
func TestEngineRequired(t *testing.T) {
	s := newSandbox(t)
	s.register("chat", "docker-agent")
	agent := filepath.Join(s.dir, "Agentfile")
	for _, bad := range []string{"codex", "claude", "docker-agent", "docker-agent\nmodel: sonnet",
		"docker-agent\nmodel: openai/../model", "docker-agent\nmodel: 'openai/{{.secret}}'",
		"docker-agent\nmodel: openai/gpt-5\nharness: codex"} {
		write(t, agent, "version: 1\ndriver: "+bad+"\n")
		if s.command(t.Context(), "compose", "apply").Run() == nil {
			t.Fatal("accepted", bad)
		}
	}
	write(t, agent, "version: 1\ndriver: docker-agent\nmodel: openai/gpt-5\n")
	compose := filepath.Join(s.dir, "compose.yaml")
	base, err := os.ReadFile(compose)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"[]", "[work]", "[work, backup]", "../other", "null"} {
		write(t, compose, strings.Replace(string(base), "connection: approved", "connection: "+bad, 1))
		if s.command(t.Context(), "compose", "apply").Run() == nil {
			t.Fatal("accepted", bad)
		}
	}
}

// A connection whose accounts serve no provider of the Actor's own model,
// a claude account that declares another provider and a file in the old
// form are refused before a Process exists. The old form has a code of its
// own, which text for a person follows with the remedy, and Manager
// converts nothing.
// Verifies: S1.9.1, F1.10.
func TestEngineBinding(t *testing.T) {
	s := newSandbox(t)
	dir, path, host := engineSetup(t, s, 30)
	body := chatRequest("once", "fail")
	write(t, filepath.Join(dir, "ready"), "")
	old := strings.NewReplacer("version: 3", "version: 2", "    provider: anthropic\n", "",
		"accounts: [main]", "providers: [{name: claude, account: main, model: anthropic/claude-sonnet-4-5}]").Replace(host)
	for _, test := range []struct{ profile, code string }{
		{strings.Replace(host, "provider: anthropic", "provider: openai", 1), "connection_denied"},
		{strings.NewReplacer("driver: docker-agent", "driver: claude", "provider: anthropic", "provider: openai").Replace(host), "connection_invalid"},
		{host + "    keychain: legacy\n", "connection_invalid"},
		{old, "connection_requires_version_3"},
	} {
		write(t, path, test.profile)
		if r := s.task("chat", body, false); r.Error != test.code || r.ProcessID != "" {
			t.Fatalf("unapproved engine: want %s, got %+v", test.code, r)
		}
	}
	if read(t, path) != old {
		t.Fatal("Manager changed an old-form file")
	}
	// Text for a person says what to do with the old form; JSON keeps the
	// code alone.
	next := `rewrite the private connections file in the version 3 form (manager connection path shows where it is); the README shows the before and after under "Upgrade to a version 3 connections.yaml"`
	for _, args := range [][]string{{"connection", "check", "chat"}, {"connection", "login", "main"}} {
		if out, err := s.command(t.Context(), args...).CombinedOutput(); err == nil || strings.TrimSpace(string(out)) != "connection_requires_version_3: "+next {
			t.Fatalf("%v: %s %v", args, out, err)
		}
	}
	// inspect prints its text view only on a terminal, as an operator
	// sees it; piped, it prints JSON. ps prints text unless given --json.
	// Its own subtest, so that where no pseudo terminal opens this part
	// reports a skip; elsewhere no terminal is opened, as before.
	if goruntime.GOOS == "darwin" {
		t.Run("terminal view", func(t *testing.T) {
			onTerminal := s
			onTerminal.t = t
			out, _ := onTerminal.onTerminal("inspect", "chat", "--check")
			contains(t, out, "\nCheck  ", "connection requires version 3", "\nNext  ", next)
		})
	}
	contains(t, s.run("ps", "--check"), "connection requires version 3", "\n  chat: "+next)
	for _, args := range [][]string{{"inspect", "chat", "--check", "--json"}, {"ps", "--check", "--json"}} {
		if out := s.run(args...); !strings.Contains(out, `"reason": "connection_requires_version_3"`) || strings.Contains(out, "rewrite") {
			t.Fatal(args, out)
		}
	}
	write(t, path, host)
	env := filepath.Join(dir, "agent.env")
	write(t, env, "UNUSED=fixture\n")
	if err := os.Chmod(env, 0644); err != nil {
		t.Fatal(err)
	}
	if r := s.task("chat", body, false); r.Error != "connection_unsafe" || r.ProcessID != "" {
		t.Fatal(r)
	}
	if err := os.Chmod(env, 0600); err != nil {
		t.Fatal(err)
	}
	if r := s.task("chat", body, false); r.Error != "driver_failed" || r.ProcessID == "" {
		t.Fatal(r)
	}
	if hits, err := os.ReadFile(filepath.Join(dir, "hits")); err != nil || string(hits) != "hit\n" {
		t.Fatal("retried a failed engine call")
	}
	s.checkPrivate()
}
