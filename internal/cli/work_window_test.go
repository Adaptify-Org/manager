package cli

import (
	"strings"
	"testing"
)

func TestWorkWindowRouting(t *testing.T) {
	for _, input := range []string{"", "tasks", "tui", "--chat-only", "-c", "--resume 123 --shell", "harness --shell", "harness --claude --resume 123", "center", "-p team center steve"} {
		if workWindowKind(strings.Fields(input)) == "" {
			t.Errorf("not persistent: %s", input)
		}
	}
	for _, input := range []string{"actor open team actor", "--version", "install", "__task_partner 123 false", "harness --shell -p hello", "harness --print=hello", "--shell -p -", "harness status", "harness models", "harness --plain", "--ephemeral", "harness delete --yes 123", "--setup", "tui --help"} {
		if workWindowKind(strings.Fields(input)) != "" {
			t.Errorf("unexpected window: %s", input)
		}
	}
}
