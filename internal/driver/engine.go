package driver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"manager/agent"
)

// Only the private connection may grant a second engine the Actor's tools
// and working copy. A request can select the name, never a login or path.
// Satisfies: S1.20.3.
type engineLogin struct {
	Executable string `yaml:"executable"`
	ConfigDir  string `yaml:"config_dir"`
	Keychain   string `yaml:"keychain,omitempty"`
	Share      bool   `yaml:"share_runner_access"`
}

var errEngine = errors.New("engine_unavailable")

// Resolve the provider process separately from the registered Actor used
// to bind storage. Never try another engine on a quota or login failure.
func engineProfiles(home, name string, a agent.Actor, engine string) ([]connection, string, error) {
	profiles, err := load(home, name, a)
	if err != nil || engine == "" || engine == a.Agent.Driver {
		return profiles, "", err
	}
	if !a.Agent.ModelTask() || a.Agent.Model != "" || len(profiles) == 0 || (engine != "codex" && engine != "claude") {
		return nil, "", errEngine
	}
	base := make([]connection, len(profiles))
	copy(base, profiles)
	for i := range profiles {
		c := &profiles[i]
		login, ok := c.Engines[engine]
		if !ok || !login.Share {
			return nil, "", errEngine
		}
		c.primary = &base[i]
		c.Driver, c.Executable, c.ConfigDir, c.Keychain = engine, login.Executable, login.ConfigDir, login.Keychain
		if err := c.validate(); err != nil {
			return nil, "", errEngine
		}
	}
	raw, err := json.Marshal([][]connection{base, profiles})
	if err != nil {
		return nil, "", errEngine
	}
	sum := sha256.Sum256(raw)
	return profiles, hex.EncodeToString(sum[:]), nil
}

// Pin the complete private connection, including the operator's approved
// alternatives, across session turns. A login change ends the session.
func (c connection) sessionBinding() connection {
	if c.primary != nil {
		return *c.primary
	}
	return c
}

// EnginePermitted rechecks the private grant before every tool call.
func EnginePermitted(home, name string, a agent.Actor, engine, binding string) bool {
	_, current, err := engineProfiles(home, name, a, engine)
	return err == nil && current == binding
}

// Engines returns only approved names, never private connection details.
func Engines(home, name string, a agent.Actor) []string {
	if !a.Agent.ModelTask() {
		return nil
	}
	out := []string{a.Agent.Driver}
	for _, engine := range []string{"codex", "claude"} {
		if engine != a.Agent.Driver {
			if _, _, err := engineProfiles(home, name, a, engine); err == nil {
				out = append(out, engine)
			}
		}
	}
	return out
}

func ProbeEngine(ctx context.Context, home, name string, a agent.Actor, engine string) (string, error) {
	profiles, _, err := engineProfiles(home, name, a, engine)
	if err != nil {
		return "", err
	}
	readyProfiles, err := ready(ctx, profiles)
	if ctx.Err() != nil {
		return "", errors.New("check_interrupted")
	}
	if err != nil {
		return "", err
	}
	return readyProfiles[0].Name, nil
}
