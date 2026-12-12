// Package driver resolves host-approved connections and runs application tasks.
// A Codex task uses a fresh session and returns only a checked answer.
// Satisfies: F1.8, F1.9.
package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"manager/agent"
)

// Connections live in the private project directory. A Compose file can
// request a name but cannot choose an executable, profile or operator socket.
type connection struct {
	Driver       string `yaml:"driver"`
	Actor        string `yaml:"actor"`
	Identity     string `yaml:"identity"`
	Role         string `yaml:"role"`
	Executable   string `yaml:"executable"`
	ConfigDir    string `yaml:"config_dir"`
	Socket       string `yaml:"socket"`
	AnswerReader string `yaml:"answer_reader"`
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
	if !ok || c.Actor != name || c.Driver != a.Agent.Driver || c.Identity != a.Identity || c.Role != a.Role {
		return connection{}, errors.New("connection_denied")
	}
	return c, nil
}

func executable(path string) bool {
	info, err := os.Stat(path)
	return filepath.IsAbs(path) && err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}

// Check resolves the exact binding and verifies the provider login without
// passing task input or returning account details to the application.
func Check(ctx context.Context, home, name string, a agent.Actor) error {
	_, err := connect(ctx, home, name, a)
	return err
}

func connect(ctx context.Context, home, name string, a agent.Actor) (connection, error) {
	if a.Agent.Driver == "echo" {
		return connection{}, nil
	}
	c, err := load(home, name, a)
	if err != nil {
		return connection{}, err
	}
	switch c.Driver {
	case "claude", "codex":
		info, err := os.Stat(c.ConfigDir)
		if !executable(c.Executable) || !filepath.IsAbs(c.ConfigDir) || err != nil || !info.IsDir() || c.Socket != "" || c.AnswerReader != "" {
			return connection{}, errors.New("connection_invalid")
		}
		check, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if c.Driver == "codex" {
			if _, err := c.command(check, nil, nil, c.Executable, "login", "status"); err != nil {
				return connection{}, errors.New("login_required")
			}
			return c, nil
		}
		out, err := c.command(check, nil, nil, c.Executable, "auth", "status", "--json")
		var state struct {
			LoggedIn bool `json:"loggedIn"`
		}
		if err != nil || json.Unmarshal(out, &state) != nil || !state.LoggedIn {
			return connection{}, errors.New("login_required")
		}
	case "cortexos":
		info, err := os.Lstat(c.Socket)
		if !filepath.IsAbs(c.Socket) || err != nil || info.Mode()&os.ModeSocket == 0 ||
			!executable(c.AnswerReader) || c.Executable != "" || c.ConfigDir != "" {
			return connection{}, errors.New("connection_invalid")
		}
	default:
		return connection{}, errors.New("connection_invalid")
	}
	return c, nil
}

// Callers cannot inject additional execution options.
func decode(data []byte, target any) bool {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(target) == nil && dec.Decode(new(any)) == io.EOF
}
