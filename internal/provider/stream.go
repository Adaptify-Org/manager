// Stream assembly adapted from GoHand internal/providers/chat/stream.go (MIT).
// See packaging/THIRD_PARTY_NOTICES.
package provider

import (
	"encoding/json"
	"io"
	"strings"

	"manager/internal/harness"
)

// Decode a single streamed decision. Text may be displayed immediately, but
// nothing can execute until the full call and stream terminator are valid.
func streamDecision(in io.Reader, emit func(string)) (harness.Decision, error) {
	bad := harness.Decision{}
	var text, args strings.Builder
	var call toolCall
	var finish string
	var usage json.RawMessage
	var hasCall bool
	done := false
	err := iterSSE(io.LimitReader(in, 16<<20), func(ev sseEvent) bool {
		raw := strings.TrimSpace(ev.Data)
		if ev.Event == "error" {
			return false
		}
		if raw == "[DONE]" {
			done = true
			return false
		}
		var event struct {
			Error   json.RawMessage `json:"error"`
			Usage   json.RawMessage `json:"usage"`
			Choices []struct {
				Index  int    `json:"index"`
				Finish string `json:"finish_reason"`
				Delta  struct {
					Role, Content string
					Calls         []struct {
						Index int `json:"index"`
						toolCall
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(raw), &event) != nil || event.Error != nil || len(event.Choices) > 1 {
			return false
		}
		if len(event.Usage) > 0 && string(event.Usage) != "null" {
			usage = event.Usage
		}
		if len(event.Choices) == 0 {
			return true
		}
		c := event.Choices[0]
		d := c.Delta
		if c.Index != 0 || finish != "" || d.Role != "" && d.Role != "assistant" || len(d.Calls) > 1 {
			return false
		}
		if d.Content != "" {
			text.WriteString(d.Content)
			emit(d.Content)
		}
		if len(d.Calls) == 1 {
			x := d.Calls[0]
			if x.Index != 0 || hasCall && x.ID != "" && x.ID != call.ID || x.Type != "" && x.Type != "function" {
				return false
			}
			if !hasCall {
				call.ID = x.ID
				call.Type = "function"
				hasCall = true
			}
			if len(call.Function.Name)+len(x.Function.Name) > 128 {
				return false
			}
			call.Function.Name += x.Function.Name
			args.WriteString(x.Function.Arguments)
		}
		if args.Len()+text.Len() > 2<<20 {
			return false
		}
		finish = c.Finish
		return true
	})
	if err != nil || !done || finish == "" {
		return bad, harness.ErrInvalid
	}
	m := message{Role: "assistant", Content: text.String()}
	if hasCall {
		call.Function.Arguments = args.String()
		m.Calls = []toolCall{call}
	}
	return complete(m, finish, usage)
}
