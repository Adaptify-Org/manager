package loop

import (
	"strings"
	"testing"
)

func TestContextBudget(t *testing.T) {
	output := strings.Repeat("α", 512)
	for _, kind := range []string{"chat", "responses", "anthropic"} {
		t.Run(kind, func(t *testing.T) {
			var result any
			switch kind {
			case "chat":
				result = obj("role", "tool", "content", output)
			case "responses":
				result = obj("type", "function_call_output", "output", output)
			case "anthropic":
				result = obj("role", "user", "content", []any{obj("type", "tool_result", "content", output)})
			}
			h := &Host{archive: []any{result}}
			note := obj("role", "assistant", "content", "note")
			h.log.refs = map[any]string{note: "r1.1"}
			a := &Agent{host: h, prompt: "help", items: []any{note, obj("role", "user", "content", "test"), result, result}}
			b := a.contextBudget()
			if b.Setup != 1 || b.Notes != 1 || b.Tools != 256 || b.Conversation != 1 || b.Repeated != 128 || b.Total() != 259 || b.History < 128 {
				t.Fatalf("wrong budget %+v", b)
			}
			if a.contextBudget() != b {
				t.Fatal("recounted history")
			}
			h.archive = append(h.archive, result)
			a.items = a.items[:2]
			after := a.contextBudget()
			if after.History != 2*b.History || after.Repeated != 0 || after.Total() != 3 {
				t.Fatalf("after removal %+v", after)
			}
		})
	}
}
