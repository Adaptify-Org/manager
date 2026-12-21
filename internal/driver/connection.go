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
// Accounts lists the accounts the Actor may use, in the operator's order.
// Driver, Executable, ConfigDir and Model are resolved from the account that
// serves the Actor's own model and that model, so every binding reads the
// values, never names alone. A task on another model runs on its own
// account's values. The field order and names are part of the
// saved-workspace key, which leaves out the accounts and the model.
type connection struct {
	Terminals map[string]terminalProfile `yaml:"terminals,omitempty" json:",omitempty"`
	Accounts  []string                   `yaml:"accounts,omitempty" json:",omitempty"`
	// Models lists further models an operator may pick for one turn. Each
	// still needs an approved account of its provider.
	Models       []string                  `yaml:"models,omitempty" json:",omitempty"`
	Development  map[string]shell.Checkout `yaml:"development" json:",omitempty"`
	Shell        *shell.Config             `yaml:"shell" json:",omitempty"`
	Volumes      map[string]volume.Storage `yaml:"volumes"`
	Name         string                    `yaml:"-"`
	Networks     []string                  `yaml:"networks"`
	MCP          map[string][]string       `yaml:"mcp"`
	Driver       string                    `yaml:"-"`
	Actor        string                    `yaml:"actor"`
	Identity     string                    `yaml:"identity"`
	Role         string                    `yaml:"role"`
	Executable   string                    `yaml:"-"`
	ConfigDir    string                    `yaml:"-"`
	Model        string                    `yaml:"-"`
	Socket       string                    `yaml:"socket"`
	AnswerReader string                    `yaml:"answer_reader"`
	// HostShell grants a shell on the operator's own computer, as the
	// operator, in the folder of a foreground session. Absent, it leaves
	// the encoded form, and so every key made from it, as it was.
	HostShell bool `yaml:"host_shell,omitempty" json:",omitempty"`
	// logins holds each approved account by its name. account and provider
	// name the account these values come from.
	logins   map[string]account
	account  string
	provider string
}

// An account is one provider with one login or credential on the host,
// written once and named by each connection that may use it. The provider
// is declared, never read from a model, so a model of another provider
// cannot spend a key the same env file holds.
type account struct {
	Provider   string `yaml:"provider"`
	Driver     string `yaml:"driver"`
	Executable string `yaml:"executable"`
	ConfigDir  string `yaml:"config_dir"`
}

// resolve keeps every approved account, by default the file's own list. A
// connection with a socket is an operator socket for a CortexOS review and
// takes no account.
func (c *connection) resolve(file connectionsFile) error {
	if c.Socket != "" {
		if len(c.Accounts) != 0 {
			return fail("connection_invalid", "socket")
		}
		c.Driver = "cortexos"
		return nil
	}
	if len(c.Accounts) == 0 {
		c.Accounts = slices.Clone(file.DefaultAccounts)
	}
	if len(c.Accounts) == 0 || c.AnswerReader != "" {
		return fail("connection_invalid", "account")
	}
	c.logins = make(map[string]account)
	for _, name := range c.Accounts {
		login, ok := file.Accounts[name]
		_, twice := c.logins[name]
		switch {
		case !ValidName(name) || twice:
			return fail("connection_invalid", "account")
		case !ok:
			return errors.New("account_unknown")
		case !login.valid():
			return fail("connection_invalid", "provider")
		}
		c.logins[name] = login
	}
	// A listed model is only a choice an approved account can serve.
	for i, model := range c.Models {
		if _, err := c.serve(model, ""); err != nil || !agent.ValidModel(model) || slices.Contains(c.Models[:i], model) {
			return fail("connection_invalid", "models")
		}
	}
	return nil
}

// connectionsFile is the private connections file as the operator writes
// it. DefaultAccounts serves each connection that lists no accounts.
type connectionsFile struct {
	Version         int                   `yaml:"version"`
	Accounts        map[string]account    `yaml:"accounts"`
	DefaultAccounts []string              `yaml:"default_accounts"`
	Connections     map[string]connection `yaml:"connections"`
}

