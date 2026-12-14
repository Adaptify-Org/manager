package driver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A ChatGPT subscription and an OpenAI API profile are distinct Docker
// Agent choices. Neither grants a Claude alias or implicit runner access.
// Verifies: S1.20.3, F1.10.
func TestChatGPTGrant(t *testing.T) {
	const model = "chatgpt/gpt-5.6"
	c := connection{Model: model, Engines: map[string]engineGrant{
		"codex":  {Model: model, Share: true},
		"claude": {Model: "anthropic/claude-test", Share: true},
	}}
	if !c.validEngines() || c.defaultEngine() != "codex" {
		t.Fatal("explicit ChatGPT default rejected")
	}
	c.Engines["claude"] = engineGrant{Model: model, Share: true}
	if c.validEngines() {
		t.Fatal("ChatGPT accepted as Claude")
	}
	delete(c.Engines, "claude")
	for _, invalid := range []engineGrant{{Model: model}, {Model: "openai/gpt-5.6", Share: true}} {
		c.Engines["codex"] = invalid
		if c.validEngines() {
			t.Fatal("missing sharing grant or wrong default accepted")
		}
	}
}

// Both startup paths must select the model in the generated native team,
// including separate configurations for turns with and without tools.
// Verifies: S1.20.3, S1.9.1.
func TestEngineSelectionTeams(t *testing.T) {
	c := connection{Model: "openai/gpt-5", Engines: map[string]engineGrant{
		"codex":  {Model: "openai/gpt-5", Share: true},
		"claude": {Model: "anthropic/claude-test", Share: true},
	}}
	dir := filepath.Join(t.TempDir(), "teams")
	m := MCP{Executable: "/private/manager", Tools: []string{"list"}}
	names, err := c.writeTeams(dir, m)
	if err != nil || len(names) != 4 {
		t.Fatal(names, err)
	}
	for alias, grant := range c.Engines {
		for _, tools := range []MCP{{}, m} {
			task := Task{profile: c, Engine: alias, MCP: tools}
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
				t.Fatal(alias, root)
			}
		}
	}
}
