package driver

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"manager/agent"
	"manager/internal/shell"
	"manager/internal/testenv"
	"manager/internal/volume"
)

// The same application project can use several Actors and private logins.
// Only the same Actor and grants in the same registry may recover a prior
// save, whichever model and login run it.
// Verifies: F1.20, F1.21, S1.20.3.
func TestWorkspaceScope(t *testing.T) {
	// Keep the socket path below the macOS Unix socket length limit.
	dir, err := os.MkdirTemp(testenv.Temp(), "mgr-scope-")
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
		if len(profile.Accounts) == 0 {
			profile.Accounts = []string{"main"}
		}
		accounts := map[string]account{
			"main":  {Provider: "openai", Driver: profile.Driver, Executable: profile.Executable, ConfigDir: profile.ConfigDir},
			"spare": {Provider: "anthropic", Driver: profile.Driver, Executable: profile.Executable, ConfigDir: profile.ConfigDir},
		}
		data, err := yaml.Marshal(map[string]any{"version": 3, "accounts": accounts, "connections": map[string]connection{alias: profile}})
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
		instance, ok := Shell(registry, profile.Actor, project, strings.Repeat("a", 64), a)
		if !ok || instance.Equal(config) {
			t.Fatal("instance inherited the shared workspace")
		}
		return config
	}
	const model = "openai/gpt-5"
	original := resolve(home, "app", model, "primary", c)
	dual := c
	dual.Accounts = []string{"main", "spare"}
	if !resolve(home, "app", model, "primary", dual).Equal(original) {
		t.Fatal("adding the account reset existing files")
	}
	builder := agent.Actor{Identity: c.Identity, Role: c.Role, Connection: "primary",
		Networks: c.Networks, Agent: agent.Agentfile{Driver: c.Driver, Model: model, MCP: c.MCP}}
	approved, err := load(home, c.Actor, builder)
	if err != nil {
		t.Fatal(err)
	}
	key, err := approved.accountKey("spare", "anthropic/claude-test")
	if err != nil || key == "" || !AccountPermitted(home, c.Actor, builder, "spare", "anthropic/claude-test", key) {
		t.Fatal("approved account unavailable", err)
	}
	if !resolve(home, "app", model, "primary", c).Equal(original) || AccountPermitted(home, c.Actor, builder, "spare", "anthropic/claude-test", key) {
		t.Fatal("revocation failed")
	}
	base := resolve(home, "app", "openai/model", "primary", c)
	if runtime.GOOS == "darwin" {
		profile := c
		source, err := filepath.EvalSymlinks(t.TempDir()) // A checkout apart from the registry.
		if err != nil {
			t.Fatal(err)
		}
		profile.Development = map[string]shell.Checkout{"app": {Root: source, Branch: "feature/example"}}
		shared := resolve(home, "app", "openai/model", "primary", profile)
		a := agent.Actor{Identity: profile.Identity, Role: profile.Role, Connection: "primary", Networks: profile.Networks, Agent: agent.Agentfile{Driver: profile.Driver, Model: "openai/model", MCP: profile.MCP}}
		names := DevelopmentProjects(home, "builder", a)
		authorized, ok := Shell(home, "builder", "app", strings.Repeat("a", 64), a)
		other, otherOK := Shell(home, "builder", "other", strings.Repeat("a", 64), a)
		if !ok || !otherOK || len(names) != 1 || names[0] != "app" || shared.Checkout.Root != "" || other.Checkout.Root != "" || authorized.Checkout.Root != source {
			t.Fatal("wrong project or workspace scope")
		}
	}
	if !base.Equal(resolve(home, "app", "openai/model", "primary", c)) {
		t.Fatal("same binding cannot resume")
	}
	actor, identity, role, login := c, c, c, c
	actor.Actor, identity.Identity, role.Role, login.ConfigDir = "other", "other", "other", t.TempDir()
	for key, other := range map[string]shell.Config{
		"actor":    resolve(home, "app", "openai/model", "primary", actor),
		"identity": resolve(home, "app", "openai/model", "primary", identity),
		"role":     resolve(home, "app", "openai/model", "primary", role),
		"alias":    resolve(home, "app", "openai/model", "backup", c),
		"registry": resolve(t.TempDir(), "app", "openai/model", "primary", c),
		"project":  resolve(home, "other", "openai/model", "primary", c),
	} {
		if store(other) == store(base) {
			t.Errorf("workspace crossed %s boundary", key)
		}
	}
	// The workspace follows the Actor to another login or model.
	for key, same := range map[string]shell.Config{
		"login": resolve(home, "app", "openai/model", "primary", login),
		"model": resolve(home, "app", "openai/other", "primary", c),
	} {
		if !same.Equal(base) {
			t.Errorf("workspace did not follow the Actor to another %s", key)
		}
	}
}

