package driver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manager/agent"
	"manager/internal/shell"
)

// Master gave pinnedConnection this encoded form, workspace key and inbox
// queue name. The approval keys and the tool binding hash the same
// encoded form with the account's files.
const (
	encodedMaster = `{"Accounts":["main"],"Development":{"app":{"Root":"/srv/repo","Branch":"main","Go":"","Modules":"","Node":"","Dependencies":""}},"Shell":{"Executable":"/bin/sh","Socket":"/srv/docker.sock","Image":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Persist":true},"Volumes":null,"Name":"primary","Networks":["team"],"MCP":{"manager":["shell","inbox","read"]},"Driver":"docker-agent","Actor":"builder","Identity":"team","Role":"builder","Executable":"/bin/sh","ConfigDir":"/srv/login","Model":"openai/gpt-5","Socket":"","AnswerReader":""}`
	workMaster    = "a7cab50f4c5e4764a2733b136b496fc2cbacfec5e90cc0b1a4d3e5d6e161779b"
	inboxMaster   = "2d313f35ca0148c0e0f644c537952efdca1a2d77eaa86abf048b645c56d22c38"
)

// pinnedConnection is a fixed connection with every kind of grant and no
// host shell. Its paths need not exist: only its encoded form is read.
func pinnedConnection() (connection, agent.Actor) {
	tools := map[string][]string{"manager": {"shell", "inbox", "read"}}
	return connection{
		Accounts:    []string{"main"},
		Development: map[string]shell.Checkout{"app": {Root: "/srv/repo", Branch: "main"}},
		Shell:       &shell.Config{Executable: "/bin/sh", Socket: "/srv/docker.sock", Image: "sha256:" + strings.Repeat("a", 64), Persist: true},
		Name:        "primary", Networks: []string{"team"}, MCP: tools,
		Driver: "docker-agent", Actor: "builder", Identity: "team", Role: "builder",
		Executable: "/bin/sh", ConfigDir: "/srv/login", Model: "openai/gpt-5",
	}, agent.Actor{Identity: "team", Role: "builder", Connection: "primary", Networks: []string{"team"},
		Agent: agent.Agentfile{Driver: "docker-agent", Model: "openai/gpt-5", MCP: tools}}
}

// A connection without the host shell key keeps the encoded form master
// gave it, and so its workspace key, inbox queue and the material of its
// approval keys. The grant itself changes the encoded form, so no key of
// a connection with it meets one of the same connection without it.
// Verifies: S1.21.5, F1.20, S1.7.2.
func TestHostShellKeysPinned(t *testing.T) {
	c, a := pinnedConnection()
	if data, err := json.Marshal(c); err != nil || string(data) != encodedMaster {
		t.Fatalf("encoded form moved: %s %v", data, err)
	}
	if work, err := c.workspaceKey("app", strings.Repeat("b", 64), shell.Terminal{}); err != nil || hex.EncodeToString(work[:]) != workMaster {
		t.Fatal("workspace key moved", err)
	}
	if inboxBinding(a, c) != inboxMaster {
		t.Fatal("inbox queue moved")
	}
	c.HostShell = true
	if data, _ := json.Marshal(c); string(data) == encodedMaster {
		t.Fatal("the grant left the encoded form")
	}
}

// A host shell is granted on a connection of its own: one with a container
// shell, a terminal, a development copy or the inbox, or without the shell
// tool, is refused as invalid. Its notes, output files and record lie under
// the Manager home, keyed by the Actor alone.
// Verifies: S1.21.5.
func TestHostShellGrant(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	a := agent.Actor{Identity: "team", Role: "builder", Connection: "primary", Networks: []string{"team"},
		Agent: agent.Agentfile{Driver: "docker-agent", Model: "openai/gpt-5", MCP: map[string][]string{"manager": {"shell"}}}}
	set := func(tools, extra string) {
		t.Helper()
		profile := `version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: /bin/sh, config_dir: ` + dir + `}
connections:
  primary:
    actor: builder
    identity: team
    role: builder
    accounts: [main]
    networks: [team]
    mcp: {manager: [` + tools + `]}
    host_shell: true
` + extra
		if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(profile), 0600); err != nil {
			t.Fatal(err)
		}
	}
	set("shell", "")
	key := sha256.Sum256([]byte(`["host-v1","builder"]`))
	config, ok := Shell(home, "builder", "app", strings.Repeat("a", 64), a)
	if !ok || !config.Host || store(config) != filepath.Join(home, "workspaces", hex.EncodeToString(key[:])) || !HostShell(home, "builder", a) {
		t.Fatalf("%+v %v", config, ok)
	}
	if err := StayOnline(home, "builder", a); err == nil || !strings.Contains(err.Error(), "manager session ACTOR") {
		t.Fatal("an Agent kept online for a host shell", err)
	}
	for name, clash := range map[string][2]string{
		"container shell":  {"shell", "    shell: {persist: true, executable: /bin/sh, socket: " + dir + "/docker.sock, image: \"sha256:" + strings.Repeat("a", 64) + "\"}\n"},
		"terminal":         {"shell", "    terminals: {app: {workspace_id: " + strings.Repeat("a", 64) + "}}\n"},
		"development copy": {"shell", "    development: {app: {root: " + dir + ", branch: main}}\n"},
		"inbox":            {"shell, inbox", ""},
		"no shell tool":    {"read", ""},
	} {
		set(clash[0], clash[1])
		_, err := load(home, "builder", agent.Actor{Identity: "team", Role: "builder", Connection: "primary",
			Agent: agent.Agentfile{Driver: "docker-agent", Model: "openai/gpt-5"}})
		if err == nil || err.Error() != "connection_invalid" || CauseOf(err).Reason != "host_shell" || HostShell(home, "builder", a) {
			t.Fatal(name, err)
		}
	}
}
