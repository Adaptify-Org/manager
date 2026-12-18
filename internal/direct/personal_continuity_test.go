package direct

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manager/internal/harness"
)

func TestPersonalContinuityAcrossWorkerChats(t *testing.T) {
	c, calls := testEngine(t, func(i int, body string) string {
		var req struct {
			Tools []any `json:"tools"`
		}
		if json.Unmarshal([]byte(body), &req) != nil || len(req.Tools) > 0 || strings.Contains(body, "worker-only") {
			t.Error("worker access leaked")
		}
		switch i {
		case 1:
			if !strings.Contains(body, "selected request") {
				t.Error("missing reviewed attachment")
			}
			return strings.Replace(doneReply, "finished", `Earlier goal.\nKeep in view: Peer discovery`, 1)
		case 2:
			if !strings.Contains(body, "Peer discovery") || strings.Contains(body, "selected request") {
				t.Error("missing loose end or carried over attachment")
			}
			return doneReply
		default:
			return batch("never run")
		}
	})
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	c.session = &session{dir: filepath.Join(dir, "first")}
	c.live = true
	c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { t.Fatal("ran worker tool"); return "", nil }}
	c.engine.state.Instructions = "worker-only instructions"
	c.Context = harness.Context{{Prompt: "worker-only prompt", Answer: "worker-only answer"}}
	chat := &Chat{c: c, Model: "fixture"}
	chat.Queue("worker-only queue")
	m := chat.PersonalManager()
	state, err := m.Load()
	if err != nil {
		t.Fatal(err)
	}
	r, err := state.Review("What did we put aside?", "Worker running", "selected request")
	if err != nil || calls.Load() != 0 {
		t.Fatal(err)
	}
	state, err = m.Remember(r, m.Ask(t.Context(), r))
	if err != nil || len(state.Suggestions) != 1 {
		t.Fatal(state, err)
	}
	c.session = &session{dir: filepath.Join(dir, "second")}
	chat.Model = "other-model"
	next := chat.PersonalManager()
	resumed, err := next.Load()
	if err != nil || len(resumed.Suggestions) != 1 || resumed.Suggestions[0] != "Peer discovery" {
		t.Fatal(resumed, err)
	}
	r, err = resumed.Review("What about the TUI?", "Worker idle", "")
	if err != nil {
		t.Fatal(err)
	}
	final, err := next.Remember(r, next.Ask(t.Context(), r))
	if err != nil || len(final.Suggestions) != 1 {
		t.Fatal("changed topic lost work", err)
	}
	if _, err = m.Forget(state); err == nil {
		t.Fatal("stale write")
	}
	if got := next.Ask(t.Context(), r); got.Err == nil {
		t.Fatal("Manager accepted tool call")
	}
	c.engine.key = "different account"
	state, err = chat.PersonalManager().Load()
	if err != nil || len(state.Exchanges) != 0 || len(state.Suggestions) != 0 {
		t.Fatal("crossed account boundary")
	}
	if calls.Load() != 3 || chat.Pending() != 1 || len(chat.History()) != 1 || chat.Meter().Input != 0 {
		t.Fatal("worker changed or extra request")
	}
}
