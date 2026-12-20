// Package driver resolves host-approved connections and runs application tasks.
// Satisfies: F1.8, F1.9, F1.10, F1.12.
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
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"manager/agent"
	"manager/internal/shell"
	"manager/internal/volume"
)

// Connections live in the private project directory. A Compose file can
// request a name but cannot choose an executable, profile or operator socket.
type connection struct {
	Terminals    map[string]terminalProfile `yaml:"terminals,omitempty" json:",omitempty"`
	Engines      map[string]engineGrant     `yaml:"engines,omitempty" json:",omitempty"`
	Development  map[string]shell.Checkout  `yaml:"development" json:",omitempty"`
	Shell        *shell.Config              `yaml:"shell" json:",omitempty"`
	Volumes      map[string]volume.Storage  `yaml:"volumes"`
	Name         string                     `yaml:"-"`
	Networks     []string                   `yaml:"networks"`
	MCP          map[string][]string        `yaml:"mcp"`
	Driver       string                     `yaml:"driver"`
	Actor        string                     `yaml:"actor"`
	Identity     string                     `yaml:"identity"`
	Role         string                     `yaml:"role"`
	Executable   string                     `yaml:"executable"`
	ConfigDir    string                     `yaml:"config_dir"`
	Model        string                     `yaml:"model"`
	Socket       string                     `yaml:"socket"`
	AnswerReader string                     `yaml:"answer_reader"`
}

func load(home, name string, a agent.Actor) (connection, error) {
	var file struct {
		Version     int                   `yaml:"version"`
		Connections map[string]connection `yaml:"connections"`
	}
	f, err := os.OpenFile(filepath.Join(home, "connections.yaml"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return connection{}, errors.New("connection_unavailable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 65536 ||
		info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return connection{}, errors.New("connection_unsafe")
	}
	dec := yaml.NewDecoder(io.LimitReader(f, 65537))
	dec.KnownFields(true)
	if dec.Decode(&file) != nil || file.Version != 1 || dec.Decode(new(any)) != io.EOF {
		return connection{}, errors.New("connection_invalid")
	}

	c, ok := file.Connections[a.Connection]
	if !ok || c.Actor != name || c.Driver != a.Agent.Driver || c.Identity != a.Identity || c.Role != a.Role || c.Model != a.Agent.Model {
		return connection{}, errors.New("connection_denied")
	}
	for _, network := range a.Networks {
		if !slices.Contains(c.Networks, network) {
			return connection{}, errors.New("connection_denied")
		}
	}
	// The host must approve each requested tool for this profile.
	if len(a.Networks) != 0 {
		for _, tool := range a.Agent.MCP["manager"] {
			if !slices.Contains(c.MCP["manager"], tool) || tool == "shell" && c.Shell == nil {
				return connection{}, errors.New("connection_denied")
			}
		}
	}
	c.Name = a.Connection
	return c, c.validate()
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
	data, err := json.Marshal([]any{"inbox-v1", a.Agent.Model, profile})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Check verifies the local engine without passing a prompt or probing an account.
func Check(ctx context.Context, home, name string, a agent.Actor) error {
	_, err := Probe(ctx, home, name, a)
	return err
}

// Probe exposes only the approved alias. A successful version check says
// nothing about the remote provider's credentials or remaining quota.
// Satisfies: F2.14.
func Probe(ctx context.Context, home, name string, a agent.Actor) (string, error) {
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
	if err := c.ready(ctx); err != nil {
		return "", err
	}
	return c.Name, nil
}

func (c connection) ready(ctx context.Context) error {
	if c.Driver == "docker-agent" || c.Driver == "claude-code" || c.Driver == "codex-cli" {
		check, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		err := c.probeEngine(check)
		if check.Err() != nil {
			return errors.New("check_interrupted")
		}
		if err != nil {
			return errors.New("engine_unavailable")
		}
	}
	return nil
}

func (c connection) native() bool {
	return c.Driver == "claude-code" || c.Driver == "codex-cli"
}

func (c connection) validate() error {
	for project, terminal := range c.Terminals {
		_, duplicate := c.Development[project]
		if duplicate || !volume.ValidName(project) || !terminal.Valid() || c.Shell == nil || !slices.Contains(c.MCP["manager"], "shell") {
			return errors.New("connection_invalid")
		}
	}
	if len(c.Engines) > 0 && (c.Driver != "docker-agent" && !c.native() || !c.validEngines()) {
		return errors.New("connection_invalid")
	}
	for project, checkout := range c.Development {
		if checkout.ReviewPeer != "" && (!c.native() || checkout.ReviewPeer == c.Actor || !volume.ValidName(checkout.ReviewPeer)) {
			return errors.New("connection_invalid")
		}
		if !volume.ValidName(project) || c.Shell == nil || !c.Shell.Persist || !checkout.Valid() {
			return errors.New("connection_invalid")
		}
	}
	if c.native() {
		// No Docker fallback, live terminal or networked shell on a native profile.
		granted := slices.Contains(c.MCP["manager"], "shell")
		if granted != (c.Shell != nil) || len(c.Terminals) != 0 ||
			granted && (*c.Shell != (shell.Config{Persist: true}) || len(c.Development) == 0) {
			return errors.New("connection_invalid")
		}
	} else if c.Shell != nil && (c.Driver != "docker-agent" || !c.Shell.Valid()) {
		return errors.New("connection_invalid")
	}
	for name, storage := range c.Volumes {
		if !volume.ValidName(name) || !storage.Valid() || storage.Project != "" && storage.Project != name {
			return errors.New("connection_invalid")
		}
	}
	switch c.Driver {
	case "docker-agent", "claude-code", "codex-cli":
		if c.Driver == "docker-agent" {
			if _, err := c.envFile(); err != nil {
				return err
			}
		}
		info, err := os.Stat(c.ConfigDir)
		if c.Model == "" || !executable(c.Executable) || !filepath.IsAbs(c.ConfigDir) || err != nil || !info.IsDir() || c.Socket != "" || c.AnswerReader != "" {
			return errors.New("connection_invalid")
		}
	case "cortexos":
		info, err := os.Lstat(c.Socket)
		if c.Model != "" || !filepath.IsAbs(c.Socket) || err != nil || info.Mode()&os.ModeSocket == 0 ||
			!executable(c.AnswerReader) || c.Executable != "" || c.ConfigDir != "" {
			return errors.New("connection_invalid")
		}
	default:
		return errors.New("connection_invalid")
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
		// Explicit model grants share exactly the original Actor workspace.
		// Keep them in the admission and tool binding, outside the storage key.
		profile.Engines = nil
		// Adding a terminal to one project must not orphan other workspaces.
		profile.Terminals = nil
		key := []any{"work-v1", project, a.Agent.Model, profile}
		if config.Terminal.Workspace != "" {
			key = append(key, config.Terminal)
		}
		// Leave the key for existing callers byte-for-byte unchanged.
		if workspaceScope != "" {
			key = append(key, workspaceScope)
		}
		data, err := json.Marshal(key)
		if err != nil {
			return shell.Config{}, false
		}
		config = config.Bind(home, sha256.Sum256(data))
	}
	return config, true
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
	data, err := json.Marshal(profile)
	return BoundStorage{Storage: v, Profiles: sha256.Sum256(data)}, err == nil
}

// Callers cannot inject additional execution options.
func decode(data []byte, target any) bool {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(target) == nil && dec.Decode(new(any)) == io.EOF
}
