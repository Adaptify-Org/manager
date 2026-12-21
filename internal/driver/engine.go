package driver

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"manager/agent"
)

// Account is one approved account as inspect shows it: its name, its
// provider and whether it serves the Actor's own model. It holds names
// only, so it is safe to show. A request can name it but cannot change its
// executable, login folder or tools.
// Satisfies: S1.20.3, F1.10.
type Account struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Default  bool   `json:"default,omitempty"`
}

// A task's model is refused before a Process exists when no approved
// account serves its provider, or when the account that serves it is
// signed out. no_account is one word for an account the connection does
// not list, one on another provider and one it no longer approves, so a
// request never learns what the private file holds. A check that cannot
// answer keeps engine_unavailable.
var (
	errNoAccount    = fail("model_unavailable", "no_account")
	errCheck        = fail("engine_unavailable", "check_failed")
	errNoCredential = fail("engine_unavailable", "no_credential")
)

// signedOut names the selected account that needs a sign-in, so the
// operator knows which one and the application can pick another model.
func signedOut(name string) error {
	return &failure{code: "model_unavailable", cause: Cause{Reason: "signed_out", Account: name}}
}

// forAccount names the account a failed check was for beside the failure's
// own code and reason. A signed-out login reads signed_out.
func forAccount(err error, name string) error {
	var f *failure
	switch {
	case err == nil || name == "":
		return err
	case errors.As(err, &f):
		named := *f
		named.cause.Account = name
		return &named
	case errors.Is(err, errLogin):
		return &failure{code: err.Error(), cause: Cause{Reason: "signed_out", Account: name}}
	}
	// The one other plain failure of a check is check_interrupted.
	return &failure{code: err.Error(), cause: Cause{Reason: "interrupted", Account: name}}
}

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ValidName accepts an account name: a lowercase letter, then up to 31
// lowercase letters, digits or hyphens.
func ValidName(name string) bool { return namePattern.MatchString(name) }

// providerPattern is the provider part of agent.ValidModel.
var providerPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// providerOf is the provider part of a provider/model name.
func providerOf(model string) string {
	provider, _, _ := strings.Cut(model, "/")
	return provider
}

// valid checks what an account declares about itself: a provider in
// the form of a model's provider part, and for a Claude CLI login the
// anthropic provider alone, so it takes only anthropic/ models.
func (login account) valid() bool {
	// A native client signs in to one provider and serves only its models.
	own := map[string]string{"claude": "anthropic", "claude-code": "anthropic", "codex-cli": "openai"}[login.Driver]
	return providerPattern.MatchString(login.Provider) && (own == "" || login.Provider == own)
}

// Accounts lists the host-approved accounts in the operator's order and
// marks the one that serves the Actor's own model. An Actor without a
// model lists none.
func Accounts(home, name string, a agent.Actor) []Account {
	if !a.Agent.ModelTask() {
		return nil
	}
	c, err := load(home, name, a)
	if err != nil {
		return nil
	}
	var out []Account
	for _, account := range c.Accounts {
		out = append(out, Account{Name: account, Provider: c.logins[account].Provider, Default: account == c.account})
	}
	return out
}

// on is the connection as the named approved account runs the model: on
// that account's engine, executable and login folder alone.
func (c connection) on(name, model string) connection {
	login := c.logins[name]
	c.account, c.provider = name, login.Provider
	c.Driver, c.Executable, c.ConfigDir, c.Model = login.Driver, login.Executable, login.ConfigDir, model
	return c
}

// serve selects the account for a task's model: the first approved account
// in the operator's order whose provider is the model's, or the named one
// when the request names an account. An account's own key or login never
// serves another provider's model, even when its env file holds that key.
func (c connection) serve(model, account string) (string, error) {
	for _, name := range c.Accounts {
		if c.logins[name].Provider == providerOf(model) && (account == "" || account == name) {
			return name, nil
		}
	}
	return "", errNoAccount
}

// login is what this task's engine runs on: the selected account alone,
// so one account's login never serves another account's turn. A task
// without an account, such as a CortexOS review, runs on its connection.
func (t *Task) login() connection {
	if t.Account == "" {
		return t.profile
	}
	return t.profile.on(t.Account, t.model)
}

// accountKey binds approvals to the account, the model and that account's
// binding: every grant of the connection, the account as the file declares
// it and the stamps of its executable and env file. Other accounts stay
// out, so adding or removing one keeps this account's approvals. A
// CortexOS socket has no account and no such scope.
func (c connection) accountKey(name, model string) (string, error) {
	if c.Driver == "cortexos" {
		return "", nil
	}
	login, ok := c.logins[name]
	if !ok {
		return "", errNoAccount
	}
	alone := c.on(name, model)
	alone.Accounts, alone.logins = nil, nil
	binding := alone.binding()
	data, err := json.Marshal([]any{name, login, model, binding})
	if binding == "" || err != nil {
		return "", errNoAccount
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// AccountPermitted rechecks the grant at admission and on each tool call.
func AccountPermitted(home, name string, a agent.Actor, account, model, binding string) bool {
	c, err := load(home, name, a)
	if err != nil {
		return false
	}
	current, err := c.accountKey(account, model)
	return err == nil && current == binding
}

// Model is the effective model for this task, independent of the Actor's
// original definition and workspace identity: the connection's own for a
// task that picked none.
func (t *Task) Model() string { return cmp.Or(t.model, t.profile.Model) }

// OnDefault reports whether the task runs the Actor's own model on the
// account that serves it, the only one an Agent kept online serves.
func (t *Task) OnDefault() bool { return t.Account == t.profile.account && t.model == t.profile.Model }

// ModelChoices exposes only granted names and models, never profile details.
// A fixed profile has a single choice with no selector.
type ModelChoice struct{ Alias, Model string }

func ModelChoices(home, name string, a agent.Actor) []ModelChoice {
	c, err := load(home, name, a)
	if err != nil || !a.Agent.ModelTask() {
		return nil
	}
	choices := []ModelChoice{{Model: c.Model}}
	for _, model := range c.Models {
		if model != c.Model {
			choices = append(choices, ModelChoice{model, model})
		}
	}
	return choices
}
