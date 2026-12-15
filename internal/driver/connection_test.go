package driver

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"manager/agent"
	"manager/internal/shell"
)

func builder(connection string) agent.Actor {
	return agent.Actor{Identity: "team", Role: "builder", Connection: connection,
		Agent: agent.Agentfile{Driver: "docker-agent", Model: "openai/gpt-5"}}
}

// Only the version 2 form is read. A provider names a known account, and
// the providers of one connection may name several accounts.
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
		{"", one("one", ", providers: [{name: codex, account: main, model: openai/gpt-5}, {name: claude, account: other, model: anthropic/claude-test}]")},
		{"connection_invalid", one("one", "")},
		{"connection_invalid", one("one", ", providers: [{name: codex, account: main}]")},
		// Another Actor's connection is refused before anything in it is read.
		{"connection_denied", one("two", ", providers: [{name: codex, account: missing, model: openai/gpt-5}]")},
		{"connection_denied", one("two", ", providers: [{name: codex, account: main, model: openai/gpt-5}, {name: claude, account: other, model: anthropic/claude-test}]")},
		{"connection_denied", one("two", "")},
		// The file may take connectionsLimit, padded here by a comment,
		// and no more.
		{"", padded(one("one", ", providers: [{name: codex, account: main, model: openai/gpt-5}]"), connectionsLimit)},
		{"connection_too_large", padded(one("one", ", providers: [{name: codex, account: main, model: openai/gpt-5}]"), connectionsLimit+1)},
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

