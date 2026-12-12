package driver

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
)

// Progress is an allowlist over the same bounded stdout that the normal
// result validators consume. Never forward provider JSON, tool arguments,
// reasoning, credentials, or previews of schema-constrained responses.
type streamKey struct{}

type progressWriter struct {
	output   *limitedOutput
	stream   *Stream
	provider string
	offset   int
	blocked  bool
}

func (w *progressWriter) Write(data []byte) (int, error) {
	n, err := w.output.Write(data)
	if err != nil {
		return n, err
	}
	for {
		tail := w.output.buf.Bytes()[w.offset:]
		i := bytes.IndexByte(tail, '\n')
		if i < 0 {
			break
		}
		w.report(tail[:i])
		w.offset += i + 1
	}
	return n, nil
}

func (w *progressWriter) report(line []byte) {
	s := w.stream
	var e struct {
		Type      string
		SessionID string `json:"session_id"`
		Item      struct{ Type, Server, Tool, Text, Status string }
		Event     struct {
			Type  string
			Delta struct{ Type, Text string }
		}
		Message struct {
			Content []struct {
				Type, Name string
				Error      bool `json:"is_error"`
			}
		}
	}
	if w.blocked || json.Unmarshal(line, &e) != nil {
		w.blocked = true
		return
	}
	switch w.provider {
	case "codex":
		if !strings.HasPrefix(e.Type, "item.") {
			return
		}
		switch e.Item.Type {
		case "mcp_tool_call":
			if e.Item.Server != "manager" || !slices.Contains(s.tools, e.Item.Tool) || (e.Type == "item.completed" && e.Item.Status != "completed") {
				w.blocked = true
			} else if e.Type == "item.started" {
				s.Emit("tool", "manager."+e.Item.Tool)
			}
		case "reasoning", "agent_message":
		default:
			w.blocked = true
		}
		if s.preview && e.Type == "item.completed" && e.Item.Type == "agent_message" && e.Item.Text != "" {
			s.Emit("message", e.Item.Text)
		}
	case "claude":
		if e.SessionID != s.session {
			w.blocked = e.SessionID != ""
			return
		}
		if s.preview && e.Type == "stream_event" && e.Event.Type == "content_block_delta" && e.Event.Delta.Type == "text_delta" {
			s.Emit("delta", e.Event.Delta.Text)
		}
		if e.Type == "assistant" || e.Type == "user" {
			for _, block := range e.Message.Content {
				if block.Error {
					w.blocked = true
					return
				}
				if block.Type == "tool_use" {
					name, ok := strings.CutPrefix(block.Name, "mcp__manager__")
					if !ok || !slices.Contains(s.tools, name) || e.Type != "assistant" {
						w.blocked = true
						return
					}
					s.Emit("tool", "manager."+name)
				}
			}
		}
	}
}
