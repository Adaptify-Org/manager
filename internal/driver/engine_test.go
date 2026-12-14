package driver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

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
