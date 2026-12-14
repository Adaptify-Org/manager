package driver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Each provider of a connection has its own pattern-checked name and its
// own model on the one account. The Claude CLI runs only Anthropic models.
// Verifies: S1.20.3, F1.10.
func TestProviderGrant(t *testing.T) {
	const model = "chatgpt/gpt-5.6"
	c := connection{Driver: "docker-agent", Model: model, Providers: []Provider{
		{Name: "codex", Account: "main", Model: model},
		{Name: "claude", Account: "main", Model: "anthropic/claude-test"},
	}}
	if !c.validProviders() || c.defaultEngine() != "codex" {
		t.Fatal("explicit ChatGPT default rejected")
	}
	for _, invalid := range []Provider{
		{Name: "codex", Account: "main", Model: "anthropic/claude-other"},
		{Name: "other", Account: "main", Model: model},
		{Name: "Other!", Account: "main", Model: "openai/gpt-5"},
		{Name: "other", Account: "../main", Model: "openai/gpt-5"},
		{Name: "other", Account: "main", Model: "openai/../bad"},
	} {
		c.Providers[1] = invalid
		if c.validProviders() {
			t.Fatal("accepted", invalid)
		}
	}
	claude := connection{Driver: "claude", Providers: []Provider{
		{Name: "sonnet", Account: "main", Model: "anthropic/claude-sonnet-4-5"},
		{Name: "opus", Account: "main", Model: "anthropic/claude-opus-4-1"},
	}}
	if !claude.validProviders() {
		t.Fatal("several models on one Claude login rejected")
	}
	claude.Providers[1].Model = model
	if claude.validProviders() {
		t.Fatal("the Claude CLI accepted another provider's model")
	}
}

// Both startup paths must select the model in the generated native team,
// including separate configurations for turns with and without tools.
// Verifies: S1.20.3, S1.9.1.
func TestEngineSelectionTeams(t *testing.T) {
	c := connection{Model: "openai/gpt-5", Providers: []Provider{
		{Name: "codex", Account: "main", Model: "openai/gpt-5"},
		{Name: "claude", Account: "main", Model: "anthropic/claude-test"},
	}}
	dir := filepath.Join(t.TempDir(), "teams")
	m := MCP{Executable: "/private/manager", Tools: []string{"list"}}
	names, err := c.writeTeams(dir, m)
	if err != nil || len(names) != 4 {
		t.Fatal(names, err)
	}
	for _, grant := range c.Providers {
		for _, tools := range []MCP{{}, m} {
			task := Task{profile: c, Engine: grant.Name, MCP: tools}
			oneShot, err := task.agentConfig()
			if err != nil {
				t.Fatal(err)
			}
			resident, err := os.ReadFile(filepath.Join(dir, task.teamName()+".yaml"))
			if err != nil || string(resident) != string(oneShot) {
				t.Fatal("resident and one-shot teams differ", err)
			}
			var team struct {
				Agents map[string]struct {
					Model    string
					Toolsets []json.RawMessage
				}
			}
			if err := json.Unmarshal(resident, &team); err != nil {
				t.Fatal(err)
			}
			root := team.Agents["root"]
			if root.Model != grant.Model || len(root.Toolsets) != len(tools.Tools) {
				t.Fatal(grant.Name, root)
			}
		}
	}
}
