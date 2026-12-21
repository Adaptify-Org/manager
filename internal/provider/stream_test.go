package provider

import (
	"strings"
	"testing"
)

// Verifies: S2.7.6.
func TestStreamDecision(t *testing.T) {
	text := `data: {"choices":[{"delta":{"role":"assistant","content":"sun"}}]}

data: {"choices":[{"delta":{"content":"flower"},"finish_reason":"stop"}]}

data: {"usage":{"prompt_tokens":73},"choices":[]}

data: [DONE]
`
	var parts []string
	d, err := streamDecision(strings.NewReader(text), func(s string) { parts = append(parts, s) })
	if err != nil || d.Answer != "sunflower" || d.Tokens.Input != 73 || len(parts) != 2 {
		t.Fatal(d, err, parts)
	}
	call := `data: {"choices":[{"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"c","type":"function","function":{"name":"shell","arguments":"{\"input\":\"ca"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"t note\"}"}}]}}]}

data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}

data: [DONE]
`
	mixed := strings.Replace(call, `"role":"assistant"`, `"role":"assistant","content":"Checking the label."`, 1)
	var progress strings.Builder
	next, err := streamDecision(strings.NewReader(mixed), func(s string) { progress.WriteString(s) })
	if err != nil || next.Answer != "" || next.Call == nil || next.Call.Progress != "Checking the label." || progress.String() != next.Call.Progress {
		t.Fatal(next, err, progress.String())
	}
	emit := func(s string) { t.Fatal("displayed arguments", s) }
	d, err = streamDecision(strings.NewReader(call), emit)
	if err != nil || d.Call == nil || d.Call.ID != "c" || d.Call.Input != "cat note" || d.Call.Name != "shell" {
		t.Fatal(d, err)
	}
	for _, invalid := range []string{strings.Split(call, "data: [DONE]")[0], strings.Replace(call, `"index":0`, `"index":1`, 1), strings.Replace(call, `"finish_reason":"tool_calls"`, `"finish_reason":"length"`, 1), strings.Replace(call, "[DONE]", "{}", 1), strings.Replace(call, `"name":"shell"`, `"name":""`, 1)} {
		if bad, err := streamDecision(strings.NewReader(invalid), emit); err == nil || bad.Call != nil {
			t.Fatal("accepted bad stream", invalid)
		}
	}
}

// Verifies: S2.7.6.
func TestMultilineSSE(t *testing.T) {
	stream := `: keep-alive

event: message
data: {"choices":
data: [{"delta":{"tool_calls":[{"index":0,"id":"c","type":"function","function":{"name":"sh","arguments":""}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"ell","arguments":"{\"command\":\"ls\",\"description\":\"List files\"}"}}]},"finish_reason":"tool_calls"}]}

data: {"choices":[],"usage":{"prompt_tokens":250,"prompt_tokens_details":{"cached_tokens":210},"completion_tokens":9}}

data: [DONE]
`
	d, err := streamDecision(strings.NewReader(stream), func(s string) { t.Fatal(s) })
	if err != nil || d.Call == nil || d.Call.Description != "List files" || d.Call.Input != "ls" || !strings.Contains(d.Tokens.String(), "210 cached · 40 uncached") || d.Tokens.Output != 9 {
		t.Fatal(d, err)
	}
	for _, bad := range []string{`{"prompt_tokens":20}`, `{"prompt_tokens":20,"prompt_cache_hit_tokens":21}`} {
		if usageTokens([]byte(bad)).CacheKnown {
			t.Fatal("invented cache count")
		}
	}
}
