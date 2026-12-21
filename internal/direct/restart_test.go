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

// Verifies: S2.7.6.
func TestAutoRestartBlockers(t *testing.T) {
	t.Setenv("MANAGER_BASE_URL", "http://127.0.0.1:1/v1")
	t.Setenv("MANAGER_API_KEY", "fixture")
	c := &conversation{Harness: &harness.Harness{}, live: true, session: &session{id: "exact"}, modelID: "fixture", launch: options{protocol: "openai-chat"}}
	chat := &Chat{c: c}
	if !chat.AutoRestartReady() {
		t.Fatal("idle saved session")
	}
	c.messaging = &ActorMessaging{}
	if chat.AutoRestartReady() {
		t.Fatal("actor connection")
	}
	c.messaging = nil
	c.actorStatus = func(context.Context) (string, error) { return "", nil }
	if chat.AutoRestartReady() {
		t.Fatal("team access")
	}
	c.actorStatus = nil
	chat.Queue("draft")
	if chat.AutoRestartReady() {
		t.Fatal("queue")
	}
	chat.Next()
	c.session = nil
	if chat.AutoRestartReady() {
		t.Fatal("ephemeral")
	}
}

// Verifies: S2.7.6.
func TestActiveSessions(t *testing.T) {
	t.Setenv("MANAGER_HOME", t.TempDir()+"/home")
	a, err := openSession("local-shell", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	b, err := openSession("chatgpt:local-shell", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := ActiveSessions()
	b.close()
	if err != nil || len(ids) != 2 || !slices.Contains(ids, a.id) || !slices.Contains(ids, b.id) {
		t.Fatal(ids, err)
	}
	ids, err = ActiveSessions()
	if err != nil || !slices.Equal(ids, []string{a.id}) {
		t.Fatal(ids, err)
	}
}
