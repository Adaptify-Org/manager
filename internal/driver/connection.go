// Package driver resolves host-approved connections and runs application tasks.
// A Codex task uses a fresh session and returns only a checked answer.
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
	"regexp"
	"runtime"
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
	Development  map[string]shell.Checkout `yaml:"development" json:",omitempty"`
	Shell        *shell.Config             `yaml:"shell" json:",omitempty"`
	Volumes      map[string]volume.Storage `yaml:"volumes"`
	Name         string                    `yaml:"-"`
	Networks     []string                  `yaml:"networks"`
	MCP          map[string][]string       `yaml:"mcp"`
	Driver       string                    `yaml:"driver"`
	Actor        string                    `yaml:"actor"`
	Identity     string                    `yaml:"identity"`
	Role         string                    `yaml:"role"`
	Executable   string                    `yaml:"executable"`
	ConfigDir    string                    `yaml:"config_dir"`
	Keychain     string                    `yaml:"keychain"`
	Socket       string                    `yaml:"socket"`
	AnswerReader string                    `yaml:"answer_reader"`
}

func load(home, name string, a agent.Actor) ([]connection, error) {
	var file struct {
		Version     int                   `yaml:"version"`
		Connections map[string]connection `yaml:"connections"`
	}
	f, err := os.OpenFile(filepath.Join(home, "connections.yaml"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("connection_unavailable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 65536 ||
		info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, errors.New("connection_unsafe")
	}
	dec := yaml.NewDecoder(io.LimitReader(f, 65537))
	dec.KnownFields(true)
	if dec.Decode(&file) != nil || file.Version != 1 || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("connection_invalid")
	}
	var profiles []connection
	for _, key := range a.Connection {
		c, ok := file.Connections[key]
		if !ok || c.Actor != name || c.Driver != a.Agent.Driver || c.Identity != a.Identity || c.Role != a.Role {
			return nil, errors.New("connection_denied")
		}
		for _, network := range a.Networks {
			if !slices.Contains(c.Networks, network) {
				return nil, errors.New("connection_denied")
			}
		}
		// A Compose edit must never turn a login into an unattended tool
		// grant. The host approves each requested tool for this profile.
		for _, tool := range a.Agent.MCP["manager"] {
			if len(a.Networks) != 0 && !slices.Contains(c.MCP["manager"], tool) {
				return nil, errors.New("connection_denied")
			}
		}
		if err := c.validate(); err != nil {
			return nil, err
		}
		if slices.Contains(a.Agent.MCP["manager"], "shell") && len(a.Networks) > 0 &&
			(c.Shell == nil || len(profiles) > 0 && (*c.Shell != *profiles[0].Shell || !maps.Equal(c.Development, profiles[0].Development))) {
			return nil, errors.New("connection_denied")
		}
		c.Name = key
		profiles = append(profiles, c)
	}
	return profiles, nil
}

func executable(path string) bool {
	info, err := os.Stat(path)
	return filepath.IsAbs(path) && err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}

// Permits checks the private host policy without starting a login probe.
func Permits(home, name string, a agent.Actor) bool {
	_, err := load(home, name, a)
	return err == nil
}

// InboxBinding pins every approved fallback, including profiles that are
// temporarily logged out. Reading a mailbox must never probe the provider.
// Satisfies: S1.7.2.
func InboxBinding(home, name string, a agent.Actor) string {
	profiles, err := load(home, name, a)
	if err != nil {
		return ""
	}
	return inboxBinding(a, profiles)
}

func inboxBinding(a agent.Actor, profiles []connection) string {
	if !a.Agent.ModelTask() || len(profiles) == 0 || len(a.Networks) == 0 || !slices.Contains(a.Agent.MCP["manager"], "inbox") {
		return ""
	}
	data, err := json.Marshal([]any{"inbox-v1", a.Agent.Model, profiles})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Check resolves the exact binding and verifies the provider login without
// passing task input or returning account details to the application.
func Check(ctx context.Context, home, name string, a agent.Actor) error {
	_, err := Probe(ctx, home, name, a)
	return err
}

// Probe exposes only the first locally usable profile alias. Use the same
// ordered validation and login checks as a task, without submitting input.
// Satisfies: F2.14.
func Probe(ctx context.Context, home, name string, a agent.Actor) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	profiles, err := connect(ctx, home, name, a)
	if ctx.Err() != nil {
		return "", errors.New("check_interrupted")
	}
	if err != nil || len(profiles) == 0 {
		return "", err
	}
	return profiles[0].Name, nil
}

func connect(ctx context.Context, home, name string, a agent.Actor) ([]connection, error) {
	if a.Agent.Driver == "mcp" {
		return nil, errors.New("client_required")
	}
	if a.Agent.Driver == "echo" {
		return nil, nil
	}
	profiles, err := load(home, name, a)
	if err != nil {
		return nil, err
	}
	return ready(ctx, profiles)
}

var serviceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

func (c connection) validate() error {
	for project, checkout := range c.Development {
		if !volume.ValidName(project) || c.Shell == nil || !c.Shell.Persist || !checkout.Valid() {
			return errors.New("connection_invalid")
		}
	}
	if c.Shell != nil && (c.Driver != "codex" && c.Driver != "claude" || !c.Shell.Valid()) {
		return errors.New("connection_invalid")
	}
	for name, storage := range c.Volumes {
		if !volume.ValidName(name) || !storage.Valid() || storage.Project != "" && storage.Project != name {
			return errors.New("connection_invalid")
		}
	}
	if c.Keychain != "" && (c.Driver != "claude" || runtime.GOOS != "darwin" || !serviceName.MatchString(c.Keychain)) {
		return errors.New("connection_invalid")
	}
	switch c.Driver {
	case "claude", "codex":
		info, err := os.Stat(c.ConfigDir)
		if !executable(c.Executable) || !filepath.IsAbs(c.ConfigDir) || err != nil || !info.IsDir() || c.Socket != "" || c.AnswerReader != "" {
			return errors.New("connection_invalid")
		}
	case "cortexos":
		info, err := os.Lstat(c.Socket)
		if !filepath.IsAbs(c.Socket) || err != nil || info.Mode()&os.ModeSocket == 0 ||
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
	profiles, err := load(home, name, a)
	if err != nil || len(profiles) == 0 || !slices.Contains(a.Agent.MCP["manager"], "shell") || len(a.Networks) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(profiles[0].Development))
}

// Shell requires the same private engine and image on every fallback.
// Reload the binding for every command, including an existing session.
// Satisfies: F1.19, F1.20, S1.20.1.
func Shell(home, name, project, workspaceScope string, a agent.Actor) (shell.Config, bool) {
	profiles, err := load(home, name, a)
	if err != nil || len(profiles) == 0 || !a.Agent.ModelTask() ||
		len(a.Networks) == 0 || !slices.Contains(a.Agent.MCP["manager"], "shell") {
		return shell.Config{}, false
	}
	config := *profiles[0].Shell
	if workspaceScope != "" && project != "" {
		config.Checkout = profiles[0].Development[project]
	}
	if config.Persist {
		// The validated profiles include Actor, Identity, Role, image and
		// login paths. A different fallback set cannot inherit old notes.
		key := []any{"work-v1", project, a.Agent.Model, profiles}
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

// BoundStorage pins a file decision to the configured provider profiles
// without including credentials or unrelated volumes in the decision.
type BoundStorage struct {
	volume.Storage
	Profiles [sha256.Size]byte
}

// Storage resolves one approved alias. Every possible fallback must agree
// on the folder and file list. Never choose a different root on retry.
// Satisfies: F1.17.
func Storage(home, name string, a agent.Actor, source string) (BoundStorage, bool) {
	profiles, err := load(home, name, a)
	if err != nil || len(profiles) == 0 {
		return BoundStorage{}, false
	}
	v, ok := profiles[0].Volumes[source]
	if !ok {
		return BoundStorage{}, false
	}
	for i, c := range profiles {
		other := c.Volumes[source]
		if !slices.Contains(c.MCP["manager"], "read") || other.Project != v.Project || other.Root != v.Root || !slices.Equal(other.Files, v.Files) {
			return BoundStorage{}, false
		}
		profiles[i].Volumes = nil
	}
	data, err := json.Marshal(profiles)
	return BoundStorage{Storage: v, Profiles: sha256.Sum256(data)}, err == nil
}

// All bindings have been checked. Probe only until a login is available.
func ready(ctx context.Context, profiles []connection) ([]connection, error) {
	check, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for i, c := range profiles {
		if check.Err() != nil {
			break
		}
		switch c.Driver {
		case "codex":
			if _, err := c.command(check, nil, nil, c.Executable, "login", "status"); err != nil {
				continue
			}
		case "claude":
			if c.Keychain != "" {
				if _, err := c.command(check, nil, nil, "/usr/bin/security", "find-generic-password", "-s", c.Keychain); err != nil {
					continue
				}
			}
			args := append(c.claudeAuth(), "auth", "status", "--json")
			out, err := c.command(check, nil, nil, c.Executable, args...)
			var state struct {
				LoggedIn bool `json:"loggedIn"`
			}
			if err != nil || json.Unmarshal(out, &state) != nil || !state.LoggedIn {
				continue
			}
		}
		return profiles[i:], nil
	}
	return nil, errors.New("login_required")
}

// Callers cannot inject additional execution options.
func decode(data []byte, target any) bool {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(target) == nil && dec.Decode(new(any)) == io.EOF
}
