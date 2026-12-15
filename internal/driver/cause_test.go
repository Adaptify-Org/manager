package driver

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
)

// marker stands for model text. No cause may hold it.
const marker = "marker-text"

func resolved(t *testing.T, text string) *jsonschema.Resolved {
	t.Helper()
	var s jsonschema.Schema
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		t.Fatal(err)
	}
	schema, err := s.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	return schema
}

// checkCause compares a failure's code and cause, and checks the cause
// quotes nothing from the answer.
func checkCause(t *testing.T, err error, code string, want Cause) {
	t.Helper()
	got := CauseOf(err)
	data, _ := json.Marshal(got)
	if err == nil || err.Error() != code || got == nil || *got != want || strings.Contains(string(data), "marker") {
		t.Fatalf("want %s %+v, got %v %+v", code, want, err, got)
	}
}

// An answer that is not JSON or misses the schema names its reason and
// the place, written with the schema's own names, never the answer's.
// Verifies: F1.7.
func TestResultCause(t *testing.T) {
	schema := resolved(t, `{"type":"object","additionalProperties":false,"required":["verdict"],"properties":{
		"verdict":{"enum":["pass","fail"]},
		"notes":{"type":"array","items":{"type":"object","properties":{"line":{"type":"integer"}}}},
		"pair":{"type":"array","prefixItems":[{"type":"string"}]},
		"a/b":{"type":"string"},
		"tags":{"type":"object","additionalProperties":{"type":"string"}},
		"choice":{"anyOf":[{"type":"string"},{"type":"null"}]}}}`)
	for _, tc := range []struct {
		answer string
		want   Cause
	}{
		{marker, Cause{Reason: "not_json"}},
		{`["` + marker + `"]`, Cause{Reason: "type", Path: "/"}},
		{`{"notes":[]}`, Cause{Reason: "missing", Path: "/verdict"}},
		{`{"verdict":"` + marker + `"}`, Cause{Reason: "value", Path: "/verdict"}},
		{`{"verdict":"pass","` + marker + `":1}`, Cause{Reason: "unexpected", Path: "/"}},
		{`{"verdict":"pass","notes":[{"line":1},{"line":"` + marker + `"}]}`, Cause{Reason: "type", Path: "/notes/*/line"}},
		{`{"verdict":"pass","notes":[{"line":1.5}]}`, Cause{Reason: "type", Path: "/notes/*/line"}},
		{`{"verdict":"pass","pair":[7]}`, Cause{Reason: "type", Path: "/pair/0"}},
		{`{"verdict":"pass","a/b":7}`, Cause{Reason: "type", Path: "/a~1b"}},
		{`{"verdict":"pass","tags":{"` + marker + `":7}}`, Cause{Reason: "type", Path: "/tags/*"}},
		{`{"verdict":"pass","choice":7}`, Cause{Reason: "value", Path: "/choice"}},
	} {
		result, err := checkedResult(tc.answer, schema)
		if result != nil {
			t.Fatal("accepted", tc.answer)
		}
		checkCause(t, err, "invalid_result", tc.want)
	}
	// A path past the bound is left out; the reason stays.
	long := strings.Repeat("n", maxPath)
	_, err := checkedResult(`{}`, resolved(t, `{"required":["`+long+`"]}`))
	checkCause(t, err, "invalid_result", Cause{Reason: "missing"})
}

