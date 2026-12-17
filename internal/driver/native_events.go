package driver

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

var invalidNative = errors.New("invalid_response")

// Native clients report a single cumulative usage snapshot at turn end.
// Claude separates fresh, read and written input. Codex already includes
// cache traffic in input. Never infer a price from a subscription or model.
// Satisfies: F2.8, S1.9.3.
func (u *Usage) nativeUsage(raw json.RawMessage, claude bool) {
	if len(raw) == 0 {
		return
	}
	var n struct {
		Input       *int64 `json:"input_tokens"`
		Output      *int64 `json:"output_tokens"`
		Read        *int64 `json:"cached_input_tokens"`
		Write       *int64 `json:"cache_write_input_tokens"`
		Reasoning   *int64 `json:"reasoning_output_tokens"`
		ClaudeRead  *int64 `json:"cache_read_input_tokens"`
		ClaudeWrite *int64 `json:"cache_creation_input_tokens"`
		Details     struct {
			Thinking *int64 `json:"thinking_tokens"`
		} `json:"output_tokens_details"`
	}
	if json.Unmarshal(raw, &n) != nil || n.Input == nil || n.Output == nil {
		u.InvalidCounters = true
		return
	}
	if claude {
		n.Read, n.Write, n.Reasoning = n.ClaudeRead, n.ClaudeWrite, n.Details.Thinking
	}
	for _, v := range []*int64{n.Input, n.Output, n.Read, n.Write, n.Reasoning} {
		if v != nil && (*v < 0 || *v > 1<<40) {
			u.InvalidCounters = true
			return
		}
	}
	var cache int64
	if n.Read != nil {
		cache += *n.Read
	}
	if n.Write != nil {
		cache += *n.Write
	}
	input := *n.Input
	if claude {
		input += cache
	}
	if cache > input || n.Reasoning != nil && *n.Reasoning > *n.Output {
		u.InvalidCounters = true
		return
	}
	u.Tokens = &Tokens{Input: input, Output: *n.Output, CacheRead: n.Read, CacheWrite: n.Write, Reasoning: n.Reasoning}
}

func (w *agentEvents) claude(line []byte) error {
	var e struct {
		Type, Subtype, Result string
		Session               string `json:"session_id"`
		Tools                 []string
		Message               struct {
			Content []struct {
				Type, Name, ID string
				Call           string `json:"tool_use_id"`
				Failed         bool   `json:"is_error"`
			}
		}
		Failed *bool   `json:"is_error"`
		Stop   string  `json:"stop_reason"`
		Cost   float64 `json:"total_cost_usd"`
		Usage  json.RawMessage
	}
	t := w.task
	if w.stopped || json.Unmarshal(line, &e) != nil || !sessionID.MatchString(e.Session) {
		return invalidNative
	}
	const prefix = "mcp__manager__"
	if t.BackendID == "" {
		if e.Type != "system" || e.Subtype != "init" {
			return invalidNative
		}
		if len(e.Tools) != len(t.MCP.Tools) {
			return errors.New("unexpected_tool")
		}
		for _, name := range t.MCP.Tools {
			if !slices.Contains(e.Tools, prefix+name) {
				return errors.New("unexpected_tool")
			}
		}
		t.BackendID = e.Session
		return nil
	}
	if e.Session != t.BackendID {
		return invalidNative
	}
	switch e.Type {
	case "system":
		// Progress only. The terminal usage snapshot already includes thinking.
		if e.Subtype != "thinking_tokens" || len(e.Message.Content) != 0 || len(e.Tools) != 0 {
			return invalidNative
		}
		return nil
	case "rate_limit_event":
		return nil
	case "assistant", "user":
		for _, block := range e.Message.Content {
			switch block.Type {
			case "text", "thinking", "redacted_thinking":
			case "tool_use":
				name, ok := strings.CutPrefix(block.Name, prefix)
				if !ok || e.Type != "assistant" {
					return errors.New("unexpected_tool")
				}
				if err := w.startTool(block.ID, name); err != nil {
					return err
				}
			case "tool_result":
				if e.Type != "user" {
					return invalidNative
				}
				if err := w.endTool(block.Call, block.Failed); err != nil {
					return err
				}
			default:
				return invalidNative
			}
		}
	case "result":
		t.Usage.nativeUsage(e.Usage, true)
		if e.Cost > 0 && e.Cost < 1e9 {
			t.Usage.CostUSD = &e.Cost
		}
		if e.Failed == nil || *e.Failed || e.Subtype != "success" || e.Stop != "end_turn" || len(w.pending) > 0 {
			return invalidNative
		}
		w.answer.WriteString(e.Result)
		w.stopped = true
	default:
		return invalidNative
	}
	return nil
}

func (w *agentEvents) codex(line []byte) error {
	var e struct {
		Type   string
		Thread string `json:"thread_id"`
		Item   struct {
			Type, ID, Text, Phase, Server, Tool, Status string
			Error                                       json.RawMessage
			Result                                      *struct {
				Failed bool `json:"isError"`
			}
		}
		Usage json.RawMessage
	}
	t := w.task
	if w.stopped || json.Unmarshal(line, &e) != nil {
		return invalidNative
	}
	if t.BackendID == "" {
		if e.Type != "thread.started" || !sessionID.MatchString(e.Thread) {
			return invalidNative
		}
		t.BackendID = e.Thread
		return nil
	}
	if e.Thread != "" && e.Thread != t.BackendID {
		return invalidNative
	}
	if !w.turnStarted {
		if e.Type != "turn.started" {
			return invalidNative
		}
		w.turnStarted = true
		return nil
	}
	switch e.Type {
	case "item.started", "item.completed":
		i := e.Item
		switch i.Type {
		case "reasoning":
			return nil
		case "agent_message":
			if e.Type == "item.completed" && (i.Phase == "" || i.Phase == "final_answer") {
				w.answer.Reset()
				w.answer.WriteString(i.Text)
			}
		case "mcp_tool_call":
			if i.Server != "manager" {
				return errors.New("unexpected_tool")
			}
			if e.Type == "item.started" {
				return w.startTool(i.ID, i.Tool)
			}
			if w.pending[i.ID] != i.Tool || i.Tool == "" {
				return invalidNative
			}
			failed := i.Status != "completed" || i.Result == nil || i.Result.Failed
			return w.endTool(i.ID, failed || len(i.Error) > 0 && string(i.Error) != "null")
		default:
			return errors.New("unexpected_tool")
		}
	case "turn.completed":
		t.Usage.nativeUsage(e.Usage, false)
		if len(w.pending) > 0 {
			return invalidNative
		}
		w.stopped = true
	default:
		return invalidNative
	}
	return nil
}
