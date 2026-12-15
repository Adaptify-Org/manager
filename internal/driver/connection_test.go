package driver

import (
	"cmp"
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

// Only the version 3 form is read, and a file in an earlier form is refused
// with a code that names the remedy. A connection lists known accounts,
// each declaring its provider, or takes the file's default list, and the
// Actor's own model needs an approved account of its provider.
// Verifies: F1.10, S1.20.3.
func TestConnectionForm(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	exe := filepath.Join(dir, "docker-agent")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	accounts := fmt.Sprintf("accounts:\n  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}\n  other: {provider: anthropic, driver: docker-agent, executable: %[1]q, config_dir: %[2]q}\n", exe, dir)
	one := func(owner, list string) string {
		return "version: 3\n" + accounts + "connections:\n  one: {actor: " + owner + ", identity: team, role: builder" + list + "}\n"
	}
	for _, test := range []struct{ code, reason, body string }{
		{"", "", one("one", ", accounts: [main]")},
		{"", "", one("one", ", accounts: [other, main]")},
		{"", "", "default_accounts: [other, main]\n" + one("one", "")},
		{"", "", "default_accounts: [other]\n" + one("one", ", accounts: [main]")},
		{"connection_requires_version_3", "", fmt.Sprintf("version: 1\nconnections:\n  one: {actor: one, identity: team, role: builder, driver: docker-agent, model: openai/gpt-5, executable: %q, config_dir: %q}\n", exe, dir)},
		{"connection_requires_version_3", "", fmt.Sprintf("version: 2\naccounts:\n  main: {driver: docker-agent, executable: %q, config_dir: %q}\nconnections:\n  one: {actor: one, identity: team, role: builder, providers: [{name: codex, account: main, model: openai/gpt-5}]}\n", exe, dir)},
		{"connection_invalid", "format", one("one", ", providers: [{name: codex, account: main, model: openai/gpt-5}]")},
		{"account_unknown", "", one("one", ", accounts: [missing]")},
		{"connection_invalid", "account", one("one", "")},
		{"connection_invalid", "account", one("one", ", accounts: []")},
		{"connection_invalid", "account", one("one", ", accounts: [main, main]")},
		{"connection_invalid", "account", one("one", ", accounts: [Main]")},
		{"connection_invalid", "provider", strings.Replace(one("one", ", accounts: [main]"), "provider: openai, ", "", 1)},
		{"connection_invalid", "provider", strings.Replace(one("one", ", accounts: [main]"), "provider: openai", "provider: OpenAI", 1)},
		{"connection_invalid", "provider", strings.Replace(one("one", ", accounts: [main, other]"), "provider: anthropic, driver: docker-agent", "provider: openai, driver: claude", 1)},
		{"connection_denied", "model", one("one", ", accounts: [other]")},
		// Another Actor's connection is refused before anything in it is read.
		{"connection_denied", "unmatched", one("two", ", accounts: [missing]")},
		{"connection_denied", "unmatched", one("two", ", accounts: [main]")},
		{"connection_denied", "unmatched", one("two", "")},
		// The file may take connectionsLimit, padded here by a comment,
		// and no more.
		{"", "", padded(one("one", ", accounts: [main]"), connectionsLimit)},
		{"connection_too_large", "", padded(one("one", ", accounts: [main]"), connectionsLimit+1)},
	} {
		if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(test.body), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := load(home, "one", builder("one"))
		if got := fmt.Sprint(err); test.code == "" && err != nil || test.code != "" && got != test.code || test.reason != "" && CauseOf(err).Reason != test.reason {
			t.Errorf("want %q %q, got %v%s", test.code, test.reason, err, CauseOf(err).Text())
		}
	}
}

// padded ends a connections file with a comment so it takes size bytes.
func padded(body string, size int) string {
	return body + "#" + strings.Repeat("x", size-len(body)-2) + "\n"
}

// Editing an account's executable, login folder or env file ends the
// remembered approvals and resident attach of every connection on it. An
// approval holds one account and one model. Adding an account to a
// connection keeps its approvals and ends its resident attach.
// Verifies: S1.20.3, F1.10.
func TestAccountBinding(t *testing.T) {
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
	set := func(exe, login, extra string) {
		t.Helper()
		body := fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
  spare: {provider: anthropic, driver: docker-agent, executable: %q, config_dir: %q}
connections:
  one: {actor: one, identity: team, role: builder, accounts: [main%s]}
  two: {actor: two, identity: team, role: builder, accounts: [main]}
`, exe, login, exe, second, extra)
		if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	set(exe, login, "")
	const model = "openai/gpt-5"
	type grant struct{ actor, approval, resident string }
	var grants []grant
	for _, actor := range []string{"one", "two"} {
		c, err := load(home, actor, builder(actor))
		if err != nil {
			t.Fatal(err)
		}
		approval, err := c.accountKey("main", model)
		resident := ResidentBinding(home, actor, builder(actor), nil)
		if err != nil || approval == "" || resident == "" {
			t.Fatal("missing binding", err)
		}
		if AccountPermitted(home, actor, builder(actor), "main", "openai/gpt-5-mini", approval) {
			t.Fatal("an approval crossed models")
		}
		grants = append(grants, grant{actor, approval, resident})
	}
	env := filepath.Join(login, "agent.env")
	for change, apply := range map[string]func(){
		"executable": func() { set(other, login, "") },
		"login":      func() { set(exe, second, "") },
		"env file": func() {
			if err := os.WriteFile(env, []byte("UNUSED=fixture\n"), 0600); err != nil {
				t.Fatal(err)
			}
		},
		"account": func() { set(exe, login, ", spare") },
	} {
		set(exe, login, "")
		_ = os.Remove(env)
		for _, g := range grants {
			if !AccountPermitted(home, g.actor, builder(g.actor), "main", model, g.approval) || ResidentBinding(home, g.actor, builder(g.actor), nil) != g.resident {
				t.Fatal("unchanged profile lost its binding", g.actor)
			}
		}
		apply()
		for _, g := range grants {
			approved, attached := change == "account", change == "account" && g.actor == "two"
			if !Permits(home, g.actor, builder(g.actor)) {
				t.Fatalf("%s edit refused the profile of %s", change, g.actor)
			}
			if AccountPermitted(home, g.actor, builder(g.actor), "main", model, g.approval) != approved ||
				(ResidentBinding(home, g.actor, builder(g.actor), nil) == g.resident) != attached {
				t.Errorf("%s edit: binding of %s", change, g.actor)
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
		body := fmt.Sprintf("version: 3\naccounts:\n  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}\n"+
			"connections:\n  one: {actor: one, identity: team, role: builder, accounts: [main]%s}\n", exe, login, grants)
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
		body := fmt.Sprintf("version: 3\naccounts:\n  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}\n"+
			"connections:\n  one: {actor: one, identity: team, role: builder, accounts: [main], "+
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

// One connection may list a Docker Agent account and a Claude CLI account.
// A task's model picks the account of its provider and runs on it alone,
// every account keeps to its own engine's rules, every model finds the same
// saved workspace and lock, an approval stays with its account and model,
// and the Actor is never kept online. An account never serves another
// provider's model, even when its env file holds that provider's key.
// Verifies: F1.10, F1.20, S1.20.3.
func TestModelAccounts(t *testing.T) {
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
	form := func(list string) string {
		return fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
  cli: {provider: anthropic, driver: claude, executable: %q, config_dir: %q}
connections:
  primary: {actor: builder, identity: team, role: builder, accounts: %s, networks: [team], mcp: {manager: [shell]}, shell: {persist: true, executable: /bin/sh, socket: %q, image: "sha256:%s"}}
`, agentExe, agentDir, claudeExe, claudeDir, list, socket, strings.Repeat("a", 64))
	}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	actor := func(model string) agent.Actor {
		return agent.Actor{Identity: "team", Role: "builder", Connection: "primary", Networks: []string{"team"},
			Agent: agent.Agentfile{Driver: "docker-agent", Model: model, MCP: map[string][]string{"manager": {"shell"}}}}
	}
	const both, gpt, claude = "[main, cli]", "openai/gpt-5", "anthropic/claude-test"
	a := actor(gpt)

	// Both accounts, and each alone, find the same save. Its lock is the
	// save's own file, so they also share one writer.
	workspace := func(list string, a agent.Actor) [2]shell.Config {
		t.Helper()
		write(form(list))
		shared, ok := Shell(home, "builder", "app", "", a)
		instance, scoped := Shell(home, "builder", "app", strings.Repeat("a", 64), a)
		if !ok || !scoped || !shared.Persist || shared.Equal(instance) {
			t.Fatal("missing persistent workspace", list)
		}
		return [2]shell.Config{shared, instance}
	}
	saved := workspace(both, a)
	alone := workspace("[main]", a)
	cli := workspace("[cli]", actor(claude))
	if !slices.EqualFunc(alone[:], saved[:], shell.Config.Equal) || !slices.EqualFunc(cli[:], saved[:], shell.Config.Equal) {
		t.Fatal("the account moved the saved workspace")
	}

	// Each task runs on the account of its model's provider and keeps the
	// connection's binding. No model runs on the Actor's own model alone.
	write(form(both))
	approved, err := load(home, "builder", a)
	if err != nil {
		t.Fatal(err)
	}
	if got := Accounts(home, "builder", a); !slices.Equal(got, []Account{{"main", "openai", true}, {"cli", "anthropic", false}}) {
		t.Fatal(got)
	}
	prepare := func(model, account string) (*Task, error) {
		return Prepare(t.Context(), home, "builder", a, "brief", json.RawMessage(`{"prompt":"hi"}`), nil, 0, model, account)
	}
	keys := map[string]string{}
	for model, want := range map[string][4]string{
		gpt:    {"main", "docker-agent", agentExe, agentDir},
		claude: {"cli", "claude", claudeExe, claudeDir},
		"":     {"main", "docker-agent", agentExe, agentDir},
	} {
		task, err := prepare(model, "")
		if err != nil {
			t.Fatal(err)
		}
		login := task.login()
		if [4]string{task.Account, login.Driver, login.Executable, login.ConfigDir} != want || task.Binding() != approved.binding() ||
			task.Model() != cmp.Or(model, gpt) {
			t.Fatal(model, "ran on another account or left the connection's binding")
		}
		keys[model] = task.AccountBinding
	}
	if keys[""] != keys[gpt] {
		t.Fatal("the Actor's own model took another approval")
	}
	// A model no approved account serves, an account on another provider
	// and an account the connection does not list are one refusal.
	for _, k := range [][2]string{{"google/gemini-test", ""}, {claude, "main"}, {gpt, "cli"}, {gpt, "missing"}} {
		if _, err := prepare(k[0], k[1]); fmt.Sprint(err)+CauseOf(err).Text() != "model_unavailable cause=no_account" {
			t.Fatal(k, err)
		}
	}
	// An approval remembered on one account and model does not apply to the other.
	if keys[gpt] == keys[claude] || AccountPermitted(home, "builder", a, "cli", claude, keys[gpt]) ||
		!AccountPermitted(home, "builder", a, "main", gpt, keys[gpt]) || !AccountPermitted(home, "builder", a, "cli", claude, keys[claude]) {
		t.Fatal("an approval crossed accounts")
	}
	// Replacing one account's executable ends that account's grants alone.
	if err := os.WriteFile(claudeExe, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if AccountPermitted(home, "builder", a, "cli", claude, keys[claude]) || !AccountPermitted(home, "builder", a, "main", gpt, keys[gpt]) {
		t.Fatal("a replaced executable moved the wrong grants")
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
	write(form("[main]"))
	if StayOnline(home, "builder", a) != nil {
		t.Fatal("one Docker Agent account cannot stay online")
	}

	// An openai account's env file may hold an Anthropic key, but the
	// account serves openai models alone.
	env := filepath.Join(agentDir, "agent.env")
	if err := os.WriteFile(env, []byte("ANTHROPIC_API_KEY=fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := prepare(claude, ""); fmt.Sprint(err)+CauseOf(err).Text() != "model_unavailable cause=no_account" {
		t.Fatal("an openai account ran an anthropic/ model", err)
	}
	if _, err := prepare(claude, "main"); fmt.Sprint(err) != "model_unavailable" {
		t.Fatal("a request moved a model to another provider's account", err)
	}

	// Each account keeps to its own engine's rules when it is not the default.
	write(strings.Replace(form(both), "provider: anthropic, driver: claude", "provider: openai, driver: claude", 1))
	if _, err := load(home, "builder", a); fmt.Sprint(err) != "connection_invalid" {
		t.Fatal("a claude account declared another provider", err)
	}
	write(form(both))
	if err := os.Chmod(claudeDir, 0770); err != nil {
		t.Fatal(err)
	}
	if _, err := load(home, "builder", a); fmt.Sprint(err) != "connection_unsafe" {
		t.Fatal("a shared login folder was accepted", err)
	}
	if err := os.Chmod(claudeDir, 0700); err != nil {
		t.Fatal(err)
	}
	write(form("[cli, main]"))
	if err := os.Chmod(env, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := load(home, "builder", actor(claude)); fmt.Sprint(err) != "connection_unsafe" {
		t.Fatal("an open env file was accepted", err)
	}
}
