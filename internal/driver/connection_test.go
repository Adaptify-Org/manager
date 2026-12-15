package driver

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"manager/agent"
)

func builder(connection string) agent.Actor {
	return agent.Actor{Identity: "team", Role: "builder", Connection: connection,
		Agent: agent.Agentfile{Driver: "docker-agent", Model: "openai/gpt-5"}}
}

// Only the version 2 form is read. A provider names a known account, and
// all providers of one connection name the same account.
// Verifies: F1.10, S1.20.3.
func TestConnectionForm(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	exe := filepath.Join(dir, "docker-agent")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	accounts := fmt.Sprintf("accounts:\n  main: {driver: docker-agent, executable: %q, config_dir: %q}\n  other: {driver: docker-agent, executable: %q, config_dir: %q}\n", exe, dir, exe, dir)
	one := func(owner, providers string) string {
		return "version: 2\n" + accounts + "connections:\n  one: {actor: " + owner + ", identity: team, role: builder" + providers + "}\n"
	}
	for _, test := range []struct{ code, body string }{
		{"", one("one", ", providers: [{name: codex, account: main, model: openai/gpt-5}]")},
		{"connection_requires_version_2", fmt.Sprintf("version: 1\nconnections:\n  one: {actor: one, identity: team, role: builder, driver: docker-agent, model: openai/gpt-5, executable: %q, config_dir: %q}\n", exe, dir)},
		{"account_unknown", one("one", ", providers: [{name: codex, account: missing, model: openai/gpt-5}]")},
		{"mixed_accounts_unsupported", one("one", ", providers: [{name: codex, account: main, model: openai/gpt-5}, {name: claude, account: other, model: anthropic/claude-test}]")},
		{"connection_invalid", one("one", "")},
		{"connection_invalid", one("one", ", providers: [{name: codex, account: main}]")},
		// Another Actor's connection is refused before anything in it is read.
		{"connection_denied", one("two", ", providers: [{name: codex, account: missing, model: openai/gpt-5}]")},
		{"connection_denied", one("two", ", providers: [{name: codex, account: main, model: openai/gpt-5}, {name: claude, account: other, model: anthropic/claude-test}]")},
		{"connection_denied", one("two", "")},
	} {
		code, body := test.code, test.body
		if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := load(home, "one", builder("one"))
		if got := fmt.Sprint(err); code == "" && err != nil || code != "" && got != code {
			t.Errorf("want %q, got %v", code, err)
		}
	}
}

// Editing an account's executable, login folder or env file ends the
// remembered approvals and resident attach of every connection on it.
// Editing a provider's model ends those of its connection.
// Verifies: S1.20.3, F1.10.
func TestProviderBinding(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	exe, other := filepath.Join(dir, "docker-agent"), filepath.Join(dir, "other-agent")
	login, second := filepath.Join(dir, "login"), filepath.Join(dir, "second")
	for _, path := range []string{exe, other} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{login, second} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	set := func(exe, login, model string) {
		t.Helper()
		body := fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
connections:
  one: {actor: one, identity: team, role: builder, providers: [{name: codex, account: main, model: openai/gpt-5}, {name: claude, account: main, model: %s}]}
  two: {actor: two, identity: team, role: builder, providers: [{name: codex, account: main, model: openai/gpt-5}]}
`, exe, login, model)
		if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	set(exe, login, "anthropic/claude-test")
	type grant struct{ actor, engine, approval, resident string }
	var grants []grant
	for actor, engine := range map[string]string{"one": "claude", "two": "codex"} {
		c, err := load(home, actor, builder(actor))
		if err != nil {
			t.Fatal(err)
		}
		approval, err := c.engineKey(engine)
		resident := ResidentBinding(home, actor, builder(actor), nil)
		if err != nil || approval == "" || resident == "" {
			t.Fatal("missing binding", err)
		}
		grants = append(grants, grant{actor, engine, approval, resident})
	}
	env := filepath.Join(login, "agent.env")
	for change, apply := range map[string]func(){
		"executable": func() { set(other, login, "anthropic/claude-test") },
		"login":      func() { set(exe, second, "anthropic/claude-test") },
		"env file": func() {
			if err := os.WriteFile(env, []byte("UNUSED=fixture\n"), 0600); err != nil {
				t.Fatal(err)
			}
		},
		"model": func() { set(exe, login, "anthropic/claude-other") },
	} {
		set(exe, login, "anthropic/claude-test")
		_ = os.Remove(env)
		for _, g := range grants {
			if !EnginePermitted(home, g.actor, builder(g.actor), g.engine, g.approval) || ResidentBinding(home, g.actor, builder(g.actor), nil) != g.resident {
				t.Fatal("unchanged profile lost its binding", g.actor)
			}
		}
		apply()
		for _, g := range grants {
			kept := change == "model" && g.actor == "two"
			if !Permits(home, g.actor, builder(g.actor)) {
				t.Fatalf("%s edit refused the profile of %s", change, g.actor)
			}
			if EnginePermitted(home, g.actor, builder(g.actor), g.engine, g.approval) != kept ||
				(ResidentBinding(home, g.actor, builder(g.actor), nil) == g.resident) != kept {
				t.Errorf("%s edit: binding of %s kept %t", change, g.actor, !kept)
			}
		}
	}
}

// A path granted to commands never meets a login folder or the Manager
// home: equal to one, inside one or holding one, it refuses the connection.
// Verifies: F1.8.
func TestGrantsApart(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, login, work, exe := filepath.Join(base, "home"), filepath.Join(base, "login"), filepath.Join(base, "work"), filepath.Join(base, "docker-agent")
	for _, dir := range []string{home, login, work} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(login, alias); err != nil {
		t.Fatal(err)
	}
	check := func(grants, want string) {
		t.Helper()
		body := fmt.Sprintf("version: 2\naccounts:\n  main: {driver: docker-agent, executable: %q, config_dir: %q}\n"+
			"connections:\n  one: {actor: one, identity: team, role: builder, providers: [{name: codex, account: main, model: openai/gpt-5}]%s}\n", exe, login, grants)
		if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := load(home, "one", builder("one")); fmt.Sprint(err) != want && !(want == "" && err == nil) {
			t.Errorf("%s: want %q, got %v", grants, want, err)
		}
	}
	for root, want := range map[string]string{
		work: "", login: "connection_unsafe", filepath.Join(login, "later"): "connection_unsafe", base: "connection_unsafe",
		filepath.Join(home, "workspaces"): "connection_unsafe", filepath.Join(alias, "later"): "connection_unsafe",
	} {
		check(fmt.Sprintf(", volumes: {docs: {root: %q, files: [README.md]}}", root), want)
	}
	if runtime.GOOS != "darwin" {
		return
	}
	listener, err := net.Listen("unix", filepath.Join(base, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	shell := fmt.Sprintf(", mcp: {manager: [shell]}, shell: {persist: true, executable: %q, socket: %q, image: \"sha256:%s\"}", exe, filepath.Join(base, "s"), strings.Repeat("a", 64))
	for checkout, want := range map[string]string{
		fmt.Sprintf("{root: %q, branch: main}", work):                "",
		fmt.Sprintf("{root: %q, branch: main}", home):                "connection_unsafe",
		fmt.Sprintf("{root: %q, branch: main, go: %q}", work, login): "connection_unsafe",
	} {
		check(shell+", development: {app: "+checkout+"}", want)
	}
}
