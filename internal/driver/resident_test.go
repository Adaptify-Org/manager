package driver

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"manager/internal/shell"
)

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

// Only an Actor whose tasks start on its notes, from a saved workspace or
// a development copy, runs with the engine's compaction off, on its own
// teams. Every other team and binding stays as it was, an Actor whose grant
// has no shell included, and an online Agent started before compaction was
// off must restart. A one-shot task keys on the workspace its shell uses,
// never on a review copy.
// Verifies: F1.23.
func TestNotesCompaction(t *testing.T) {
	read := func(dir, name string) string {
		data, _ := os.ReadFile(filepath.Join(dir, name+".yaml"))
		return string(data)
	}
	saved := connection{Model: "openai/gpt-5", ConfigDir: t.TempDir(), Shell: &shell.Config{Persist: true}, Providers: []Provider{{Name: "codex", Account: "main", Model: "openai/gpt-5"}}}
	plain := saved
	plain.Shell = &shell.Config{}
	for _, k := range []struct {
		c     connection
		tools []string
		notes bool
	}{
		{saved, []string{"shell", "list"}, true},
		{saved, []string{"list"}, false},
		{plain, []string{"shell", "list"}, false},
	} {
		dir := filepath.Join(t.TempDir(), "teams")
		names, err := k.c.writeTeams(dir, MCP{Executable: "/manager", Tools: k.tools})
		all := ""
		for _, name := range names {
			all += read(dir, name)
		}
		if err != nil || k.c.keepsNotes(k.tools) != k.notes || slices.Contains(names, "codex-tools-notes") != k.notes ||
			strings.Contains(all, "session_compaction") != k.notes || strings.Contains(read(dir, "codex-tools"), "session_compaction") ||
			k.notes != strings.Contains(read(dir, "codex-tools-notes"), `"session_compaction":false`) {
			t.Fatal(k.tools, names, err)
		}
		if unchanged := k.c.agentBinding(k.tools) == teamsBinding(k.c.binding(), instruction); unchanged == k.notes {
			t.Fatal("restart rule", k.tools)
		}
	}
	home, scope := t.TempDir(), sha256.Sum256([]byte("work"))
	copy := shell.Config{Persist: true, Checkout: shell.Checkout{Root: home, Branch: "main"}}.Bind(home, scope)
	for _, k := range []struct {
		workspace shell.Config
		notes     bool
	}{
		{shell.Config{}, false},
		{shell.Config{}.Bind(home, scope), false},
		{shell.Config{Persist: true}.Bind(home, scope), true},
		{copy, true},
		{copy.Review("p-1"), false},
	} {
		task := Task{MCP: MCP{Tools: []string{"shell", "list"}}, Workspace: k.workspace}
		config, err := task.agentConfig()
		if err != nil || task.onNotes() != k.notes || (task.teamName() == "tools-notes") != k.notes ||
			strings.Contains(string(config), `"session_compaction":false`) != k.notes {
			t.Fatal("compaction does not follow the notes", k.workspace, err)
		}
	}
}
