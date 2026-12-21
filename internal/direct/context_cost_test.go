package direct

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	gohand "github.com/SARTHAK2511/GoHand"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"manager/internal/harness"
)

func TestReplayHintRates(t *testing.T) {
	for _, tc := range []struct {
		route, model string
		want         int64
	}{
		{"chatgpt", "gpt-6.3-astra", 5}, {"openai-responses", "gpt-6.3-astra", 7},
		{"chatgpt", "gpt-6-luna", 3}, {"openai-chat", "gpt-5.5", 3},
		{"anthropic", "claude-sonnet-5-5", 7}, {claudeProtocol, "claude-sonnet-5-5", 10},
		{"anthropic", "claude-sonnet-4-6", 3}, {claudeProtocol, "claude-sonnet-4-6", 5},
		{claudeProtocol, "sonnet", 0}, {"chatgpt", "unknown", 0}, {"openai-chat", "gpt-5.5-pro", 0},
	} {
		h := replayHint(tc.route, tc.model, gohand.Meter{Input: 100000, CacheKnown: true, Cached: 96000})
		if h.FirstCheaper() != tc.want || !strings.Contains(h.Short(), "96%") || (h.Explain() == "") != (tc.want == 0) {
			t.Fatalf("%s %s: %+v %s", tc.route, tc.model, h, h.Explain())
		}
	}
	for _, m := range []gohand.Meter{{Input: 100000, Cached: 94000}, {Input: 100000, Cached: 120000, CacheKnown: true}, {Input: 100000, Cached: -1, CacheKnown: true}, {}} {
		if replayHint("chatgpt", planModel, m).Short() != "" {
			t.Fatal("guessed cache", m)
		}
	}
	for _, m := range []gohand.Meter{{Input: 100000, CacheKnown: true}, {Input: 20000, Cached: 20000, CacheKnown: true}, {Input: 272001, Cached: 272000, CacheKnown: true}} {
		if replayHint("openai-responses", planModel, m).FirstCheaper() != 0 {
			t.Fatal("invalid comparison", m)
		}
	}
}

func TestReplayHintOnNextRequest(t *testing.T) {
	c, n := testEngine(t, func(i int, body string) string {
		if i == 1 {
			reply := batch("check")
			return strings.TrimSuffix(reply, "}") + `,"usage":{"prompt_tokens":100000,"completion_tokens":1400,"completion_tokens_details":{"reasoning_tokens":1100},"prompt_tokens_details":{"cached_tokens":96000}}}`
		}
		if !strings.Contains(body, "effort high | reasoning 1100 | context 100K") || !strings.Contains(body, " | last cached 96% | vs warm: fresh 20K cheaper from ~7 calls (replay only)") || strings.Contains(body, "K=24") {
			t.Error("missing or verbose hint")
		}
		return doneReply
	})
	c.modelID = "gpt-6.2-sol"
	c.engine.effort = "high"
	c.engine.lookup = func(context.Context) int64 { return 272000 }
	c.Tools = harness.Tools{"shell": func(context.Context, string) (string, error) { return "exit=0\nok", nil }}
	var hints []ReplayHint
	c.report = func(u Update) {
		if u.Replay != nil {
			hints = append(hints, *u.Replay)
		}
	}
	if _, err := c.submitEngine(t.Context(), "task"); err != nil || n.Load() != 2 || len(hints) != 2 || hints[0].FirstCheaper() != 7 || hints[1].FirstCheaper() != 0 {
		t.Fatal(err, n.Load(), hints)
	}
}

func TestClaudeReplayHint(t *testing.T) {
	var hints []ReplayHint
	b := claudeTools{host: gohand.Host{ReplayHint: func(model string, m gohand.Meter) string {
		h := replayHint(claudeProtocol, model, m)
		hints = append(hints, h)
		return h.Short()
	}}}
	stream := `{"type":"system","subtype":"init","session_id":"1","tools":[]}
{"type":"assistant","session_id":"1","parent_tool_use_id":null,"message":{"model":"claude-opus-5-5","usage":{"input_tokens":1000,"cache_read_input_tokens":96000,"cache_creation_input_tokens":3000}}}
{"type":"assistant","session_id":"1","parent_tool_use_id":"child","message":{"model":"claude-opus-5-5","usage":{"input_tokens":500000}}}
{"type":"result","session_id":"1","is_error":false,"subtype":"success","stop_reason":"end_turn","result":"ok","usage":{"input_tokens":300000,"cache_read_input_tokens":200000}}`
	if _, err := b.read(strings.NewReader(stream)); err != nil || len(hints) != 1 || hints[0].Input != 100000 || hints[0].FirstCheaper() != 10 {
		t.Fatal(err, hints)
	}
	for _, id := range []string{"msg1", "msg1", "msg2"} {
		b.observeCache(json.RawMessage(`{"id":"` + id + `","model":"claude-opus-5-5","usage":{"input_tokens":100000,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}`))
	}
	if len(hints) != 3 {
		t.Fatal("counted a repeated Claude response block", len(hints))
	}
	b.observeCache(json.RawMessage(`{"model":"claude-opus-5-5","usage":{"input_tokens":99}}`))
	if b.cacheNote != "" {
		t.Fatal("left stale estimate")
	}
}

func TestClaudeReplayHintTool(t *testing.T) {
	b := claudeTools{cacheNote: "last cached 96%", host: gohand.Host{MaxCalls: 2, Execute: func(gohand.Invocation, string) (string, string, error) { return "exit=0\nok", "", nil }}}
	server := b.server()
	if !b.accept([]string{"mcp__manager__bash"}) {
		t.Fatal("wrong tool set")
	}
	ctx := t.Context()
	ct, st := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	for _, parts := range []int{2, 1} {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "bash", Arguments: map[string]any{"command": "true", "description": "Test result"}})
		if err != nil || len(res.Content) != parts || res.Content[0].(*mcp.TextContent).Text != "exit=0\nok" {
			t.Fatal(res, err)
		}
		if parts == 2 && res.Content[1].(*mcp.TextContent).Text != "[harness] last cached 96%" {
			t.Fatal("missing separate hint")
		}
	}
}

func TestReplayHintContextSize(t *testing.T) {
	h := ReplayHint{Input: 141_600, Cached: 140_000}
	if got := h.Short(); !strings.HasPrefix(got, "context 142K | last cached 98%") {
		t.Fatal(got)
	}
	h.Window = 200_000
	if got := h.Short(); !strings.HasPrefix(got, "context 142K of 200K (70%) | ") {
		t.Fatal(got)
	}
	h.Window, h.EstimatedWindow = 1_000_000, true
	if got := h.Short(); !strings.HasPrefix(got, "context 142K of ~1M (14%) | ") {
		t.Fatal(got)
	}
	if got := (ReplayHint{Window: 200_000}).Short(); got != "" {
		t.Fatal(got)
	}
}
