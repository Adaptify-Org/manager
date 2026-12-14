package driver

import "testing"

// An online Agent started under another instruction refuses work until it
// restarts, as after a profile change. Keys for terminals and workspaces stay
// on the profile alone.
// Verifies: S1.3.2.
func TestAgentBindingCoversInstruction(t *testing.T) {
	c := connection{Model: "openai/gpt-5", ConfigDir: t.TempDir()}
	profile := c.binding()
	agent := c.agentBinding(nil)
	if profile == "" || agent == profile || agent != teamsBinding(profile, instruction) ||
		teamsBinding(profile, instruction+" Changed.") == agent || teamsBinding("", instruction) != "" {
		t.Fatal("the online Agent's binding does not cover its instruction")
	}
	if (&Task{profile: c}).Binding() != profile {
		t.Fatal("the instruction changed a profile key")
	}
}
