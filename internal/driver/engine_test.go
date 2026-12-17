package driver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	names, err := c.writeTeams(dir, m, "freehand")
	if err != nil || len(names) != 4 {
		t.Fatal(names, err)
	}
	for alias, grant := range c.Engines {
		for _, tools := range []MCP{{}, m} {
			task := Task{profile: c, workflow: "freehand", Engine: alias, MCP: tools}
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

// Verifies: S1.9.2.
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

// Verifies: S1.9.3, S1.20.3.
func TestNativeEngineGrants(t *testing.T) {
	for _, tt := range []struct{ driver, provider string }{{"claude-code", "anthropic"}, {"codex-cli", "openai"}} {
		c := connection{Driver: tt.driver, Model: tt.provider + "/default", Engines: map[string]engineGrant{"model:default": {Model: tt.provider + "/default", Share: true}, "model:other": {Model: tt.provider + "/other", Share: true}}}
		if !c.validEngines() {
			t.Fatal(tt.driver)
		}
		task := Task{profile: c, Engine: "model:other"}
		args, err := task.nativeArgs(t.TempDir())
		if err != nil || !strings.Contains(strings.Join(args, " "), "--model other ") {
			t.Fatal(tt.driver, err)
		}
		for _, bad := range []engineGrant{{Model: "chatgpt/other", Share: true}, {Model: c.Model, Share: true}, {Model: tt.provider + "/other"}, {Model: tt.provider + "/../other", Share: true}} {
			c.Engines["model:other"] = bad
			if c.validEngines() {
				t.Fatal("invalid model grant", bad)
			}
		}
	}
}
