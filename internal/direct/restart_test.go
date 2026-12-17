package direct

import (
	"context"
	"manager/internal/harness"
	"slices"
	"testing"
)

// Verifies: S2.7.6.
func TestChatRestart(t *testing.T) {
	c := &conversation{Harness: &harness.Harness{}, modelID: "current", launch: options{protocol: "chatgpt", effort: "high", fork: true, latest: true, setup: true, model: "old", stream: true, compact: true}}
	chat := &Chat{c: c}
	if _, err := chat.RestartArgs(); err == nil {
		t.Fatal("ephemeral restart")
	}
	c.session = &session{id: "exact"}
	args, err := chat.RestartArgs()
	if err != nil || !slices.Equal(args, []string{"harness", "--resume", "exact", "--model", "current", "--chat-only", "--chatgpt", "--effort", "high"}) {
		t.Fatal(args, err)
	}
	c.Tools = harness.Tools{"shell": func(_ context.Context, _ string) (string, error) { return "", nil }}
	if _, err := chat.RestartArgs(); err == nil {
		t.Fatal("private workspace restart")
	}
	c.live = true
	args, err = chat.RestartArgs()
	if err != nil || !slices.Contains(args, "--shell") || slices.Contains(args, "--chat-only") {
		t.Fatal(args, err)
	}
	chat.Queue("not yet")
	if _, err := chat.RestartArgs(); err == nil {
		t.Fatal("lost queue")
	}
}
