package loop

import (
	"strings"
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

func TestNativeGroupEdits(t *testing.T) {
	for _, protocol := range []string{RESPONSES, ANTHROPIC} {
		t.Run(protocol, func(t *testing.T) {
			p, err := GetProvider(protocol)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			initial := p.User([]any{obj("type", "input_text", "text", "original")})
			batch := func(text string) []any {
				if protocol == RESPONSES {
					return []any{obj("type", "reasoning", "encrypted_content", "opaque"), obj("type", "message", "role", "assistant", "content", "progress"), obj("type", "function_call", "name", "bash", "call_id", "a"), obj("type", "function_call", "name", "bash", "call_id", "b"), p.ToolResult("a", text), p.ToolResult("b", "also")}
				}
				return []any{obj("role", "assistant", "content", []any{obj("type", "thinking", "signature", "opaque"), obj("type", "redacted_thinking", "data", "opaque"), obj("type", "tool_use", "id", "a", "name", "bash"), obj("type", "tool_use", "id", "b", "name", "bash")}), p.ToolResult("a", text), p.ToolResult("b", "also")}
			}
			first, second := batch("result-1"), batch("result-2"+strings.Repeat(" long", 9))
			old := append(append([]any{initial}, first...), second...)
			h := Host{archive: old, projection: old}
			raw, refs := h.nativeFile()
			if len(refs.refs) != 3 || strings.Contains(raw, "opaque") || !strings.Contains(raw, "result-1") {
				t.Fatal(raw)
			}
			rows, ok := refs.apply(protocol, raw)
			if !ok || len(rows) != len(old) {
				t.Fatal(raw)
			}
			for i, x := range rows {
				if old[i] != x {
					t.Fatal("native record replaced")
				}
			}
			id := h.log.refs[second[0]]
			next, ok := refs.apply(protocol, `{"items":[{"text":"shorter"},{"ref":"`+id+`"},{"ref":"m1"}]}`)
			if !ok || len(next) != len(second)+2 || next[1] != second[0] || next[len(next)-1] != initial || get(next[0].(*jsonx.Object), "role") != "assistant" {
				t.Fatal("wrong reordered group")
			}
			stubbed, ok := refs.apply(protocol, `{"items":[{"ref":"`+id+`","trim":"[trimmed] see archive"}]}`)
			if text := jsonx.MustMarshal(stubbed, jsonx.Compact); !ok || len(stubbed) != len(second) || stubbed[0] != second[0] || strings.Contains(text, "result-2") || !strings.Contains(text, "[trimmed] see archive") || !strings.Contains(text, "opaque") || !strings.Contains(text, "also") {
				t.Fatal("results not stubbed: " + text)
			}
			if text := jsonx.MustMarshal(second, jsonx.Compact); !strings.Contains(text, "result-2") || strings.Contains(text, "[trimmed]") {
				t.Fatal("stub changed the archived record")
			}
			if groups, ok := nativeGroups(stubbed); !ok || len(groups) != 1 {
				t.Fatal("stubbed group no longer pairs calls with results")
			}
			for _, bad := range []string{`{"items":[{"ref":"m1","trim":"gone"}]}`, `{"items":[{"ref":"m1","trim":"[trimmed] a\nb"}]}`, `{"items":[{"ref":"m1","trim":"[trimmed]` + strings.Repeat("x", 240) + `"}]}`, `{"items":[{"ref":"m1","preview":"altered"}]}`, `{"items":[{"ref":"m1"},{"ref":"m1"}]}`, `{"items":[{"ref":"m3"}]}`, `{"items":[{"ref":"m1","role":"user"}]}`, `{"items":[{"text":"invented","role":"developer"}]}`, `{"items":[{"type":"function_call","name":"bash"}]}`, `{"items":[],"note":"` + strings.Repeat("a", 65537) + `"}`, `{"items":[],"grant":true}`, `{"items":null}`} {
				if _, ok := refs.apply(protocol, bad); ok {
					t.Fatal("invalid edit accepted")
				}
			}
			for _, broken := range [][]any{first[:len(first)-1], first[len(first)-1:], append(first[:len(first)-1:len(first)-1], p.ToolResult("x", "extra"))} {
				h.projection = broken
				if raw, _ := h.nativeFile(); raw != "" {
					t.Fatal("partial group editable")
				}
			}
		})
	}
}

func TestNativePinnedRequests(t *testing.T) {
	p, _ := GetProvider(RESPONSES)
	defer p.Close()
	user := func(s string) any { return p.User([]any{obj("type", "input_text", "text", s)}) }
	old, current, later := user("old"), user("active"), user("followup")
	h := Host{NativeEdit: true, archive: []any{old}}
	h.archiveInput(current)
	h.archive = append(h.archive, obj("type", "function_call", "call_id", "1", "name", "bash"), p.ToolResult("1", "finished"))
	h.archiveInput(later)
	h.projection = h.archive
	raw, proj := h.nativeFile()
	if strings.Contains(raw, "active") || strings.Contains(raw, "followup") {
		t.Fatal(raw)
	}
	next, ok := proj.apply(RESPONSES, raw)
	if !ok || len(next) != 5 || next[1] != current || next[4] != later {
		t.Fatal("reformatted edit moved protected inputs")
	}
	for i := 0; i < 2; i++ {
		_, proj = h.nativeFile()
		next, ok = proj.apply(RESPONSES, `{"items":[],"note":"keep"}`)
		if !ok || len(next) != 3 || next[1] != current || next[2] != later {
			t.Fatal("lost current inputs")
		}
		h.projection = next
	}
}
