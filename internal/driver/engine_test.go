package driver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An account declares its provider in the form of a model's provider part,
// and a Claude CLI login declares anthropic alone. A model takes the first
// approved account of its provider in the operator's order, or the one the
// request names. No account serves another provider's model, whatever key
// its env file holds.
// Verifies: S1.20.3, F1.10.
func TestAccountSelection(t *testing.T) {
	for _, k := range []struct {
		login account
		valid bool
	}{
		{account{Provider: "openai", Driver: "docker-agent"}, true},
		{account{Provider: "chatgpt", Driver: "docker-agent"}, true},
		{account{Provider: "amazon-bedrock", Driver: "docker-agent"}, true},
		{account{Provider: "anthropic", Driver: "claude"}, true},
		{account{Provider: "openai", Driver: "claude"}, false},
		{account{Driver: "docker-agent"}, false},
		{account{Provider: "Open AI", Driver: "docker-agent"}, false},
		{account{Provider: "openai/gpt-5", Driver: "docker-agent"}, false},
	} {
		if k.login.valid() != k.valid {
			t.Error("account check", k.login)
		}
	}
	c := connection{Accounts: []string{"work", "spare", "cli", "plus"}, logins: map[string]account{
		"work": {Provider: "openai"}, "spare": {Provider: "openai"}, "cli": {Provider: "anthropic", Driver: "claude"}, "plus": {Provider: "chatgpt"},
	}}
	for _, k := range []struct{ model, account, want string }{
		{"openai/gpt-5", "", "work"},
		{"openai/gpt-5-mini", "", "work"},
		{"openai/gpt-5-mini", "spare", "spare"},
		{"anthropic/claude-test", "", "cli"},
		{"chatgpt/gpt-5", "", "plus"},
		{"anthropic/claude-test", "work", ""},
		{"openai/gpt-5", "cli", ""},
		{"openai/gpt-5", "missing", ""},
		{"google/gemini-test", "", ""},
	} {
		got, err := c.serve(k.model, k.account)
		if got != k.want || (err == nil) != (k.want != "") || err != nil && (err.Error() != "model_unavailable" || CauseOf(err).Reason != "no_account") {
			t.Error("selection", k, got, err)
		}
	}
}

// An Agent kept online writes its teams, with and without tools, for the
// Actor's own model alone, as a one-shot task on that model writes them. A
// task on another model runs in a process of its own with that model.
// Verifies: S1.20.3, S1.9.1.
func TestModelTeams(t *testing.T) {
	c := connection{Accounts: []string{"main"}, logins: map[string]account{"main": {Provider: "openai", Driver: "docker-agent"}}}.on("main", "openai/gpt-5")
	dir := filepath.Join(t.TempDir(), "teams")
	m := MCP{Executable: "/private/manager", Tools: []string{"list"}}
	names, err := c.writeTeams(dir, m, "")
	if err != nil || strings.Join(names, ",") != "plain,tools" {
		t.Fatal(names, err)
	}
	model := func(config []byte) (string, int) {
		var team struct {
			Agents map[string]struct {
				Model    string
				Toolsets []json.RawMessage
			}
		}
		if err := json.Unmarshal(config, &team); err != nil {
			t.Fatal(err)
		}
		return team.Agents["root"].Model, len(team.Agents["root"].Toolsets)
	}
	for _, tools := range []MCP{{}, m} {
		task := Task{profile: c, Account: "main", model: "openai/gpt-5", MCP: tools}
		oneShot, err := task.agentConfig()
		if err != nil {
			t.Fatal(err)
		}
		resident, err := os.ReadFile(filepath.Join(dir, task.teamName()+".yaml"))
		if err != nil || string(resident) != string(oneShot) || !task.OnDefault() {
			t.Fatal("resident and one-shot teams differ", err)
		}
		if got, toolsets := model(resident); got != "openai/gpt-5" || toolsets != len(tools.Tools) {
			t.Fatal(got, toolsets)
		}
	}
	other := Task{profile: c, Account: "main", model: "openai/gpt-5-mini", MCP: m}
	config, err := other.agentConfig()
	if got, _ := model(config); err != nil || got != "openai/gpt-5-mini" || other.OnDefault() {
		t.Fatal("a task on another model", got, err)
	}
}

// Verifies: S1.9.4.
func TestWorkflowTeams(t *testing.T) {
	c := connection{Model: "openai/gpt-5"}
	m := MCP{Executable: "/private/manager", Tools: []string{"shell"}}
	for _, workflow := range []string{"freehand", "direct"} {
		dir := filepath.Join(t.TempDir(), "teams")
		if _, err := c.writeTeams(dir, m, workflow); err != nil {
			t.Fatal(err)
		}
		for _, tools := range []MCP{{}, m} {
			task := Task{profile: c, workflow: workflow, MCP: tools}
			oneShot, err := task.agentConfig()
			if err != nil {
				t.Fatal(err)
			}
			resident, err := os.ReadFile(filepath.Join(dir, task.teamName()+".yaml"))
			if err != nil || string(resident) != string(oneShot) {
				t.Fatal("workflow differs", err)
			}
			var team struct {
				Agents map[string]struct{ Instruction string }
			}
			if err := json.Unmarshal(oneShot, &team); err != nil {
				t.Fatal(err)
			}
			guide := team.Agents["root"].Instruction
			if !strings.HasPrefix(guide, instruction) || (guide == instruction) != (workflow == "direct") ||
				strings.Contains(guide, "shell") != (workflow == "freehand" && len(tools.Tools) > 0) ||
				strings.Contains(string(oneShot), "toolsets") != (len(tools.Tools) > 0) {
				t.Fatal("unexpected instructions or tool grants", string(oneShot))
			}
		}
	}
}

// A native client runs a listed model of its own provider on its own
// account, and the list never reaches another provider.
// Verifies: S1.9.3, S1.20.3.
func TestNativeModelChoice(t *testing.T) {
	for _, tt := range []struct{ driver, provider, other string }{{"claude-code", "anthropic", "openai"}, {"codex-cli", "openai", "anthropic"}} {
		login := account{Provider: tt.provider, Driver: tt.driver}
		if !login.valid() || (account{Provider: tt.other, Driver: tt.driver}).valid() {
			t.Fatal(tt.driver, "provider not bound to the client")
		}
		file := connectionsFile{Accounts: map[string]account{"main": login}}
		c := connection{Accounts: []string{"main"}, Models: []string{tt.provider + "/other"}}
		if err := c.resolve(file); err != nil {
			t.Fatal(tt.driver, err)
		}
		name, err := c.serve(tt.provider+"/other", "")
		task := Task{profile: c.on("main", tt.provider+"/default"), Account: name, model: tt.provider + "/other"}
		args, argErr := task.nativeArgs(t.TempDir())
		if err != nil || argErr != nil || !strings.Contains(strings.Join(args, " "), "--model other ") {
			t.Fatal(tt.driver, err, argErr)
		}
		for _, bad := range [][]string{{tt.other + "/other"}, {tt.provider + "/../other"}, {tt.provider + "/a", tt.provider + "/a"}} {
			c := connection{Accounts: []string{"main"}, Models: bad}
			if c.resolve(file) == nil {
				t.Fatal("invalid model list", bad)
			}
		}
	}
}