func store(c shell.Config) string { return reflect.ValueOf(c).FieldByName("store").String() }

// Each grant and checkout is part of the saved-workspace key on every
// platform, and the account, the model and a read folder are not.
// Verifies: F1.20, F1.21, S1.21.3.
func TestWorkspaceKeyGrants(t *testing.T) {
	key := func(change func(*connection)) [sha256.Size]byte {
		t.Helper()
		c := connection{
			Name: "primary", Actor: "builder", Identity: "team", Role: "builder", Networks: []string{"team"},
			Driver: "docker-agent", Executable: "/bin/sh", ConfigDir: "/login", Model: "openai/gpt-5",
			MCP:         map[string][]string{"manager": {"shell"}},
			Shell:       &shell.Config{Persist: true, Executable: "/bin/sh", Socket: "/docker.sock", Image: "sha256:" + strings.Repeat("a", 64)},
			Volumes:     map[string]volume.Storage{"docs": {Root: "/docs", Files: []string{"README.md"}}},
			Development: map[string]shell.Checkout{"app": {Root: "/repo", Branch: "feature/example"}},
		}
		change(&c)
		sum, err := c.workspaceKey("app", strings.Repeat("a", 64), shell.Terminal{})
		if err != nil {
			t.Fatal(err)
		}
		return sum
	}
	base := key(func(*connection) {})
	for name, change := range map[string]func(*connection){
		"volume":   func(c *connection) { c.Volumes["docs"] = volume.Storage{Root: "/other", Files: []string{"README.md"}} },
		"network":  func(c *connection) { c.Networks = append(c.Networks, "web") },
		"tool":     func(c *connection) { c.MCP["manager"] = append(c.MCP["manager"], "read") },
		"checkout": func(c *connection) { c.Development["app"] = shell.Checkout{Root: "/other", Branch: "feature/example"} },
		"branch":   func(c *connection) { c.Development["app"] = shell.Checkout{Root: "/repo", Branch: "feature/other"} },
		"shell":    func(c *connection) { c.Shell.Image = "sha256:" + strings.Repeat("b", 64) },
	} {
		if key(change) == base {
			t.Errorf("the workspace key leaves out the %s", name)
		}
	}
	if key(func(c *connection) {
		c.Driver, c.Executable, c.ConfigDir, c.Model = "claude", "/bin/claude", "/other", "anthropic/claude-test"
	}) != base {
		t.Error("the account or model moved the workspace")
	}
	if key(func(c *connection) {
		c.Development["app"] = shell.Checkout{Root: "/repo", Branch: "feature/example", Read: []string{"/skills", "/guides"}}
	}) != base {
		t.Error("a read folder moved the workspace")
	}
}

// Master wrote workAfter, the workspace key input, for the version 2 form
// of the profile below, one provider on account main, with its login folder
// as @DIR@. The key holds the folder's path, so the test writes the path of
// its own temporary folder there instead of using a fixed path. inboxAfter
// is the inbox queue key input of the version 3 form: the connection's
// grants, without the accounts or the model.
const (
	inboxAfter = `["inbox-v2",{"Shell":{"Executable":"/bin/sh","Socket":"@DIR@/docker.sock","Image":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Persist":true},"Volumes":null,"Name":"primary","Networks":["team"],"MCP":{"manager":["shell","inbox"]},"Driver":"","Actor":"builder","Identity":"team","Role":"builder","Executable":"","ConfigDir":"","Model":"","Socket":"","AnswerReader":""}]`
	workAfter  = `["work-v2","app",{"Shell":{"Executable":"/bin/sh","Socket":"@DIR@/docker.sock","Image":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Persist":true},"Volumes":null,"Name":"primary","Networks":["team"],"MCP":{"manager":["shell","inbox"]},"Driver":"","Actor":"builder","Identity":"team","Role":"builder","Executable":"","ConfigDir":"","Model":"","Socket":"","AnswerReader":""}]`
)

