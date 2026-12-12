package driver

import (
	"encoding/json"
	"testing"
)

// Optional measurements cannot turn a valid answer into a failure. A
// measured zero differs from missing or inconsistent telemetry.
// Verifies: F2.8, F2.16.
func TestUsageCounters(t *testing.T) {
	for _, raw := range []string{
		`{}`,
		`{"input_tokens":10}`,
		`{"input_tokens":10,"output_tokens":-1}`,
		`{"input_tokens":10,"output_tokens":1,"cached_input_tokens":11}`,
		`{"input_tokens":10,"output_tokens":1,"reasoning_output_tokens":2}`,
		`{"input_tokens":"private","output_tokens":2}`,
	} {
		var u Usage
		u.report("codex", json.RawMessage(raw), json.RawMessage("-1"))
		if u.Tokens != nil || u.CostUSD != nil || !u.InvalidCounters {
			t.Fatal(raw)
		}
	}
	var u Usage
	u.report("claude", json.RawMessage(`{"input_tokens":0,"output_tokens":0}`), json.RawMessage("0"))
	if u.Tokens == nil || u.Tokens.Input != 0 || u.Tokens.Output != 0 || u.CostUSD == nil || *u.CostUSD != 0 {
		t.Fatal(u)
	}
}

// Only the final Claude result supplies cumulative counters. Repeated
// assistant events and the initial MCP directory do not contribute tokens.
// Verifies: F2.8.
func TestClaudeUsage(t *testing.T) {
	const transcript = `
{"type":"assistant","message":{"usage":{"input_tokens":888},"content":[{"type":"tool_use","id":"a","name":"mcp__manager__send"}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a"}]}}
{"type":"result","subtype":"success","session_id":"abc","result":"ok","usage":{"input_tokens":1,"cache_read_input_tokens":2,"cache_creation_input_tokens":3,"output_tokens":4},"total_cost_usd":0.001}`
	var u Usage
	out, err := claudeStream([]byte(transcript), "abc", []string{"send"}, nil, &u)
	if err != nil || string(out) != `"ok"` || u.Tools["manager.send"] != 1 || u.Tokens == nil ||
		u.Tokens.Input != 6 || u.Tokens.Output != 4 || u.CostUSD == nil || *u.CostUSD != 0.001 {
		t.Fatal(u, string(out), err)
	}
}
