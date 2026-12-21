// Verifies: S2.7.6.
package direct

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"manager/internal/harness"
)

func TestClearAndEffort(t *testing.T) {
	t.Chdir(t.TempDir())
	c, count := testEngine(t, func(n int, body string) string {
		var req struct {
			Model  string
			Effort string `json:"reasoning_effort"`
		}
		if json.Unmarshal([]byte(body), &req) != nil || req.Model != "gpt-6-luna" || n > 3 || req.Effort != []string{"medium", "high", "high"}[n-1] {
			t.Errorf("request %d: %+v", n, req)
		}
		if strings.Contains(body, "old-message") != (n <= 2) || strings.Contains(body, "second-message") && n == 3 {
			t.Error("unexpected replay", n)
		}
		return doneReply
	})
	c.modelID = "gpt-6-luna"
	e := c.engine
	e.protocol = "openai-chat"
	c.configureSwitch(options{protocol: e.protocol}, e.base, e.key)
	s, err := openSession("", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	c.session = s
	defer func() { c.session.close() }()
	if err = s.bind(c.Harness, e.base, e.key, c.modelID); err != nil {
		t.Fatal(err)
	}
	s.saved.Engine = e.state
	chat := &Chat{c: c, ID: s.id, Model: c.modelID}
	send := func(text string) {
		t.Helper()
		if _, err := chat.Submit(t.Context(), text, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := chat.SetEffort("medium"); err != nil {
		t.Fatal(err)
	}
	send("old-message")
	if err := chat.SetEffort("high"); err != nil {
		t.Fatal(err)
	}
	send("second-message")
	if chat.SetEffort("extreme") == nil || chat.Effort() != "high" {
		t.Fatal("invalid setting accepted")
	}
	path := filepath.Join(s.dir, "session.json")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	chat.Queue("pending")
	if chat.Clear() == nil || chat.TakeBack() != "pending" || chat.ID != s.id {
		t.Fatal("lost pending prompt")
	}
	if err := chat.Clear(); err != nil {
		t.Fatal(err)
	}
	if chat.ID == s.id || len(chat.History()) != 0 || chat.Meter().Input != 0 || e.state.Items != "" || c.session.saved.Engine != e.state || count.Load() != 2 {
		t.Fatal("old context or wrong session")
	}
	if args, err := chat.RestartArgs(); err != nil || !slices.Contains(args, "high") || !slices.Contains(args, chat.ID) {
		t.Fatal(args, err)
	}
	send("fresh-message")
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Fatal("old transcript changed", err)
	}
	if err := chat.Switch(s.id, false); err != nil || len(chat.History()) != 2 || chat.History()[0].Prompt != "old-message" || count.Load() != 3 {
		t.Fatal("could not restore", err)
	}
	if err := chat.SetEffort("default"); err != nil || chat.Effort() != "default" {
		t.Fatal(err)
	}
}

func TestClearEphemeralAndEffortSupport(t *testing.T) {
	c := &conversation{Harness: &harness.Harness{Context: harness.Context{{Prompt: "old", Answer: "reply"}}}, engine: &engine{protocol: "chatgpt", state: &engineState{}}}
	c.configureSwitch(options{protocol: "chatgpt", ephemeral: true}, "", "")
	chat := &Chat{c: c, ID: "ephemeral"}
	old := c.engine.state
	for _, level := range EffortLevels() {
		if err := chat.SetEffort(level); err != nil || chat.Effort() != level || !strings.HasSuffix(chat.Runtime, "effort "+level) {
			t.Fatal(level, err)
		}
	}
	if err := chat.SetEffort("max"); err != nil {
		t.Fatal(err)
	}
	if err := chat.Clear(); err != nil || c.session != nil || old == c.engine.state || len(chat.History()) != 0 || chat.Effort() != "max" {
		t.Fatal(err)
	}
	if err := chat.SetEffort("default"); err != nil || chat.Effort() != "high" {
		t.Fatal(err)
	}
	// Claude Code takes its own levels and passes them to the official client.
	c.engine.protocol = claudeProtocol
	if !errors.Is(chat.SetEffort("minimal"), errClaudeEffort) || slices.Contains(chat.EffortChoices(), "none") {
		t.Fatal("Claude accepted a GoHand-only level")
	}
	if err := chat.SetEffort("xhigh"); err != nil || chat.Effort() != "xhigh" || !strings.HasSuffix(chat.Runtime, "effort xhigh") {
		t.Fatal(err, chat.Runtime)
	}
	if err := chat.SetEffort("default"); err != nil || chat.Effort() != "default" || strings.Contains(chat.Runtime, "effort") {
		t.Fatal(err, chat.Runtime)
	}
	c.engine.protocol = "anthropic"
	if chat.SetEffort("high") == nil || chat.Effort() != "" {
		t.Fatal("anthropic accepted effort")
	}
	c.engine = nil
	if chat.SetEffort("low") == nil {
		t.Fatal("classic accepted effort")
	}
	c.launch.repo = "private"
	if chat.Clear() == nil {
		t.Fatal("private copy switched")
	}
}

// A provider may distinguish max from xhigh. Do not silently downgrade or retry.
func TestMaxEffortResponses(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/models" {
			io.WriteString(w, `{"data":[]}`)
			return
		}
		calls.Add(1)
		var req struct{ Reasoning struct{ Effort string } }
		if r.URL.Path != "/v1/responses" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Reasoning.Effort != "max" {
			t.Error("missing max effort on Responses request")
		}
		io.WriteString(w, `{"id":"resp-1","status":"completed","model":"fixture","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}]}`)
	}))
	defer server.Close()
	t.Setenv("MANAGER_BASE_URL", server.URL+"/v1")
	t.Setenv("MANAGER_API_KEY", "fixture-key")
	t.Setenv("MANAGER_MODEL", "fixture")
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	if err := Run([]string{"--provider", "openai-responses", "--effort", "max", "--ephemeral", "-p", "test"}); err != nil || calls.Load() != 1 {
		t.Fatal(err, calls.Load())
	}
}
