// Package driver resolves host-approved connections and runs application tasks.
// Satisfies: F1.8, F1.9, F1.10, F1.12, F1.23.
package driver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"go.yaml.in/yaml/v3"

	"manager/agent"
	"manager/internal/project"
	"manager/internal/shell"
	"manager/internal/volume"
)

// Connections live in the private project directory. A Compose file can
// request a name but cannot choose an executable, profile or operator socket.
// Driver, Executable, ConfigDir and Model are resolved from the account and
// the default provider, so every binding reads the values, never names alone.
// A turn on a provider of another account runs on that account's values.
// The field order and names are part of the saved-workspace key, which
// leaves out the account and model.
type connection struct {
	Terminals    map[string]terminalProfile `yaml:"terminals,omitempty" json:",omitempty"`
	Providers    []Provider                 `yaml:"providers,omitempty" json:",omitempty"`
	Development  map[string]shell.Checkout  `yaml:"development" json:",omitempty"`
	Shell        *shell.Config              `yaml:"shell" json:",omitempty"`
	Volumes      map[string]volume.Storage  `yaml:"volumes"`
	Name         string                     `yaml:"-"`
	Networks     []string                   `yaml:"networks"`
	MCP          map[string][]string        `yaml:"mcp"`
	Driver       string                     `yaml:"-"`
	Actor        string                     `yaml:"actor"`
	Identity     string                     `yaml:"identity"`
	Role         string                     `yaml:"role"`
	Executable   string                     `yaml:"-"`
	ConfigDir    string                     `yaml:"-"`
	Model        string                     `yaml:"-"`
	Socket       string                     `yaml:"socket"`
	AnswerReader string                     `yaml:"answer_reader"`
	// logins holds the account of each provider, by the account's name.
	logins map[string]account
}

// An account is one signed-in login or credential on the host, written
// once and named by each provider that uses it.
type account struct {
	Driver     string `yaml:"driver"`
	Executable string `yaml:"executable"`
	ConfigDir  string `yaml:"config_dir"`
}

// resolve inlines the default provider's account and model and keeps every
// provider's account for the turns that select it. A connection without
// providers is an operator socket for a CortexOS review.
func (c *connection) resolve(accounts map[string]account) error {
	if len(c.Providers) == 0 {
		if c.Socket == "" {
			return fail("connection_invalid", "provider")
		}
		c.Driver = "cortexos"
		return nil
	}
	if c.Socket != "" || c.AnswerReader != "" {
		return fail("connection_invalid", "provider")
	}
	c.logins = make(map[string]account)
	for _, p := range c.Providers {
		if p.Model == "" {
			return fail("connection_invalid", "provider")
		}
		login, ok := accounts[p.Account]
		if !ok {
			return errors.New("account_unknown")
		}
		c.logins[p.Account] = login
	}
	login := accounts[c.Providers[0].Account]
	c.Driver, c.Executable, c.ConfigDir, c.Model = login.Driver, login.Executable, login.ConfigDir, c.Providers[0].Model
	return nil
}

// connectionsFile is the private connections file as the operator writes it.
type connectionsFile struct {
	Version     int                   `yaml:"version"`
	Accounts    map[string]account    `yaml:"accounts"`
	Connections map[string]connection `yaml:"connections"`
}

// connectionsLimit bounds connections.yaml, which Manager reads whole and
// parses for every task, so a file filled by mistake, say by output sent
// to it, cannot take the daemon's memory. 1 MiB holds thousands of
// connections. A larger file is refused as connection_too_large.
const connectionsLimit = 1 << 20

