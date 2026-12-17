package provider

import (
	"encoding/json"
	"errors"
	"testing"

	"manager/internal/harness"
)

func TestRejectInvalidCalls(t *testing.T) {
	// A bad argument is never repaired or forwarded as a command.
	for _, tc := range []struct {
		name, finish, content, args string
		count                       int
	}{
		{"truncated", "length", "", `{"input":"echo ok"}`, 1},
		{"stop with call", "stop", "answer", `{"input":"echo ok"}`, 1},
		{"parallel", "tool_calls", "checking", `{"input":"echo ok"}`, 2},
		{"invalid JSON", "tool_calls", "", `{"input":`, 1},
		{"extra key", "tool_calls", "", `{"input":"ok","admin":true}`, 1},
		{"null", "tool_calls", "", `{"input":null}`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := message{Role: "assistant", Content: tc.content}
			for range tc.count {
				call := toolCall{Type: "function", ID: "call"}
				call.Function.Name = "shell"
				call.Function.Arguments = tc.args
				m.Calls = append(m.Calls, call)
			}
			b, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": m, "finish_reason": tc.finish}}})
			if err != nil {
				t.Fatal(err)
			}
			got, err := decision(b)
			if !errors.Is(err, harness.ErrInvalid) || got != (harness.Decision{}) {
				t.Fatal(got, err)
			}
		})
	}
}
