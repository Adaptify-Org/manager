package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"manager/internal/board"
)

// The opt-in binary is built from this checkout. Only a disposable team,
// loopback provider and test credentials are used. No tmux or login.
func TestWorkStandbyLoopback(t *testing.T) {
	bin := os.Getenv("MANAGER_WORK_TEST_BINARY")
	if bin == "" {
		t.Skip("set MANAGER_WORK_TEST_BINARY to a separate development build")
	}
	bin, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	home := filepath.Join(root, "state")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MANAGER_HOME", home)
	t.Setenv("HOME", root)
	var calls atomic.Int32
	var need atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-only" {
			t.Errorf("unexpected provider call %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
			return
		}
		var req struct {
			Tools    []struct{ Function struct{ Name string } }
			Messages []struct {
				Role    string
				Content any
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if len(req.Tools) != 1 || req.Tools[0].Function.Name != "manager_board" {
			t.Errorf("unexpected tools: %v", req.Tools)
			w.WriteHeader(400)
			return
		}
		n := calls.Add(1)
		content, _ := json.Marshal(req.Messages)
		if strings.Contains(string(content), "UNRELATED") {
			t.Error("exposed unselected work")
		}
		var action any
		switch n {
		case 1:
			action = map[string]any{}
		case 2:
			var thread board.View
			var raw string
			for _, msg := range req.Messages {
				if msg.Role == "tool" {
					raw, _ = msg.Content.(string)
				}
			}
			if json.Unmarshal([]byte(raw), &thread) != nil || len(thread.Needs) != 1 || len(thread.Goals) != 1 || thread.Goals[0].Text != "Survive disconnect" || thread.Needs[0].Text != "What should we test?" || thread.Needs[0].GoalRevision != 1 {
				t.Errorf("wrong selected thread: %s", raw)
				w.WriteHeader(400)
				return
			}
			id := thread.Needs[0].NeedID
			need.Store(id)
			action = map[string]any{"answer": map[string]string{"id": id, "text": "Observe the same job after detach."}}
		case 3:
		default:
			t.Errorf("extra provider call %d", n)
			w.WriteHeader(400)
			return
		}
		delta := map[string]any{"content": "Finished"}
		finish := "stop"
		if action != nil {
			args, _ := json.Marshal(action)
			fn := map[string]string{"name": "manager_board", "arguments": string(args)}
			delta = map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": fmt.Sprintf("call-%d", n), "type": "function", "function": fn}}}
			finish = "tool_calls"
		}
		event, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", event)
	}))
	defer server.Close()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), bin, args...)
		cmd.Dir = root
		cmd.Env = []string{"MANAGER_HOME=" + home, "HOME=" + root, "PATH=/usr/bin:/bin", "MANAGER_BASE_URL=" + server.URL + "/v1", "MANAGER_API_KEY=fixture-only"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	path, err := filepath.Abs("../../examples/swarm/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	run("-p", "probe", "compose", "apply", path, "--if-revision", "0")
	team, err := selectPartnerTeam("probe")
	if err != nil {
		t.Fatal(err)
	}
	b := &center{}
	if err := b.connect(team.Project, "steward", "work", "shared"); err != nil {
		t.Fatal(err)
	}
	box := b.client
	g, err := box.PublishWork(b.address, ".", "Survive disconnect")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := box.PublishWork(b.address, ".", "UNRELATED"); err != nil {
		t.Fatal(err)
	}
	run("actor", "standby", "probe", "edda", "--from", "@user", "--goal", g.GoalID+"@1", "--for", "35s", "--board-only", "--provider", "openai-chat", "--model", "fixture")
	defer box.host.PauseStandby("edda")
	post := func(text string) board.Mark {
		t.Helper()
		q, err := box.ReviewWork(b.address, g.GoalID, 1, "ask", "edda", text)
		if err != nil {
			t.Fatal(err)
		}
		m, err := q.Confirm()
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	if from, _, err := box.host.StandbyStatus("edda"); err != nil || from != "@user" || calls.Load() != 0 {
		t.Fatal("not waiting passively", from, err, calls.Load())
	}
	first := post("What should we test?")
	deadline := time.Now().Add(14 * time.Second)
	for {
		r, err := team.snapshot()
		if err != nil {
			t.Fatal(err)
		}
		_, qs, err := box.WorkSnapshot(b.address)
		if err != nil {
			t.Fatal(err)
		}
		if len(qs) != 1 {
			t.Fatal(qs)
		}
		if r.Live("edda") == nil && qs[0].ReplyTurn == "finished" && len(qs[0].Replies) == 1 {
			if qs[0].Replies[0].Text != "Observe the same job after detach." || need.Load() != first.NeedID {
				t.Fatal(qs)
			}
			break
		}
		if time.Now().After(deadline) || qs[0].ReplyTurn == "failed" {
			t.Fatalf("no reply: calls=%d, state=%q", calls.Load(), qs[0].ReplyTurn)
		}
		time.Sleep(80 * time.Millisecond)
	}
	post("Second question stays pending")
	time.Sleep(1200 * time.Millisecond)
	_, qs, err := box.WorkSnapshot(b.address)
	if err != nil || len(qs) != 2 || qs[1].ReplyTurn != "" || calls.Load() != 3 {
		t.Fatal(qs, err, calls.Load())
	}
	t.Log("offline → one Board-only turn (three local model calls) → offline; second request unspent")
}