func pinnedProfile(t *testing.T, list string) (string, string) {
	t.Helper()
	// A short folder of this test's own, as a socket path has a length limit.
	dir, err := os.MkdirTemp(testenv.Temp(), "mgr-pin-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	listener, err := net.Listen("unix", filepath.Join(dir, "docker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	home := t.TempDir()
	profile := `version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: /bin/sh, config_dir: ` + dir + `}
  spare: {provider: anthropic, driver: docker-agent, executable: /bin/sh, config_dir: ` + dir + `}
default_accounts: [main]
connections:
  primary:
    actor: builder
    identity: team
    role: builder` + list + `
    networks: [team]
    mcp: {manager: [shell, inbox]}
    shell: {persist: true, executable: /bin/sh, socket: ` + dir + `/docker.sock, image: "sha256:` + strings.Repeat("a", 64) + `"}
`
	if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(profile), 0600); err != nil {
		t.Fatal(err)
	}
	return home, dir
}

// The workspace key of an old-form connection, as master computed it, and
// of its version 3 equivalent are equal, and so they stay when accounts are
// added, removed or reordered, when the file's default list serves the
// connection and when the model changes. The inbox queue's name holds no
// account or model either.
// Verifies: F1.20, S1.20.3, S1.7.2.
func TestWorkspaceKeyPinned(t *testing.T) {
	for _, list := range []string{"", "\n    accounts: [main]", "\n    accounts: [main, spare]", "\n    accounts: [spare, main]"} {
		home, dir := pinnedProfile(t, list)
		before := func(input string) [sha256.Size]byte {
			return sha256.Sum256([]byte(strings.ReplaceAll(input, "@DIR@", dir)))
		}
		for _, model := range []string{"openai/gpt-5", "openai/gpt-5-mini"} {
			a := agent.Actor{Identity: "team", Role: "builder", Connection: "primary", Networks: []string{"team"},
				Agent: agent.Agentfile{Driver: "docker-agent", Model: model, MCP: map[string][]string{"manager": {"shell", "inbox"}}}}
			for _, scope := range []string{"", strings.Repeat("a", 64)} {
				key := workAfter
				if scope != "" {
					key = strings.TrimSuffix(key, "]") + `,"` + scope + `"]`
				}
				config, ok := Shell(home, "builder", "app", scope, a)
				pinned := shell.Config{Persist: true, Executable: "/bin/sh", Socket: dir + "/docker.sock", Image: "sha256:" + strings.Repeat("a", 64)}
				if !ok || !config.Equal(pinned.Bind(home, before(key))) {
					t.Fatalf("workspace key moved: %q %s %+v", list, model, config)
				}
			}
			if sum := before(inboxAfter); InboxBinding(home, "builder", a) != hex.EncodeToString(sum[:]) {
				t.Fatal("inbox queue moved", list, model)
			}
		}
	}
}