// padded ends a connections file with a comment so it takes size bytes.
func padded(body string, size int) string {
	return body + "#" + strings.Repeat("x", size-len(body)-2) + "\n"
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

// A read folder is absolute, plain, not / and holds no colon or line
// break, and one grant names at most 8. None is, holds or lies inside a
// login folder, the Manager home, any project in it, a repository root or
// the grant's own toolchain and dependency folders. A folder that is
// missing still loads.
// Verifies: S1.21.3, F1.8.
func TestReadFoldersApart(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("development checkouts need macOS")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager := filepath.Join(base, "manager")
	home, other := filepath.Join(manager, "p-0123456789abcdef"), filepath.Join(manager, "p-fedcba9876543210")
	login, work, exe := filepath.Join(base, "login"), filepath.Join(base, "work"), filepath.Join(base, "docker-agent")
	for _, dir := range []string{home, other, login, work} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(base, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	extra := ""
	check := func(read []string, want string) {
		t.Helper()
		var quoted []string
		for _, path := range read {
			quoted = append(quoted, fmt.Sprintf("%q", path))
		}
		body := fmt.Sprintf("version: 2\naccounts:\n  main: {driver: docker-agent, executable: %q, config_dir: %q}\n"+
			"connections:\n  one: {actor: one, identity: team, role: builder, providers: [{name: codex, account: main, model: openai/gpt-5}], "+
			"mcp: {manager: [shell]}, shell: {persist: true, executable: %q, socket: %q, image: \"sha256:%s\"}, "+
			"development: {app: {root: %q, branch: main%s, read: [%s]}}}\n",
			exe, login, exe, filepath.Join(base, "s"), strings.Repeat("a", 64), work, extra, strings.Join(quoted, ", "))
		if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := load(home, "one", builder("one")); fmt.Sprint(err) != want && !(want == "" && err == nil) {
			t.Errorf("%q: want %q, got %v", read, want, err)
		}
	}
	skills := filepath.Join(base, "skills")
	for path, want := range map[string]string{
		skills: "", filepath.Join(base, "missing", "skills"): "",
		login: "connection_unsafe", filepath.Join(login, "skills"): "connection_unsafe", base: "connection_unsafe",
		manager: "connection_unsafe", home: "connection_unsafe", filepath.Join(home, "workspaces"): "connection_unsafe",
		filepath.Join(other, "skills"): "connection_unsafe",
		work:                           "connection_unsafe", filepath.Join(work, "skills"): "connection_unsafe",
		"skills": "connection_invalid", "/": "connection_invalid", skills + "/": "connection_invalid",
		filepath.Join(base, "x") + "/../skills": "connection_invalid", skills + ":x": "connection_invalid", skills + "\nx": "connection_invalid",
	} {
		check([]string{path}, want)
	}
	// No count bounds the folders a grant names.
	var many []string
	for i := range 40 {
		many = append(many, filepath.Join(skills, fmt.Sprint(i)))
	}
	check(many, "")
	// Nor is one, holds one or lies inside one of the grant's own
	// toolchain and dependency folders, in any case.
	tools, goRoot, modules := filepath.Join(base, "tools"), filepath.Join(base, "tools", "go"), filepath.Join(base, "tools", "mod")
	for _, dir := range []string{goRoot, modules} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	extra = fmt.Sprintf(", go: %q, modules: %q", goRoot, modules)
	for path, want := range map[string]string{
		skills: "", tools + "-skills": "", filepath.Join(tools, "skills"): "",
		modules: "connection_invalid", filepath.Join(modules, "cache", "vcs"): "connection_invalid", tools: "connection_invalid",
		filepath.Join(goRoot, "src"): "connection_invalid", strings.ToUpper(filepath.Join(modules, "cache")): "connection_invalid",
	} {
		check([]string{path}, want)
	}
}

// One connection may list a provider on a Docker Agent account and one on a
// Claude CLI account. A turn runs on its provider's account alone, every
// account keeps to its own engine's rules, both providers find the same
// saved workspace and lock, an approval stays with its provider and the
// Actor is never kept online.
// Verifies: F1.10, F1.20, S1.20.3.
func TestProviderAccounts(t *testing.T) {
	// Keep the socket path below the macOS Unix socket length limit.
	dir, err := os.MkdirTemp("/tmp", "mgr-accounts-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "docker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, agentDir, claudeDir := filepath.Join(base, "home"), filepath.Join(base, "agent"), filepath.Join(base, "claude")
	for _, path := range []string{home, agentDir, claudeDir} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Either engine leaves a mark in its login folder if it ever starts.
	agentExe, claudeExe := filepath.Join(agentDir, "docker-agent"), filepath.Join(claudeDir, "claude")
	for _, path := range []string{agentExe, claudeExe} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\ntouch \"$DOCKER_AGENT_DATA_DIR$CLAUDE_CONFIG_DIR/started\"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	set := func(providers string) {
		t.Helper()
		body := fmt.Sprintf(`version: 2
accounts:
  main: {driver: docker-agent, executable: %q, config_dir: %q}
  cli: {driver: claude, executable: %q, config_dir: %q}
connections:
  primary: {actor: builder, identity: team, role: builder, providers: %s, networks: [team], mcp: {manager: [shell]}, shell: {persist: true, executable: /bin/sh, socket: %q, image: "sha256:%s"}}
`, agentExe, agentDir, claudeExe, claudeDir, providers, socket, strings.Repeat("a", 64))
		if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	actor := func(model string) agent.Actor {
		return agent.Actor{Identity: "team", Role: "builder", Connection: "primary", Networks: []string{"team"},
			Agent: agent.Agentfile{Driver: "docker-agent", Model: model, MCP: map[string][]string{"manager": {"shell"}}}}
	}
	const both = "[{name: codex, account: main, model: openai/gpt-5}, {name: claude, account: cli, model: anthropic/claude-test}]"
	a := actor("openai/gpt-5")

	// Both providers, and each alone, find the same save. Its lock is the
	// save's own file, so they also share one writer.
	workspace := func(providers string, a agent.Actor) [2]shell.Config {
		t.Helper()
		set(providers)
		shared, ok := Shell(home, "builder", "app", "", a)
		runner, scoped := Shell(home, "builder", "app", strings.Repeat("a", 64), a)
		if !ok || !scoped || !shared.Persist || shared.Equal(runner) {
			t.Fatal("missing persistent workspace", providers)
		}
		return [2]shell.Config{shared, runner}
	}
	saved := workspace(both, a)
	codex := workspace("[{name: codex, account: main, model: openai/gpt-5}]", a)
	claude := workspace("[{name: claude, account: cli, model: anthropic/claude-test}]", actor("anthropic/claude-test"))
	if !slices.EqualFunc(codex[:], saved[:], shell.Config.Equal) || !slices.EqualFunc(claude[:], saved[:], shell.Config.Equal) {
		t.Fatal("the account moved the saved workspace")
	}

	// Each turn runs on its provider's account and keeps the connection's binding.
	set(both)
	approved, err := load(home, "builder", a)
	if err != nil {
		t.Fatal(err)
	}
	if got := Providers(home, "builder", a); len(got) != 2 || got[1] != (Provider{Name: "claude", Account: "cli", Model: "anthropic/claude-test"}) {
		t.Fatal(got)
	}
	keys := map[string]string{}
	for engine, want := range map[string][4]string{
		"codex":  {"main", "docker-agent", agentExe, agentDir},
		"claude": {"cli", "claude", claudeExe, claudeDir},
	} {
		task, err := Prepare(t.Context(), home, "builder", a, "brief", json.RawMessage(`{"prompt":"hi"}`), nil, 0, engine)
		if err != nil {
			t.Fatal(err)
		}
		login := task.login()
		if [4]string{task.Account(), login.Driver, login.Executable, login.ConfigDir} != want || task.Binding() != approved.binding() {
			t.Fatal(engine, "ran on another account or left the connection's binding")
		}
		keys[engine] = task.EngineBinding
	}
	// An approval remembered on one provider does not apply to the other.
	if keys["codex"] == keys["claude"] || EnginePermitted(home, "builder", a, "claude", keys["codex"]) ||
		!EnginePermitted(home, "builder", a, "codex", keys["codex"]) || !EnginePermitted(home, "builder", a, "claude", keys["claude"]) {
		t.Fatal("an approval crossed providers")
	}
	// Replacing either account's executable ends the grants of the connection.
	if err := os.WriteFile(claudeExe, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if EnginePermitted(home, "builder", a, "claude", keys["claude"]) || EnginePermitted(home, "builder", a, "codex", keys["codex"]) {
		t.Fatal("a replaced executable kept its grants")
	}

	// The Actor never stays online, and no engine started.
	if err := StayOnline(home, "builder", a); err == nil || !strings.Contains(err.Error(), "several accounts") {
		t.Fatal("several accounts allowed an online Agent", err)
	}
	if _, err := Launch(t.Context(), home, "builder", a, MCP{}); fmt.Sprint(err) != "resident_unsupported" {
		t.Fatal(err)
	}
	for _, path := range []string{agentDir, claudeDir} {
		if _, err := os.Stat(filepath.Join(path, "started")); err == nil {
			t.Fatal("an engine started")
		}
	}
	set("[{name: codex, account: main, model: openai/gpt-5}]")
	if StayOnline(home, "builder", a) != nil {
		t.Fatal("one Docker Agent account cannot stay online")
	}

	// Each account keeps to its own engine's rules when it is not the default.
	set("[{name: codex, account: main, model: openai/gpt-5}, {name: claude, account: cli, model: openai/other}]")
	if _, err := load(home, "builder", a); fmt.Sprint(err) != "connection_invalid" {
		t.Fatal("a claude account ran another model maker", err)
	}
	set(both)
	if err := os.Chmod(claudeDir, 0770); err != nil {
		t.Fatal(err)
	}
	if _, err := load(home, "builder", a); fmt.Sprint(err) != "connection_unsafe" {
		t.Fatal("a shared login folder was accepted", err)
	}
	if err := os.Chmod(claudeDir, 0700); err != nil {
		t.Fatal(err)
	}
	set("[{name: claude, account: cli, model: anthropic/claude-test}, {name: codex, account: main, model: openai/gpt-5}]")
	env := filepath.Join(agentDir, "agent.env")
	if err := os.WriteFile(env, []byte("UNUSED=fixture\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := load(home, "builder", actor("anthropic/claude-test")); fmt.Sprint(err) != "connection_unsafe" {
		t.Fatal("an open env file was accepted", err)
	}
}
