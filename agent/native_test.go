package agent

import "testing"

// Verifies: S1.9.1, S1.9.3.
func TestNativeAgentfile(t *testing.T) {
	for driver, model := range map[string]string{"claude-code": "anthropic/sonnet", "codex-cli": "openai/gpt-5"} {
		a := Agentfile{Version: 1, Driver: driver, Model: model}
		if err := a.validate(); err != nil || !a.ModelTask() || a.EffectiveWorkflow() != "freehand" {
			t.Fatal(driver, err)
		}
		a.Workflow = "direct"
		if err := a.validate(); err != nil || a.EffectiveWorkflow() != "direct" {
			t.Fatal(driver, err)
		}
		if (Actor{Agent: a, Strategy: "always"}).validateLifetime() == nil {
			t.Fatal("resident strategy accepted")
		}
		a.MCP = map[string][]string{"manager": {"split"}}
		if a.validate() == nil {
			t.Fatal("split without shell")
		}
		a.MCP["manager"] = []string{"shell", "split"}
		if err := a.validate(); err != nil {
			t.Fatal("Manager shell declaration rejected", err)
		}
	}
	for driver, model := range map[string]string{"codex": "openai/gpt-5", "claude": "anthropic/sonnet", "codex-cli": "anthropic/sonnet", "claude-code": "openai/gpt-5"} {
		if (Agentfile{Version: 1, Driver: driver, Model: model}).validate() == nil {
			t.Fatal(driver, model)
		}
	}
}