// connectionsLimit bounds connections.yaml, which Manager reads whole and
// parses for every task, so a file filled by mistake, say by output sent
// to it, cannot take the daemon's memory. 1 MiB holds thousands of
// connections. A larger file is refused as connection_too_large.
const connectionsLimit = 1 << 20

// readConnections reads the private connections file of a project: a
// regular file of this user, reached without a final link, that no one else
// can read, in the version 3 form, within connectionsLimit.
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
	// The earlier forms named a model for each connection, the first without
	// accounts. They are never read, only named, so the operator learns to
	// rewrite the file.
	var form struct {
		Version int `yaml:"version"`
	}
	if yaml.Unmarshal(data, &form) == nil && (form.Version == 1 || form.Version == 2) {
		return file, errors.New("connection_requires_version_3")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if dec.Decode(&file) != nil || file.Version != 3 || dec.Decode(new(any)) != io.EOF {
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
	if err := c.resolve(file); err != nil {
		return connection{}, err
	}
	// Only the private profile can move a docker-agent Actor to the Claude
	// CLI, and every approved account keeps to the same rule.
	engine := func(driver string) bool {
		return driver == a.Agent.Driver || driver == "claude" && a.Agent.Driver == "docker-agent"
	}
	if c.Driver == "cortexos" && !engine(c.Driver) {
		return connection{}, fail("connection_denied", "engine")
	}
	for _, login := range c.logins {
		if !engine(login.Driver) {
			return connection{}, fail("connection_denied", "engine")
		}
	}
	// The Actor's own model needs an approved account of its provider, the
	// first in the operator's order. It serves a request that names no model.
	if c.Driver != "cortexos" {
		account, err := c.serve(a.Agent.Model, "")
		if err != nil {
			return connection{}, fail("connection_denied", "model")
		}
		c = c.on(account, a.Agent.Model)
	}
	for _, network := range a.Networks {
		if !slices.Contains(c.Networks, network) {
			return connection{}, fail("connection_denied", "network")
		}
	}
	// The host must approve each requested tool for this profile.
	if len(a.Networks) != 0 {
		for _, tool := range a.Agent.MCP["manager"] {
			if !slices.Contains(c.MCP["manager"], tool) || tool == "shell" && c.Shell == nil && !c.HostShell {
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

// inboxBinding names the queue after the connection's grants alone. The
// accounts and the model stay out, as in the workspace key, so an edit to
// them keeps the queue, and so do read folders.
func inboxBinding(a agent.Actor, profile connection) string {
	if !a.Agent.ModelTask() || len(a.Networks) == 0 || !slices.Contains(a.Agent.MCP["manager"], "inbox") {
		return ""
	}
	profile.Accounts = nil
	profile.Development = unkeyed(profile.Development)
	profile.Driver, profile.Executable, profile.ConfigDir, profile.Model = "", "", "", ""
	data, err := json.Marshal([]any{"inbox-v2", profile})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Check verifies the local engine and every approved account's login, in
// the operator's order, without passing a prompt. A failure names its
// account.
func Check(ctx context.Context, home, name string, a agent.Actor) error {
	if !a.Agent.ModelTask() {
		_, err := Probe(ctx, home, name, a, "")
		return err
	}
	c, err := load(home, name, a)
	if err != nil {
		return err
	}
	for _, account := range c.Accounts {
		if _, err := Probe(ctx, home, name, a, account); err != nil {
			return err
		}
	}
	return nil
}

// Probe exposes only the approved connection name. It checks the login of
// the named approved account, or for none of the account that serves the
// Actor's own model, as a request that names no model would find it.
// Readiness is the account's, whatever model a task picks. A failure names
// its account. A successful check says nothing about whether the remote
// provider accepts the credential or has quota left.
// Satisfies: F2.14.
func Probe(ctx context.Context, home, name string, a agent.Actor, account string) (string, error) {
	switch a.Agent.Driver {
	case "mcp", "harness":
		return "", errors.New("client_required")
	case "echo":
		return "", nil
	}
	c, err := load(home, name, a)
	if err != nil {
		return "", err
	}
	if c.Driver == "cortexos" {
		return c.Name, c.ready(ctx)
	}
	if account == "" {
		account = c.account
	}
	if _, ok := c.logins[account]; !ok {
		return "", errNoAccount
	}
	if err := c.on(account, "").ready(ctx); err != nil {
		return "", forAccount(err, account)
	}
	return c.Name, nil
}

// ready checks the account's login as a task would find it. The check is
// local work, like a resident engine's start, so it takes LocalWait: a
// busy machine can delay a healthy engine by seconds, and the bound only
// ends one that hangs.
func (c connection) ready(ctx context.Context) error {
	if c.Driver == "docker-agent" || c.Driver == "claude" || c.native() {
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

func (c connection) native() bool {
	return c.Driver == "claude-code" || c.Driver == "codex-cli"
}

func (c connection) validate() error {
	// A host shell is the operator's own computer, so no container,
	// terminal or development copy on the same connection may read as a
	// limit on it, and no inbox brings it work from an application.
	if c.HostShell && (c.Shell != nil || len(c.Terminals) != 0 || len(c.Development) != 0 ||
		c.Driver != "docker-agent" && c.Driver != "claude" ||
		!slices.Contains(c.MCP["manager"], "shell") || slices.Contains(c.MCP["manager"], "inbox")) {
		return fail("connection_invalid", "host_shell")
	}
	for project, terminal := range c.Terminals {
		_, duplicate := c.Development[project]
		if duplicate || !volume.ValidName(project) || !terminal.Valid() || c.Shell == nil || !slices.Contains(c.MCP["manager"], "shell") {
			return fail("connection_invalid", "terminal")
		}
	}
	for project, checkout := range c.Development {
		if checkout.ReviewPeer != "" && (!c.native() || checkout.ReviewPeer == c.Actor || !volume.ValidName(checkout.ReviewPeer)) {
			return errors.New("connection_invalid")
		}
		if !volume.ValidName(project) || c.Shell == nil || !c.Shell.Persist || !checkout.Valid() {
			return fail("connection_invalid", "development")
		}
	}
	// Manager's own tool server runs the shell, sandbox and approvals for
	// either model engine, which reaches them only as Manager tools.
	if c.native() {
		// No Docker fallback, live terminal or networked shell on a native profile.
		granted := slices.Contains(c.MCP["manager"], "shell")
		if granted != (c.Shell != nil) || len(c.Terminals) != 0 ||
			granted && (!c.Shell.Equal(shell.Config{Persist: true}) || len(c.Development) == 0) {
			return fail("connection_invalid", "shell")
		}
	} else if c.Shell != nil && (c.Driver != "docker-agent" && c.Driver != "claude" || !c.Shell.Valid()) {
		return fail("connection_invalid", "shell")
	}
	for name, storage := range c.Volumes {
		if !volume.ValidName(name) || !storage.Valid() || storage.Project != "" && storage.Project != name {
			return fail("connection_invalid", "volume")
		}
	}
	if c.Driver == "cortexos" {
		return c.validLogin()
	}
	// Each approved account meets the rules of its own engine.
	for _, account := range c.Accounts {
		if err := c.on(account, "").validLogin(); err != nil {
			return err
		}
	}
	return nil
}

// validLogin checks the engine, executable and login folder the connection
// runs on. Which models an account serves follows its provider.
func (c connection) validLogin() error {
	switch c.Driver {
	case "docker-agent", "claude-code", "codex-cli":
		if c.Driver == "docker-agent" {
			if _, err := c.envFile(); err != nil {
				return err
			}
		}
		info, err := os.Stat(c.ConfigDir)
		if !executable(c.Executable) || !filepath.IsAbs(c.ConfigDir) || err != nil || !info.IsDir() || c.Socket != "" || c.AnswerReader != "" {
			return fail("connection_invalid", "account")
		}
	case "claude":
		info, err := os.Lstat(c.ConfigDir)
		if !executable(c.Executable) || !filepath.IsAbs(c.ConfigDir) || err != nil || c.Socket != "" || c.AnswerReader != "" {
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

// DevelopmentGates says, for each development project, whether its grant
// names a gate, and never the gate itself.
// Satisfies: S1.21.2.
func DevelopmentGates(home, name string, a agent.Actor) map[string]bool {
	if len(DevelopmentProjects(home, name, a)) == 0 {
		return nil
	}
	profile, err := load(home, name, a)
	if err != nil {
		return nil
	}
	gates := make(map[string]bool, len(profile.Development))
	for project, d := range profile.Development {
		gates[project] = len(d.Gate) > 0
	}
	return gates
}

// Shell reloads the binding for every command, including an existing session.
// Satisfies: F1.19, F1.20, S1.20.1.
func Shell(home, name, project, workspaceScope string, a agent.Actor) (shell.Config, bool) {
	profile, err := load(home, name, a)
	if err != nil || !a.Agent.ModelTask() ||
		len(a.Networks) == 0 || !slices.Contains(a.Agent.MCP["manager"], "shell") {
		return shell.Config{}, false
	}
	if profile.HostShell {
		return profile.hostShell(home)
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
	if profile.native() {
		// Inspection may query the lifetime without selecting a project. That
		// config cannot run: Valid requires a scoped checkout and bound store.
		if project == "" && workspaceScope == "" {
			return config, true
		}
		config.TerminalKey = profile.binding()
		if config.Checkout.Root == "" || config.TerminalKey == "" {
			return shell.Config{}, false
		}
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

// HostShell reports whether the Actor's connection grants a host shell.
// Satisfies: S1.21.5.
func HostShell(home, name string, a agent.Actor) bool {
	c, err := load(home, name, a)
	return err == nil && c.HostShell
}

// hostShell keeps a host shell's notes, output files and record under the
// Manager home, keyed by the Actor alone: they belong to the Actor, not to
// a folder or a project, whichever folder its sessions start in.
func (c connection) hostShell(home string) (shell.Config, bool) {
	key, err := json.Marshal([]string{"host-v1", c.Actor})
	if err != nil {
		return shell.Config{}, false
	}
	return shell.Config{Host: true, Persist: true}.Bind(home, sha256.Sum256(key)), true
}

// workspaceKey names the saved workspace by the project, the Actor and its
// connection with every grant. Saves under the earlier key, which also held
// the model and the account, are never read.
func (c connection) workspaceKey(project, scope string, terminal shell.Terminal) ([sha256.Size]byte, error) {
	// Every account shares exactly the original Actor workspace. Keep
	// them in the admission and tool binding, outside the storage key, so
	// adding or removing one keeps the files.
	c.Accounts = nil
	// Adding a terminal to one project must not orphan other workspaces.
	c.Terminals = nil
	// A read folder is checked on every command and exposes no earlier
	// data, and a gate runs outside every copy, so adding or removing
	// either keeps the copy.
	c.Development = unkeyed(c.Development)
	// The workspace belongs to the Actor, so whichever model and account
	// run it find the same files. The Actor's name keeps Actors apart.
	c.Driver, c.Executable, c.ConfigDir, c.Model = "", "", "", ""
	key := []any{"work-v2", project, c}
	if terminal.Workspace != "" {
		key = append(key, terminal)
	}
	// An instance scope is added only where it applies.
	if scope != "" {
		key = append(key, scope)
	}
	data, err := json.Marshal(key)
	return sha256.Sum256(data), err
}

// BoundStorage pins a file decision to the configured profile without
// including credentials, unrelated volumes or the accounts in the
// decision. The account and model of the task that asks are bound beside it.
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
	profile.Volumes, profile.Accounts = nil, nil
	profile.Development = unkeyed(profile.Development)
	profile.Driver, profile.Executable, profile.ConfigDir, profile.Model = "", "", "", ""
	data, err := json.Marshal(profile)
	return BoundStorage{Storage: v, Profiles: sha256.Sum256(data)}, err == nil
}

// unkeyed is a copy of a development map without read folders or gates.
// They stay out of the workspace key, the inbox queue name and the
// read-approval pin, and only the tool binding follows them: a read folder
// exposes no earlier data, and a gate runs outside every copy.
func unkeyed(development map[string]shell.Checkout) map[string]shell.Checkout {
	development = maps.Clone(development)
	for name, d := range development {
		d.Read, d.Gate = nil, nil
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
