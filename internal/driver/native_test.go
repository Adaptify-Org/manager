package driver

import (
	"encoding/json"
	"strings"
	"testing"
)

const nativeStart = `{"type":"system","subtype":"init","session_id":"01234567-abcd-1234-dead-0123456789ab","tools":["mcp__manager__send"]}` + "\n"
const claudeProgress = `{"type":"system","subtype":"thinking_tokens","session_id":"01234567-abcd-1234-dead-0123456789ab"}` + "\n"
const claudeCall = `{"type":"assistant","session_id":"01234567-abcd-1234-dead-0123456789ab","message":{"content":[{"type":"tool_use","id":"a","name":"mcp__manager__send"}]}}` + "\n"
const claudeReply = `{"type":"user","session_id":"01234567-abcd-1234-dead-0123456789ab","message":{"content":[{"type":"tool_result","tool_use_id":"a","is_error":false}]}}` + "\n"
const claudeStop = `{"type":"result","session_id":"01234567-abcd-1234-dead-0123456789ab","subtype":"success","stop_reason":"end_turn","is_error":false,"result":"done","total_cost_usd":0.01,"usage":{"input_tokens":2,"cache_read_input_tokens":5,"cache_creation_input_tokens":3,"output_tokens":4}}`
const codexStart = `{"type":"thread.started","thread_id":"01234567-abcd-1234-dead-0123456789ab"}
{"type":"turn.started"}
`
const codexCall = `{"type":"item.started","item":{"id":"a","type":"mcp_tool_call","server":"manager","tool":"send"}}` + "\n"
const codexReply = `{"type":"item.completed","item":{"id":"a","type":"mcp_tool_call","server":"manager","tool":"send","status":"completed","result":{},"error":null}}` + "\n"
const codexAnswer = `{"type":"item.completed","item":{"type":"agent_message","phase":"final_answer","text":"done"}}` + "\n"
const codexStop = `{"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":5,"cache_write_input_tokens":3,"output_tokens":4,"reasoning_output_tokens":2}}`

// Verifies: S1.9.3, F1.12, F2.8.
func TestNativeTranscript(t *testing.T) {
	for _, tc := range []struct{ driver, start, call, reply, finish string }{
		{"claude-code", nativeStart, claudeCall, claudeReply + claudeProgress, claudeStop},
		{"codex-cli", codexStart, codexCall, codexReply, codexAnswer + codexStop},
	} {
		parse := func(data string) (*Usage, string, error) {
			w := newTranscript()
			w.task.profile.Driver = tc.driver
			for _, b := range []byte(data) {
				if _, err := w.Write([]byte{b}); err != nil {
					t.Fatal(err)
				}
			}
			out, err := w.result(nil)
			return w.task.Usage, string(out), err
		}
		full := tc.start + tc.call + tc.reply + tc.finish
		u, out, err := parse(full)
		if err != nil || out != `"done"` || u.Tools["manager.send"] != 1 || u.Tokens == nil || *u.Total() != 14 || *u.Tokens.CacheRead != 5 || *u.Tokens.CacheWrite != 3 || (tc.driver == "claude-code") != (u.CostUSD != nil) {
			t.Fatal(tc.driver, u, out, err)
		}
		for _, bad := range []string{tc.start + tc.call + tc.finish, tc.start + tc.reply + tc.finish, tc.start + tc.call + tc.reply, full + "\n{}", strings.Replace(full, "send", "shell", 1), strings.Replace(full, "manager", "another", 1)} {
			if _, out, err := parse(bad); err == nil || out != "" {
				t.Fatal("accepted", bad)
			}
		}
		failed := strings.NewReplacer(`"status":"completed"`, `"status":"failed"`, `"is_error":false`, `"is_error":true`).Replace(tc.reply)
		if u, out, err := parse(tc.start + tc.call + failed + tc.finish); err == nil || err.Error() != "tool_failed" || out != "" || u.Tokens == nil {
			t.Fatal(u, out, err)
		}
	}
}

// Verifies: S1.9.3.
func TestNativeRefusals(t *testing.T) {
	for _, data := range []string{
		nativeStart + strings.Replace(claudeProgress, "thinking_tokens", "unknown", 1) + claudeStop,
		nativeStart + strings.Replace(claudeStop, "false", "true", 1),
		nativeStart + strings.Replace(claudeStop, "end_turn", "max_tokens", 1),
		nativeStart + strings.Replace(claudeStop, "dead", "beef", 1),
		codexStart + strings.Replace(codexAnswer, "final_answer", "commentary", 1) + codexStop,
		codexStart + strings.Replace(codexAnswer, "agent_message", "command_execution", 1) + codexStop,
		codexStart + codexAnswer + `{"type":"turn.failed"}`,
	} {
		w := newTranscript()
		w.task.profile.Driver = "codex-cli"
		if strings.HasPrefix(data, nativeStart) {
			w.task.profile.Driver = "claude-code"
		}
		w.Write([]byte(data))
		if out, err := w.result(nil); err == nil || out != nil {
			t.Fatal("accepted", data)
		}
	}
	var u Usage
	u.nativeUsage(json.RawMessage(`{"input_tokens":1,"cached_input_tokens":2,"output_tokens":3}`), false)
	if u.Tokens != nil || !u.InvalidCounters {
		t.Fatal(u)
	}
}