// readConnections reads the private connections file of a project: a
// regular file of this user, reached without a final link, that no one else
// can read, in the version 2 form, within connectionsLimit.
func readConnections(home string) (connectionsFile, error) {
	var file connectionsFile
	f, err := os.OpenFile(filepath.Join(home, "connections.yaml"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return file, errors.New("connection_unavailable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() ||
		info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return file, fail("connection_unsafe", "file")
	}
	if info.Size() > connectionsLimit {
		return file, errors.New("connection_too_large")
	}
	data, err := io.ReadAll(io.LimitReader(f, connectionsLimit+1))
	if err != nil {
		return file, errors.New("connection_unavailable")
	}
	if len(data) > connectionsLimit {
		return file, errors.New("connection_too_large")
	}
	// The first form had no accounts. It is never read, only named.
	var form struct {
		Version int `yaml:"version"`
	}
	if yaml.Unmarshal(data, &form) == nil && form.Version == 1 {
		return file, errors.New("connection_requires_version_2")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if dec.Decode(&file) != nil || file.Version != 2 || dec.Decode(new(any)) != io.EOF {
		return file, fail("connection_invalid", "format")
	}
	return file, nil
}

func load(home, name string, a agent.Actor) (connection, error) {
	file, err := readConnections(home)
	if err != nil {
		return connection{}, err
	}

	// Resolve only the Actor's own connection, so that no refusal describes
	// how another Actor's connection is set up. A missing connection and one
	// for another Actor, identity or role answer alike.
	c, ok := file.Connections[a.Connection]
	if !ok || c.Actor != name || c.Identity != a.Identity || c.Role != a.Role {
		return connection{}, fail("connection_denied", "unmatched")
	}
	if err := c.resolve(file.Accounts); err != nil {
		return connection{}, err
	}
	// Only the private profile can move a docker-agent Actor to the Claude
	// CLI, and the account of every provider keeps to the same rule.
	engine := func(driver string) bool {
		return driver == a.Agent.Driver || driver == "claude" && a.Agent.Driver == "docker-agent"
	}
	if !engine(c.Driver) {
		return connection{}, fail("connection_denied", "engine")
	}
	if c.Model != a.Agent.Model {
		return connection{}, fail("connection_denied", "model")
	}
	for _, login := range c.logins {
		if !engine(login.Driver) {
			return connection{}, fail("connection_denied", "engine")
		}
	}
	for _, network := range a.Networks {
		if !slices.Contains(c.Networks, network) {
			return connection{}, fail("connection_denied", "network")
		}
	}
	// The host must approve each requested tool for this profile.
	if len(a.Networks) != 0 {
		for _, tool := range a.Agent.MCP["manager"] {
			if !slices.Contains(c.MCP["manager"], tool) || tool == "shell" && c.Shell == nil {
				return connection{}, fail("connection_denied", "tool")
			}
		}
	}
	c.Name = a.Connection
	err = c.validate()
	if err == nil {
		err = c.apart(home, file.Accounts)
	}
	return c, err
}

// apart refuses a path granted to commands, as a volume, development copy,
// toolchain or terminal checkout, that is, holds or lies inside an
// account's login folder or the project's folder, before anything starts.
// A read folder also stays apart from the whole Manager home, whose
// projects hold copies agents write, and from each repository root, which
// holds files outside the granted branch.
// Satisfies: F1.8, S1.21.3.
func (c connection) apart(home string, accounts map[string]account) error {
	var granted []string
	for _, storage := range c.Volumes {
		granted = append(granted, storage.Root)
	}
	for _, d := range c.Development {
		granted = append(granted, d.Root, d.Go, d.Node, d.Modules, d.Dependencies)
	}
	for _, terminal := range c.Terminals {
		granted = append(granted, terminal.Root)
		for _, extra := range terminal.Volumes {
			granted = append(granted, extra.Root)
		}
	}
	private := []string{canonical(home)}
	for _, login := range accounts {
		if login.ConfigDir != "" {
			private = append(private, canonical(login.ConfigDir))
		}
	}
	for _, path := range granted {
		if path != "" && meets(canonical(path), private) {
			return fail("connection_unsafe", "granted_path")
		}
	}
	private = append(private, canonical(project.HomeOf(home)))
	for _, d := range c.Development {
		private = append(private, canonical(d.Root))
	}
	for _, d := range c.Development {
		for _, path := range d.Read {
			if meets(canonical(path), private) {
				return fail("connection_unsafe", "read_folder")
			}
		}
	}
	return nil
}

// meets reports whether path is, holds or lies inside one of dirs.
func meets(path string, dirs []string) bool {
	for _, dir := range dirs {
		if path == dir || within(path, dir) || within(dir, path) {
			return true
		}
	}
	return false
}

// canonical resolves the longest existing part of a path through its links.
func canonical(path string) string {
	path, _ = filepath.Abs(path)
	rest := ""
	for dir := path; ; dir = filepath.Dir(dir) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		if dir == filepath.Dir(dir) {
			return path
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

func within(path, dir string) bool {
	return strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

func executable(path string) bool {
	info, err := os.Stat(path)
	return filepath.IsAbs(path) && err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}

// Permits checks the private host policy without starting an engine probe.
func Permits(home, name string, a agent.Actor) bool {
	_, err := load(home, name, a)
	return err == nil
}

// InboxBinding pins the approved profile without starting the engine.
// Satisfies: S1.7.2.
func InboxBinding(home, name string, a agent.Actor) string {
	profile, err := load(home, name, a)
	if err != nil {
		return ""
	}
	return inboxBinding(a, profile)
}

func inboxBinding(a agent.Actor, profile connection) string {
	if !a.Agent.ModelTask() || len(a.Networks) == 0 || !slices.Contains(a.Agent.MCP["manager"], "inbox") {
		return ""
	}
	data, err := json.Marshal([]any{"inbox-v1", a.Agent.Model, profile.firstForm()})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// firstForm is a connection as the version 1 file held it. The inbox queue
// file is named after it, so a file rewritten in version 2 form with the same
// values finds the same queue. One provider was a connection without
// engines, and several were an engines map that shared the runner.
type firstForm struct {
	Terminals    map[string]terminalProfile `json:",omitempty"`
	Engines      map[string]firstGrant      `json:",omitempty"`
	Development  map[string]shell.Checkout  `json:",omitempty"`
	Shell        *shell.Config              `json:",omitempty"`
	Volumes      map[string]volume.Storage
	Name         string
	Networks     []string
	MCP          map[string][]string
	Driver       string
	Actor        string
	Identity     string
	Role         string
	Executable   string
	ConfigDir    string
	Model        string
	Socket       string
	AnswerReader string
}

type firstGrant struct {
	Model string
	Share bool
}

func (c connection) firstForm() firstForm {
	f := firstForm{Terminals: c.Terminals, Development: withoutRead(c.Development), Shell: c.Shell, Volumes: c.Volumes, Name: c.Name,
		Networks: c.Networks, MCP: c.MCP, Driver: c.Driver, Actor: c.Actor, Identity: c.Identity, Role: c.Role,
		Executable: c.Executable, ConfigDir: c.ConfigDir, Model: c.Model, Socket: c.Socket, AnswerReader: c.AnswerReader}
	if len(c.Providers) > 1 {
		f.Engines = map[string]firstGrant{}
		for _, p := range c.Providers {
			f.Engines[p.Name] = firstGrant{Model: p.Model, Share: true}
		}
	}
	return f
}

// Check verifies the local engine and each account's login without passing a prompt.
func Check(ctx context.Context, home, name string, a agent.Actor) error {
	_, err := Probe(ctx, home, name, a, "")
	return err
}

// Probe exposes only the approved alias. It checks the engine of the named
// provider's account, or for none every account the providers name, the
// default's first. A Docker Agent account's ChatGPT sign-in is a login of its
// own beside the account's keys, so for none it is checked too when a
// chatgpt/ provider uses it. A successful check says nothing about whether
// the remote provider accepts the credential or has quota left.
// Satisfies: F2.14.
func Probe(ctx context.Context, home, name string, a agent.Actor, engine string) (string, error) {
	switch a.Agent.Driver {
	case "mcp":
		return "", errors.New("client_required")
	case "echo":
		return "", nil
	}
	c, err := load(home, name, a)
	if err != nil {
		return "", err
	}
	if _, ok := c.provider(engine); engine != "" && !ok {
		return "", errEngine
	}
	names := []string{engine}
	if engine == "" && len(c.Providers) > 0 {
		names = nil
		seen := map[string]bool{}
		for _, p := range c.Providers {
			login := p.Account
			if chatgptModel(p.Model) {
				login += "\nchatgpt"
			}
			if !seen[login] {
				seen[login] = true
				names = append(names, p.Name)
			}
		}
	}
	for _, name := range names {
		if err := c.serving(name).ready(ctx); err != nil {
			return "", err
		}
	}
	return c.Name, nil
}

// ready checks the engine's login as a task would find it. The check is
// local work, like a resident engine's start, so it takes LocalWait: a
// busy machine can delay a healthy engine by seconds, and the bound only
// ends one that hangs.
func (c connection) ready(ctx context.Context) error {
	if c.Driver == "docker-agent" || c.Driver == "claude" {
		check, cancel := context.WithTimeout(ctx, LocalWait)
		defer cancel()
		err := c.probeEngine(check)
		if check.Err() != nil {
			return errors.New("check_interrupted")
		}
		if errors.Is(err, errLogin) || errors.Is(err, errUnsafe) || errors.Is(err, errNoCredential) {
			return err
		}
		if err != nil {
			return errCheck
		}
	}
	return nil
}

func (c connection) validate() error {
	for project, terminal := range c.Terminals {
		_, duplicate := c.Development[project]
		if duplicate || !volume.ValidName(project) || !terminal.Valid() || c.Shell == nil || !slices.Contains(c.MCP["manager"], "shell") {
			return fail("connection_invalid", "terminal")
		}
	}
	if !c.validProviders() {
		return fail("connection_invalid", "provider")
	}
	for project, checkout := range c.Development {
		if !volume.ValidName(project) || c.Shell == nil || !c.Shell.Persist || !checkout.Valid() {
			return fail("connection_invalid", "development")
		}
	}
	// Manager's own tool server runs the shell, sandbox and approvals for
	// either model engine, which reaches them only as Manager tools.
	if c.Shell != nil && (c.Driver != "docker-agent" && c.Driver != "claude" || !c.Shell.Valid()) {
		return fail("connection_invalid", "shell")
	}
	for name, storage := range c.Volumes {
		if !volume.ValidName(name) || !storage.Valid() || storage.Project != "" && storage.Project != name {
			return fail("connection_invalid", "volume")
		}
	}
	if err := c.validLogin(); err != nil {
		return err
	}
	// A provider on another account meets the rules of that account's engine.
	for _, p := range c.Providers {
		if p.Account != c.Providers[0].Account {
			if err := c.serving(p.Name).validLogin(); err != nil {
				return err
			}
		}
	}
	return nil
}

// validLogin checks the engine, executable, login folder and model the
// connection runs on.
func (c connection) validLogin() error {
	switch c.Driver {
	case "docker-agent":
		if _, err := c.envFile(); err != nil {
			return err
		}
		info, err := os.Stat(c.ConfigDir)
		if c.Model == "" || !executable(c.Executable) || !filepath.IsAbs(c.ConfigDir) || err != nil || !info.IsDir() || c.Socket != "" || c.AnswerReader != "" {
			return fail("connection_invalid", "account")
		}
	case "claude":
		info, err := os.Lstat(c.ConfigDir)
		if !strings.HasPrefix(c.Model, "anthropic/") || !executable(c.Executable) || !filepath.IsAbs(c.ConfigDir) || err != nil || c.Socket != "" || c.AnswerReader != "" {
			return fail("connection_invalid", "account")
		}
		// The login lives here, so it gets the rules of the private files:
		// the user's own real directory, reached without a symlink, that no
		// one else can write.
		real, err := filepath.EvalSymlinks(c.ConfigDir)
		if err != nil || real != filepath.Clean(c.ConfigDir) || !info.IsDir() || info.Mode().Perm()&0022 != 0 ||
			info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			return fail("connection_unsafe", "login_folder")
		}
	case "cortexos":
		info, err := os.Lstat(c.Socket)
		if c.Model != "" || !filepath.IsAbs(c.Socket) || err != nil || info.Mode()&os.ModeSocket == 0 ||
			!executable(c.AnswerReader) || c.Executable != "" || c.ConfigDir != "" {
			return fail("connection_invalid", "socket")
		}
	default:
		return fail("connection_invalid", "account")
	}
	return nil
}

// DevelopmentProjects lists opt-in shell projects without their host paths.
// Satisfies: F1.21.
func DevelopmentProjects(home, name string, a agent.Actor) []string {
	profile, err := load(home, name, a)
	if err != nil || !slices.Contains(a.Agent.MCP["manager"], "shell") || len(a.Networks) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(profile.Development))
}

// Shell reloads the binding for every command, including an existing session.
// Satisfies: F1.19, F1.20, S1.20.1.
func Shell(home, name, project, workspaceScope string, a agent.Actor) (shell.Config, bool) {
	profile, err := load(home, name, a)
	if err != nil || !a.Agent.ModelTask() ||
		len(a.Networks) == 0 || !slices.Contains(a.Agent.MCP["manager"], "shell") {
		return shell.Config{}, false
	}
	config := *profile.Shell
	if terminal, ok := profile.Terminals[project]; ok {
		if terminalScope(terminal) != workspaceScope {
			return shell.Config{}, false
		}
		config.Terminal = terminal.Terminal
		config.TerminalKey = profile.binding()
		if config.TerminalKey == "" {
			return shell.Config{}, false
		}
	}
	if workspaceScope != "" && project != "" {
		config.Checkout = profile.Development[project]
	}
	if config.Persist {
		key, err := profile.workspaceKey(project, workspaceScope, config.Terminal)
		if err != nil {
			return shell.Config{}, false
		}
		config = config.Bind(home, key)
	}
	return config, true
}

// workspaceKey names the saved workspace by the project, the Actor and its
// connection with every grant. Saves under the earlier key, which also held
// the model and the account, are never read.
func (c connection) workspaceKey(project, scope string, terminal shell.Terminal) ([sha256.Size]byte, error) {
	// Every provider shares exactly the original Actor workspace. Keep
	// them in the admission and tool binding, outside the storage key.
	c.Providers = nil
	// Adding a terminal to one project must not orphan other workspaces.
	c.Terminals = nil
	// A read folder is checked on every command and exposes no earlier
	// data, so adding or removing one keeps the copy.
	c.Development = withoutRead(c.Development)
	// The workspace belongs to the Actor, so whichever model and account
	// run it find the same files. The Actor's name keeps Actors apart.
	c.Driver, c.Executable, c.ConfigDir, c.Model = "", "", "", ""
	key := []any{"work-v2", project, c}
	if terminal.Workspace != "" {
		key = append(key, terminal)
	}
	// A runner scope is added only where it applies.
	if scope != "" {
		key = append(key, scope)
	}
	data, err := json.Marshal(key)
	return sha256.Sum256(data), err
}

// BoundStorage pins a file decision to the configured profile
// without including credentials or unrelated volumes in the decision.
type BoundStorage struct {
	volume.Storage
	Profiles [sha256.Size]byte
}

// Storage resolves one approved alias without granting access to other files.
// Satisfies: F1.17.
func Storage(home, name string, a agent.Actor, source string) (BoundStorage, bool) {
	profile, err := load(home, name, a)
	if err != nil {
		return BoundStorage{}, false
	}
	v, ok := profile.Volumes[source]
	if !ok {
		return BoundStorage{}, false
	}
	if !slices.Contains(profile.MCP["manager"], "read") {
		return BoundStorage{}, false
	}
	profile.Volumes = nil
	profile.Development = withoutRead(profile.Development)
	data, err := json.Marshal(profile)
	return BoundStorage{Storage: v, Profiles: sha256.Sum256(data)}, err == nil
}

// withoutRead is a copy of a development map without read folders. They
// stay out of the workspace key, the inbox queue name and the read-approval
// pin, and only the tool binding follows them.
func withoutRead(development map[string]shell.Checkout) map[string]shell.Checkout {
	development = maps.Clone(development)
	for name, d := range development {
		d.Read = nil
		development[name] = d
	}
	return development
}

// Callers cannot inject additional execution options.
func decode(data []byte, target any) bool {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(target) == nil && dec.Decode(new(any)) == io.EOF
}
