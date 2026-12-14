package driver

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"

	"manager/agent"
)

// Provider is one account with one model, the intelligence that runs an
// Actor's turn. A request selects it by name; the first is the default.
// It holds names only, so it is safe to show. It cannot change the
// executable, login directory or tools.
// Satisfies: S1.20.3, F1.10.
type Provider struct {
	Name    string `yaml:"name" json:"name"`
	Account string `yaml:"account" json:"account"`
	Model   string `yaml:"model" json:"model"`
}

var errEngine = errors.New("engine_unavailable")

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ValidName accepts an account or provider name: a lowercase letter, then
// up to 31 lowercase letters, digits or hyphens.
func ValidName(name string) bool { return namePattern.MatchString(name) }

// Each name and each model appears once. All providers share one account,
// so a model names one provider. The Claude CLI runs only Anthropic models.
func (c connection) validProviders() bool {
	names, models := map[string]bool{}, map[string]bool{}
	for _, p := range c.Providers {
		if !ValidName(p.Name) || !ValidName(p.Account) || !agent.ValidModel(p.Model) || names[p.Name] || models[p.Model] ||
			c.Driver == "claude" && !strings.HasPrefix(p.Model, "anthropic/") {
			return false
		}
		names[p.Name], models[p.Model] = true, true
	}
	return true
}

// Providers lists the host-approved providers, the default first. An
// Actor without a model lists none.
func Providers(home, name string, a agent.Actor) []Provider {
	if !a.Agent.ModelTask() {
		return nil
	}
	c, err := load(home, name, a)
	if err != nil {
		return nil
	}
	return c.Providers
}

func (c connection) provider(name string) (Provider, bool) {
	for _, p := range c.Providers {
		if p.Name == name {
			return p, true
		}
	}
	return Provider{}, false
}

func (c connection) aliases() []string {
	var out []string
	for _, p := range c.Providers {
		out = append(out, p.Name)
	}
	return out
}

func (c connection) defaultEngine() string {
	if len(c.Providers) == 0 {
		return ""
	}
	return c.Providers[0].Name
}

// Bind approvals to the provider name and the current private profile,
// whose account fields and models are resolved, even for implicit use of
// the default. A CortexOS socket has no provider and no such scope.
func (c connection) engineKey(name string) (string, error) {
	if name == "" && len(c.Providers) == 0 {
		return "", nil
	}
	if _, ok := c.provider(name); !ok {
		return "", errEngine
	}
	key := c.binding()
	if key == "" {
		return "", errEngine
	}
	sum := sha256.Sum256([]byte(name + ":" + key))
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
	if p, ok := t.profile.provider(t.Engine); ok {
		return p.Model
	}
	return t.profile.Model
}

// Account names the login that serves this task, never its paths.
func (t *Task) Account() string {
	p, _ := t.profile.provider(t.Engine)
	return p.Account
}