// Master wrote workDevelopment, the workspace key input for the profile of
// pinnedDevelopment, with a development checkout, before read folders
// existed. The other inputs are of the version 3 form. @DIR@ stands for the
// test's own folder. bindingDevelopment is the material of the tool binding,
// before the executable's stamp.
const (
	workDevelopment    = `["work-v2","app",{"Development":{"app":{"Root":"@DIR@/repo","Branch":"main","Go":"","Modules":"","Node":"","Dependencies":""}},"Shell":{"Executable":"/bin/sh","Socket":"@DIR@/docker.sock","Image":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Persist":true},"Volumes":{"docs":{"Root":"@DIR@/docs","Files":["README.md"]}},"Name":"primary","Networks":["team"],"MCP":{"manager":["shell","inbox","read"]},"Driver":"","Actor":"builder","Identity":"team","Role":"builder","Executable":"","ConfigDir":"","Model":"","Socket":"","AnswerReader":""},"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]`
	inboxDevelopment   = `["inbox-v2",{"Development":{"app":{"Root":"@DIR@/repo","Branch":"main","Go":"","Modules":"","Node":"","Dependencies":""}},"Shell":{"Executable":"/bin/sh","Socket":"@DIR@/docker.sock","Image":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Persist":true},"Volumes":{"docs":{"Root":"@DIR@/docs","Files":["README.md"]}},"Name":"primary","Networks":["team"],"MCP":{"manager":["shell","inbox","read"]},"Driver":"","Actor":"builder","Identity":"team","Role":"builder","Executable":"","ConfigDir":"","Model":"","Socket":"","AnswerReader":""}]`
	storageDevelopment = `{"Development":{"app":{"Root":"@DIR@/repo","Branch":"main","Go":"","Modules":"","Node":"","Dependencies":""}},"Shell":{"Executable":"/bin/sh","Socket":"@DIR@/docker.sock","Image":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Persist":true},"Volumes":null,"Name":"primary","Networks":["team"],"MCP":{"manager":["shell","inbox","read"]},"Driver":"","Actor":"builder","Identity":"team","Role":"builder","Executable":"","ConfigDir":"","Model":"","Socket":"","AnswerReader":""}`
	bindingDevelopment = `{"Accounts":["main"],"Development":{"app":{"Root":"@DIR@/repo","Branch":"main","Go":"","Modules":"","Node":"","Dependencies":""}},"Shell":{"Executable":"/bin/sh","Socket":"@DIR@/docker.sock","Image":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Persist":true},"Volumes":{"docs":{"Root":"@DIR@/docs","Files":["README.md"]}},"Name":"primary","Networks":["team"],"MCP":{"manager":["shell","inbox","read"]},"Driver":"docker-agent","Actor":"builder","Identity":"team","Role":"builder","Executable":"/bin/sh","ConfigDir":"@DIR@/login","Model":"openai/gpt-5","Socket":"","AnswerReader":""}`
)

// pinnedDevelopment writes a connection with a development checkout, a
// volume and the inbox and read tools, adding grant to the checkout.
func pinnedDevelopment(t *testing.T, dir, home, grant string) {
	t.Helper()
	profile := `version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: /bin/sh, config_dir: ` + dir + `/login}
connections:
  primary:
    actor: builder
    identity: team
    role: builder
    accounts: [main]
    networks: [team]
    mcp: {manager: [shell, inbox, read]}
    shell: {persist: true, executable: /bin/sh, socket: ` + dir + `/docker.sock, image: "sha256:` + strings.Repeat("a", 64) + `"}
    volumes: {docs: {root: ` + dir + `/docs, files: [README.md]}}
    development:
      app: {root: ` + dir + `/repo, branch: main` + grant + `}
`
	if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(profile), 0600); err != nil {
		t.Fatal(err)
	}
}

