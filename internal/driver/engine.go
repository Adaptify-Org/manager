package driver

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"manager/agent"
)

// A selector can only choose a native model on the approved client
// profile. It cannot change the executable, login directory or tools.
// Satisfies: S1.20.3, F1.10.
type engineGrant struct {
	Model string `yaml:"model"`
	Share bool   `yaml:"share_runner_access"`
}

var errEngine = errors.New("engine_unavailable")

// Native selectors name the exact model within one provider, never another
// profile. Keep the two existing Docker aliases distinct on the wire.
func NativeSelector(alias string) bool {
	slug, ok := strings.CutPrefix(alias, "model:")
	return ok && agent.ValidModel("native/"+slug)
}

func (c connection) validEngines() bool {
	hasDefault := false
	for alias, grant := range c.Engines {
		if !grant.Share || !agent.ValidModel(grant.Model) {
			return false
		}
		provider, slug, _ := strings.Cut(grant.Model, "/")
		if c.native() {
			if alias != "model:"+slug || c.Driver == "claude-code" && provider != "anthropic" || c.Driver == "codex-cli" && provider != "openai" {
				return false
			}
			hasDefault = hasDefault || grant.Model == c.Model
			continue
		}
		codex := alias == "codex" && (provider == "openai" || provider == "chatgpt")
		claude := alias == "claude" && provider == "anthropic"
		if !codex && !claude {
			return false
		}
		hasDefault = hasDefault || grant.Model == c.Model
	}
	return hasDefault
}

// Engines lists only host-approved selectors, with the default first.
// An unconfigured Actor advertises no selection capability.
func Engines(home, name string, a agent.Actor) []string {
	if !a.Agent.ModelTask() {
		return nil
	}
	c, err := load(home, name, a)
	if err != nil || len(c.Engines) == 0 {
		return nil
	}
	return c.aliases()
}

func (c connection) aliases() []string {
	out := []string{c.defaultEngine()}
	for alias := range c.Engines {
		if alias != out[0] {
			out = append(out, alias)
		}
	}
	slices.Sort(out[1:])
	return out
}

func (c connection) defaultEngine() string {
	for alias, grant := range c.Engines {
		if grant.Model == c.Model {
			return alias
		}
	}
	return ""
}

// Bind approvals to the alias and the current private profile even for
// implicit use of an opted-in default. An old single-model Actor keeps
// its original approval scope.
func (c connection) engineKey(alias string) (string, error) {
	if alias == "" && len(c.Engines) == 0 {
		return "", nil
	}
	if _, ok := c.Engines[alias]; !ok {
		return "", errEngine
	}
	key := c.binding()
	if key == "" {
		return "", errEngine
	}
	sum := sha256.Sum256([]byte(alias + ":" + key))
	return hex.EncodeToString(sum[:]), nil
}

// EnginePermitted rechecks the grant at admission and on each tool call.
func EnginePermitted(home, name string, a agent.Actor, alias, binding string) bool {
	c, err := load(home, name, a)
	if err != nil {
		return false
	}
	current, err := c.engineKey(alias)
	return err == nil && current == binding
}

// Model is the effective model for this task, independent of the Actor's
// original definition and workspace identity.
func (t *Task) Model() string {
	if t.Engine != "" {
		return t.profile.Engines[t.Engine].Model
	}
	return t.profile.Model
}

// ModelChoices exposes only granted names and models, never profile details.
// A fixed profile has a single choice with no selector.
type ModelChoice struct{ Alias, Model string }

func ModelChoices(home, name string, a agent.Actor) []ModelChoice {
	c, err := load(home, name, a)
	if err != nil || !a.Agent.ModelTask() {
		return nil
	}
	if len(c.Engines) == 0 {
		return []ModelChoice{{Model: c.Model}}
	}
	var choices []ModelChoice
	for _, alias := range c.aliases() {
		choices = append(choices, ModelChoice{alias, c.Engines[alias].Model})
	}
	return choices
}
