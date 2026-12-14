package driver

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Verifies: F1.9, S1.9.1.
func TestEngineEnvelope(t *testing.T) {
	body := []byte(`{"role":"/attach role ","request":{"prompt":"history /attach history \ninbox /attach inbox \nnow /attach prompt ","system":"/attach system ","schema":{"description":"\/attach file "}}}`)
	wire := agentInput(body)
	var before, after any
	if bytes.Contains(wire, []byte("/attach ")) || json.Unmarshal(body, &before) != nil ||
		json.Unmarshal(wire, &after) != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("a request became a host directive or lost data")
	}
	task := Task{profile: connection{Model: "openai/gpt-5"}}
	config, err := task.agentConfig()
	if err != nil || bytes.Contains(config, []byte("toolsets")) || bytes.Contains(config, []byte("harness")) {
		t.Fatal("implicit capabilities", err)
	}
}

// Verifies: F1.9, F1.12, F1.13.
func TestEngineTranscript(t *testing.T) {
	const start = `{"type":"stream_started","session_id":"01234567-abcd-1234-dead-0123456789ab"}` + "\n"
	const answer = `{"type":"agent_choice","content":"hello"}` + "\n"
	const stop = `{"type":"stream_stopped","session_id":"01234567-abcd-1234-dead-0123456789ab","reason":"normal","finish_reason":"stop"}`
	const call = `{"type":"tool_call","tool_call":{"id":"a","function":{"name":"send"}}}` + "\n"
	const reply = `{"type":"tool_call_response","tool_call_id":"a","result":{"output":"private"}}` + "\n"
	for _, bad := range []string{
		"", start + stop, answer + stop, start + answer, start + answer + stop + "\n" + answer,
		start + answer + strings.Replace(stop, `"stop"`, `"length"`, 1),
		start + answer + strings.Replace(stop, "dead", "beef", 1),
		start + call + answer + stop, start + reply + answer + stop, start + call + call + reply + answer + stop,
		start + strings.Replace(call, "send", "shell", 1) + reply + answer + stop,
		start + call + strings.Replace(reply, `"output":"private"`, `"isError":true`, 1) + answer + stop,
		start + "bad\n" + answer + stop, start + answer + stop + "\n{}",
	} {
		w := newTranscript()
		w.Write([]byte(bad))
		if result, err := w.result(nil); err == nil || result != nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	w := newTranscript()
	const startup = `{"type":"mcp_init_started"}
{"type":"mcp_init_finished"}
{"type":"toolset_info","available_tools":1,"loading":false}
`
	for _, b := range []byte(startup + start + answer + call + reply + answer + answer + stop) {
		w.Write([]byte{b})
	}
	if result, err := w.result(nil); err != nil || string(result) != `"hellohello"` || w.task.Usage.Tools["manager.send"] != 1 {
		t.Fatal(string(result), err)
	}
	if _, err := w.Write(make([]byte, maxOutput)); err == nil {
		t.Fatal("unbounded output")
	}
}

func newTranscript() *agentEvents {
	t := &Task{MCP: MCP{Tools: []string{"send"}}, Usage: &Usage{}}
	return &agentEvents{task: t, pending: make(map[string]string)}
}
