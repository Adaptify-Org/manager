package driver

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"manager/agent"
	"manager/internal/shell"
)

// The same application project can use several Actors and private logins.
// Only the same binding in the same registry may recover a prior save.
// Verifies: F1.20, F1.21, S1.20.3.
func TestWorkspaceScope(t *testing.T) {
	// Keep the socket path below the macOS Unix socket length limit.
	dir, err := os.MkdirTemp("/tmp", "mgr-scope-")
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
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := connection{
		Actor: "builder", Role: "builder", Identity: "team", Driver: "docker-agent",
		Executable: "/bin/sh", ConfigDir: dir, Networks: []string{"team"},
		MCP:   map[string][]string{"manager": {"shell"}},
		Shell: &shell.Config{Persist: true, Executable: "/bin/sh", Socket: socket, Image: "sha256:" + strings.Repeat("a", 64)},
	}
	resolve := func(registry, project, model, alias string, profile connection) shell.Config {
		t.Helper()
		profile.Model = model
		data, err := yaml.Marshal(map[string]any{"version": 1, "connections": map[string]connection{alias: profile}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(registry, "connections.yaml"), data, 0600); err != nil {
			t.Fatal(err)
		}
		a := agent.Actor{
			Identity: profile.Identity, Role: profile.Role, Connection: alias, Networks: profile.Networks,
			Agent: agent.Agentfile{Driver: profile.Driver, Model: model, MCP: profile.MCP},
		}
		config, ok := Shell(registry, profile.Actor, project, "", a)
		if !ok || !config.Persist {
			t.Fatal("missing persistent workspace binding")
		}
		runner, ok := Shell(registry, profile.Actor, project, strings.Repeat("a", 64), a)
		if !ok || runner == config {
			t.Fatal("runner inherited the shared workspace")
		}
		return config
	}
	const model = "openai/gpt-5"
	original := resolve(home, "app", model, "primary", c)
	dual := c
	dual.Engines = map[string]engineGrant{"codex": {Model: model, Share: true}, "claude": {Model: "anthropic/claude-test", Share: true}}
	if resolve(home, "app", model, "primary", dual) != original {
		t.Fatal("adding the engine reset existing files")
	}
	builder := agent.Actor{Identity: c.Identity, Role: c.Role, Connection: "primary",
		Networks: c.Networks, Agent: agent.Agentfile{Driver: c.Driver, Model: model, MCP: c.MCP}}
	approved, err := load(home, c.Actor, builder)
	if err != nil {
		t.Fatal(err)
	}
	key, err := approved.engineKey("claude")
	if err != nil || key == "" || !EnginePermitted(home, c.Actor, builder, "claude", key) {
		t.Fatal("approved engine unavailable", err)
	}
	dual.Engines["claude"] = engineGrant{Model: "anthropic/claude-other", Share: true}
	if resolve(home, "app", model, "primary", dual) != original || EnginePermitted(home, c.Actor, builder, "claude", key) {
		t.Fatal("a stale login kept access or the original workspace moved")
	}
	if resolve(home, "app", model, "primary", c) != original || EnginePermitted(home, c.Actor, builder, "claude", key) {
		t.Fatal("revocation failed")
	}
	base := resolve(home, "app", "model", "primary", c)
	if runtime.GOOS == "darwin" {
		profile := c
		profile.Development = map[string]shell.Checkout{"app": {Root: home, Branch: "feature/example"}}
		shared := resolve(home, "app", "model", "primary", profile)
		a := agent.Actor{Identity: profile.Identity, Role: profile.Role, Connection: "primary", Networks: profile.Networks, Agent: agent.Agentfile{Driver: profile.Driver, Model: "model", MCP: profile.MCP}}
		names := DevelopmentProjects(home, "builder", a)
		authorized, ok := Shell(home, "builder", "app", strings.Repeat("a", 64), a)
		other, otherOK := Shell(home, "builder", "other", strings.Repeat("a", 64), a)
		if !ok || !otherOK || len(names) != 1 || names[0] != "app" || shared.Checkout.Root != "" || other.Checkout.Root != "" || authorized.Checkout.Root != home {
			t.Fatal("wrong project or workspace scope")
		}
	}
	if base != resolve(home, "app", "model", "primary", c) {
		t.Fatal("same binding cannot resume")
	}
	actor, identity, role, login := c, c, c, c
	actor.Actor, identity.Identity, role.Role, login.ConfigDir = "other", "other", "other", t.TempDir()
	for key, other := range map[string]shell.Config{
		"actor":    resolve(home, "app", "model", "primary", actor),
		"identity": resolve(home, "app", "model", "primary", identity),
		"role":     resolve(home, "app", "model", "primary", role),
		"login":    resolve(home, "app", "model", "primary", login),
		"alias":    resolve(home, "app", "model", "backup", c),
		"registry": resolve(t.TempDir(), "app", "model", "primary", c),
		"project":  resolve(home, "other", "model", "primary", c),
		"model":    resolve(home, "app", "other", "primary", c),
	} {
		if other == base {
			t.Errorf("workspace crossed %s boundary", key)
		}
	}
}