// A connection with a development checkout and no read folders keeps the
// workspace key that master gave it, and the inbox queue, the read-approval
// pin and the tool binding of the version 3 form. Adding a read folder,
// even a missing one, or a gate moves the tool binding alone, and removing
// it brings that back.
// Verifies: F1.20, F1.21, S1.7.2, S1.21.2, S1.21.3.
func TestDevelopmentKeysPinned(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("development checkouts need macOS")
	}
	// A short folder of this test's own, as a socket path has a length limit.
	dir, err := os.MkdirTemp(testenv.Temp(), "mgr-pin-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"login", "repo"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Resolved, the folder may be too long for a socket.
	testenv.Listen(t, filepath.Join(dir, "docker.sock"))
	home := t.TempDir()
	pinnedDevelopment(t, dir, home, "")
	a := agent.Actor{Identity: "team", Role: "builder", Connection: "primary", Networks: []string{"team"},
		Agent: agent.Agentfile{Driver: "docker-agent", Model: "openai/gpt-5", MCP: map[string][]string{"manager": {"shell", "inbox", "read"}}}}
	sum := func(input string) [sha256.Size]byte {
		return sha256.Sum256([]byte(strings.ReplaceAll(input, "@DIR@", dir)))
	}
	work, inbox, storage := sum(workDevelopment), sum(inboxDevelopment), sum(storageDevelopment)
	hash := sha256.New()
	hash.Write([]byte(strings.ReplaceAll(bindingDevelopment, "@DIR@", dir)))
	if !stamp(hash, "/bin/sh") {
		t.Fatal("cannot stamp the executable")
	}
	binding := hex.EncodeToString(hash.Sum(nil))
	config, ok := Shell(home, "builder", "app", strings.Repeat("a", 64), a)
	if !ok || store(config) != filepath.Join(home, "workspaces", hex.EncodeToString(work[:])) {
		t.Fatal("workspace key moved")
	}
	if InboxBinding(home, "builder", a) != hex.EncodeToString(inbox[:]) {
		t.Fatal("inbox queue moved")
	}
	if pin, ok := Storage(home, "builder", a, "docs"); !ok || pin.Profiles != storage {
		t.Fatal("read-approval pin moved")
	}
	if profile, err := load(home, "builder", a); err != nil || profile.binding() != binding {
		t.Fatal("tool binding moved", err)
	}
	pinnedDevelopment(t, dir, home, ", read: ["+dir+"/skills]")
	if config, ok := Shell(home, "builder", "app", strings.Repeat("a", 64), a); !ok || store(config) != filepath.Join(home, "workspaces", hex.EncodeToString(work[:])) ||
		len(config.Checkout.Read) != 1 {
		t.Fatal("a read folder moved the workspace")
	}
	if InboxBinding(home, "builder", a) != hex.EncodeToString(inbox[:]) {
		t.Fatal("a read folder moved the inbox queue")
	}
	if pin, ok := Storage(home, "builder", a, "docs"); !ok || pin.Profiles != storage {
		t.Fatal("a read folder moved the read-approval pin")
	}
	if profile, err := load(home, "builder", a); err != nil || profile.binding() == binding || profile.binding() == "" {
		t.Fatal("a read folder kept the tool binding", err)
	}
	pinnedDevelopment(t, dir, home, "")
	if profile, err := load(home, "builder", a); err != nil || profile.binding() != binding {
		t.Fatal("removing the read folder left the tool binding moved", err)
	}
	// A gate keeps the copy, the inbox queue and the read-approval pin of
	// the same literal inputs. Like any change of the connection it moves
	// the tool binding, and removing it brings that back.
	pinnedDevelopment(t, dir, home, `, gate: [make, verify, "EDDA_DIR=/opt/edda"]`)
	if config, ok := Shell(home, "builder", "app", strings.Repeat("a", 64), a); !ok || store(config) != filepath.Join(home, "workspaces", hex.EncodeToString(work[:])) ||
		strings.Join(config.Checkout.Gate, " ") != "make verify EDDA_DIR=/opt/edda" {
		t.Fatal("a gate moved the workspace")
	}
	if InboxBinding(home, "builder", a) != hex.EncodeToString(inbox[:]) {
		t.Fatal("a gate moved the inbox queue")
	}
	if pin, ok := Storage(home, "builder", a, "docs"); !ok || pin.Profiles != storage {
		t.Fatal("a gate moved the read-approval pin")
	}
	if profile, err := load(home, "builder", a); err != nil || profile.binding() == binding || profile.binding() == "" {
		t.Fatal("a gate kept the tool binding", err)
	}
	if gates := DevelopmentGates(home, "builder", a); len(gates) != 1 || !gates["app"] {
		t.Fatal("gates", gates)
	}
	// A gate with an empty program or a NUL in an argument is refused.
	for _, gate := range []string{`, gate: [""]`, `, gate: [make, "a\0b"]`} {
		pinnedDevelopment(t, dir, home, gate)
		if _, err := load(home, "builder", a); err == nil {
			t.Fatal("accepted", gate)
		}
	}
	pinnedDevelopment(t, dir, home, "")
	if profile, err := load(home, "builder", a); err != nil || profile.binding() != binding {
		t.Fatal("removing the gate left the tool binding moved", err)
	}
	if gates := DevelopmentGates(home, "builder", a); len(gates) != 1 || gates["app"] {
		t.Fatal("gates", gates)
	}
}