// Each engine's broken reply keeps its code and names what was wrong.
// Verifies: F1.7.
func TestReplyCause(t *testing.T) {
	const start = `{"type":"stream_started","session_id":"01234567-abcd-1234-dead-0123456789ab"}` + "\n"
	const answer = `{"type":"agent_choice","content":"` + marker + `"}` + "\n"
	const stop = `{"type":"stream_stopped","session_id":"01234567-abcd-1234-dead-0123456789ab","reason":"normal","finish_reason":"stop"}`
	const call = `{"type":"tool_call","tool_call":{"id":"a","function":{"name":"send"}}}` + "\n"
	const failed = `{"type":"tool_call_response","tool_call_id":"a","result":{"isError":true,"output":"` + marker + `"}}` + "\n"
	for _, tc := range []struct {
		stream, code string
		want         Cause
	}{
		{"", "invalid_response", Cause{Reason: "empty"}},
		{start + answer, "invalid_response", Cause{Reason: "cut_off"}},
		{start + stop, "invalid_response", Cause{Reason: "no_answer"}},
		{start + marker + "\n" + answer + stop, "invalid_response", Cause{Reason: "unreadable"}},
		{start + `{"type":"` + marker + `"}` + "\n" + answer + stop, "invalid_response", Cause{Reason: "unknown_event"}},
		{answer + start + stop, "invalid_response", Cause{Reason: "out_of_order"}},
		{start + answer + stop + "\n" + answer, "invalid_response", Cause{Reason: "out_of_order"}},
		{start + answer + strings.Replace(stop, "dead", "beef", 1), "invalid_response", Cause{Reason: "other_session"}},
		{start + answer + strings.Replace(stop, `"stop"`, `"length"`, 1), "invalid_response", Cause{Reason: "unfinished"}},
		{start + strings.Replace(call, "send", marker, 1) + answer + stop, "unexpected_tool", Cause{Reason: "not_granted"}},
		{`{"type":"toolset_info","available_tools":2,"loading":false}` + "\n" + start + answer + stop, "unexpected_tool", Cause{Reason: "wrong_toolset"}},
		{start + call + failed + answer + stop, "tool_failed", Cause{Tool: "manager.send"}},
		{start + `{"type":"error","error":"` + marker + `"}` + "\n" + stop, "driver_failed", Cause{Reason: "engine_error"}},
	} {
		w := newTranscript()
		w.Write([]byte(tc.stream))
		_, err := w.result(nil)
		checkCause(t, err, tc.code, tc.want)
	}
	w := newTranscript()
	_, err := w.Write(make([]byte, maxOutput+1))
	checkCause(t, err, "response_too_large", Cause{Reason: "too_large"})
	if !w.overflow {
		t.Fatal("an oversized reply was not marked")
	}

	const begin = claudeStart
	const use = `{"type":"assistant","session_id":"abc","message":{"id":"m1","content":[{"type":"tool_use","id":"a","name":"mcp__manager__list","input":{}}]}}` + "\n"
	const reply = `{"type":"user","session_id":"abc","message":{"content":[{"type":"tool_result","tool_use_id":"a","content":"` + marker + `"}]}}` + "\n"
	const end = `{"type":"result","subtype":"success","session_id":"abc","result":"` + marker + `"}` + "\n"
	for _, tc := range []struct {
		stream, code string
		want         Cause
	}{
		{"", "init_missing", Cause{Reason: "empty"}},
		{use + reply + end, "init_missing", Cause{Reason: "out_of_order"}},
		{begin + use + reply, "invalid_response", Cause{Reason: "cut_off"}},
		{begin + strings.Replace(end, marker, " ", 1), "invalid_response", Cause{Reason: "no_answer"}},
		{begin + marker + "\n" + end, "invalid_response", Cause{Reason: "unreadable"}},
		{begin + `{"type":"` + marker + `","session_id":"abc"}` + "\n" + end, "invalid_response", Cause{Reason: "unknown_event"}},
		{begin + reply + end, "invalid_response", Cause{Reason: "out_of_order"}},
		{begin + end + end, "invalid_response", Cause{Reason: "out_of_order"}},
		{begin + strings.Replace(use, "abc", "def", 1) + reply + end, "invalid_response", Cause{Reason: "other_session"}},
		{begin + use + end, "invalid_response", Cause{Reason: "unfinished"}},
		{begin + strings.Replace(use, "mcp__manager__list", marker, 1) + reply + end, "unexpected_tool", Cause{Reason: "not_granted"}},
		{begin + use + strings.Replace(reply, `"content":"`+marker, `"is_error":true,"content":"`+marker, 1) + end, "tool_failed", Cause{Tool: "manager.list"}},
		{begin + `{"type":"result","subtype":"error_max_turns","session_id":"abc","is_error":true,"result":"` + marker + `"}` + "\n", "driver_failed", Cause{Reason: "engine_error"}},
		{begin + strings.Repeat("x", maxOutput+1), "response_too_large", Cause{Reason: "too_large"}},
	} {
		w, _ := claudeRun("list")
		w.Write([]byte(tc.stream))
		_, err := w.result(nil)
		checkCause(t, err, tc.code, tc.want)
	}
	// A shaped run without the CLI's object has no answer to check.
	w2, _ := claudeRun("list")
	w2.shaped = true
	w2.Write([]byte(strings.Replace(begin, `["mcp__manager__list"]`, `["StructuredOutput","mcp__manager__list"]`, 1) + end))
	_, err = w2.result(resolved(t, `{"type":"object"}`))
	checkCause(t, err, "invalid_result", Cause{Reason: "absent"})
}

// A failed tool call is named by a key Manager's tool server knows too: the
// Claude CLI's call id, or a Docker Agent call's tool and arguments in one
// form. A call of the same tool with other arguments has another key.
// Verifies: F1.7.
func TestToolCallKeys(t *testing.T) {
	const start = `{"type":"stream_started","session_id":"01234567-abcd-1234-dead-0123456789ab"}` + "\n"
	const call = `{"type":"tool_call","tool_call":{"id":"a","function":{"name":"send","arguments":"{\"message\": \"hi\", \"actor\":\"x\", \"note\": null}"}}}` + "\n"
	const failed = `{"type":"tool_call_response","tool_call_id":"a","result":{"isError":true,"output":"` + marker + `"}}` + "\n"
	w := newTranscript()
	w.Write([]byte(start + call + failed))
	_, err := w.result(nil)
	served := CallKeys("manager.send", "", []byte(`{"actor":"x","message":"hi"}`))
	if len(served) != 1 || FailedCall(err) != served[0] {
		t.Fatal("the failed call's key differs from the one the server recorded", served, FailedCall(err))
	}
	for _, other := range [][]string{
		CallKeys("manager.send", "", []byte(`{"actor":"y","message":"hi"}`)),
		CallKeys("manager.list", "", []byte(`{"actor":"x","message":"hi"}`)),
	} {
		if len(other) != 1 || other[0] == served[0] {
			t.Fatal("another call has the same key", other)
		}
	}
	if keys := CallKeys("manager.send", "", []byte(`"text"`)); len(keys) != 0 {
		t.Fatal("arguments that are not an object have a key", keys)
	}

	const use = `{"type":"assistant","session_id":"abc","message":{"id":"m1","content":[{"type":"tool_use","id":"a","name":"mcp__manager__list","input":{}}]}}` + "\n"
	const reply = `{"type":"user","session_id":"abc","message":{"content":[{"type":"tool_result","tool_use_id":"a","is_error":true,"content":"` + marker + `"}]}}` + "\n"
	c, _ := claudeRun("list")
	c.Write([]byte(claudeStart + use + reply))
	_, err = c.result(nil)
	if keys := CallKeys("manager.list", "a", nil); len(keys) != 2 || FailedCall(err) != keys[0] {
		t.Fatal("the CLI's failed call is not named by its id", keys, FailedCall(err))
	}
}
