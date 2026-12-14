package driver

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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
		providers := slices.Clone(profile.Providers)
		if len(providers) == 0 {
			providers = []Provider{{Name: "codex", Account: "main"}}
		}
		providers[0].Model = model
		profile.Providers = providers
		accounts := map[string]account{"main": {Driver: profile.Driver, Executable: profile.Executable, ConfigDir: profile.ConfigDir}}
		data, err := yaml.Marshal(map[string]any{"version": 2, "accounts": accounts, "connections": map[string]connection{alias: profile}})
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
	dual.Providers = []Provider{{Name: "codex", Account: "main", Model: model}, {Name: "claude", Account: "main", Model: "anthropic/claude-test"}}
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
	dual.Providers[1].Model = "anthropic/claude-other"
	if resolve(home, "app", model, "primary", dual) != original || EnginePermitted(home, c.Actor, builder, "claude", key) {
		t.Fatal("a stale login kept access or the original workspace moved")
	}
	if resolve(home, "app", model, "primary", c) != original || EnginePermitted(home, c.Actor, builder, "claude", key) {
		t.Fatal("revocation failed")
	}
	base := resolve(home, "app", "openai/model", "primary", c)
	if runtime.GOOS == "darwin" {
		profile := c
		profile.Development = map[string]shell.Checkout{"app": {Root: home, Branch: "feature/example"}}
		shared := resolve(home, "app", "openai/model", "primary", profile)
		a := agent.Actor{Identity: profile.Identity, Role: profile.Role, Connection: "primary", Networks: profile.Networks, Agent: agent.Agentfile{Driver: profile.Driver, Model: "openai/model", MCP: profile.MCP}}
		names := DevelopmentProjects(home, "builder", a)
		authorized, ok := Shell(home, "builder", "app", strings.Repeat("a", 64), a)
		other, otherOK := Shell(home, "builder", "other", strings.Repeat("a", 64), a)
		if !ok || !otherOK || len(names) != 1 || names[0] != "app" || shared.Checkout.Root != "" || other.Checkout.Root != "" || authorized.Checkout.Root != home {
			t.Fatal("wrong project or workspace scope")
		}
	}
	if base != resolve(home, "app", "openai/model", "primary", c) {
		t.Fatal("same binding cannot resume")
	}
	actor, identity, role, login := c, c, c, c
	actor.Actor, identity.Identity, role.Role, login.ConfigDir = "other", "other", "other", t.TempDir()
	for key, other := range map[string]shell.Config{
		"actor":    resolve(home, "app", "openai/model", "primary", actor),
		"identity": resolve(home, "app", "openai/model", "primary", identity),
		"role":     resolve(home, "app", "openai/model", "primary", role),
		"login":    resolve(home, "app", "openai/model", "primary", login),
		"alias":    resolve(home, "app", "openai/model", "backup", c),
		"registry": resolve(t.TempDir(), "app", "openai/model", "primary", c),
		"project":  resolve(home, "other", "openai/model", "primary", c),
		"model":    resolve(home, "app", "openai/other", "primary", c),
	} {
		if other == base {
			t.Errorf("workspace crossed %s boundary", key)
		}
	}
}

// keyPin holds a fixed login and shell socket, so the saved-workspace key
// of this profile is the same on every host.
const keyPin = "/tmp/manager-key-pin"

func pinnedProfile(t *testing.T, providers string) string {
	t.Helper()
	if err := os.Mkdir(keyPin, 0700); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	// The key reads only the socket's path. Leave the socket file in place
	// so concurrent runs find it.
	if listener, err := net.Listen("unix", filepath.Join(keyPin, "docker.sock")); err == nil {
		listener.(*net.UnixListener).SetUnlinkOnClose(false)
		listener.Close()
	}
	home := t.TempDir()
	profile := `version: 2
accounts:
  main: {driver: docker-agent, executable: /bin/sh, config_dir: ` + keyPin + `}
connections:
  primary:
    actor: builder
    identity: team
    role: builder
    providers: ` + providers + `
    networks: [team]
    mcp: {manager: [shell]}
    shell: {persist: true, executable: /bin/sh, socket: ` + keyPin + `/docker.sock, image: "sha256:` + strings.Repeat("a", 64) + `"}
`
	if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(profile), 0600); err != nil {
		t.Fatal(err)
	}
	return home
}

// A saved workspace keeps its key when its profile is rewritten in the
// version 2 form. The values were computed with the version 1 file, with
// and without engines, before accounts and providers existed.
// Verifies: F1.20, S1.20.3.
func TestWorkspaceKeyPinned(t *testing.T) {
	a := agent.Actor{Identity: "team", Role: "builder", Connection: "primary", Networks: []string{"team"},
		Agent: agent.Agentfile{Driver: "docker-agent", Model: "openai/gpt-5", MCP: map[string][]string{"manager": {"shell"}}}}
	for _, providers := range []string{"[{name: codex, account: main, model: openai/gpt-5}]",
		"[{name: codex, account: main, model: openai/gpt-5}, {name: claude, account: main, model: anthropic/claude-test}]"} {
		home := pinnedProfile(t, providers)
		for scope, want := range map[string]string{"": "ec492a41331d7a9823bdc981a03e9e3297c32b1f5b60e0ff80877f17b1bec4c0", strings.Repeat("a", 64): "556a34beca7481d22ba64bd24d1883dba772738164a62bc96b50ba15d4242265"} {
			key, err := hex.DecodeString(want)
			if err != nil || len(key) != sha256.Size {
				t.Fatal("malformed pin", want)
			}
			config, ok := Shell(home, "builder", "app", scope, a)
			pinned := shell.Config{Persist: true, Executable: "/bin/sh", Socket: keyPin + "/docker.sock", Image: "sha256:" + strings.Repeat("a", 64)}
			if !ok || config != pinned.Bind(home, [sha256.Size]byte(key)) {
				t.Fatalf("workspace key moved: %+v", config)
			}
		}
	}
}
