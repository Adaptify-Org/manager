package driver

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

var sessionID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

// Parse each bounded line once. Only authorized tool names and plain text
// deltas are visible to a client before the terminal event.
// Satisfies: F1.9, F1.13.
type agentEvents struct {
	expected string
	task     *Task
	buffer   bytes.Buffer
	size     int
	pending  map[string]string
	answer   strings.Builder
	stopped  bool
	failure  error

	// continued marks a run that called continue. ended marks one whose
	// call Manager recorded: its later text is dropped unread, so it is
	// never streamed.
	continued bool
	ended     bool
}

func (w *agentEvents) Write(p []byte) (int, error) {
	if len(p) > maxOutput-w.size {
		return 0, errors.New("response_too_large")
	}
	w.size += len(p)
	w.buffer.Write(p)
	for w.failure == nil {
		i := bytes.IndexByte(w.buffer.Bytes(), '\n')
		if i < 0 {
			break
		}
		w.consume(w.buffer.Next(i + 1))
	}
	return len(p), nil
}

func (w *agentEvents) consume(line []byte) {
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	var e struct {
		Type      string
		Agent     string `json:"agent_name"`
		Session   string `json:"session_id"`
		Content   string
		Reason    string
		Finish    string `json:"finish_reason"`
		Loading   bool
		Available int `json:"available_tools"`
		Usage     json.RawMessage
		Call      struct {
			ID       string
			Function struct{ Name string }
		} `json:"tool_call"`
		CallID string `json:"tool_call_id"`
		Result *struct {
			Error bool `json:"isError"`
		}
	}
	t := w.task
	invalid := errors.New("invalid_response")
	if w.stopped || json.Unmarshal(line, &e) != nil || e.Type == "" || e.Agent != "" && e.Agent != "root" ||
		w.expected != "" && e.Session != "" && e.Session != w.expected ||
		t.BackendID != "" && e.Session != "" && t.BackendID != e.Session {
		w.failure = invalid
		return
	}
	switch e.Type {
	case "session_title":
		if w.expected == "" || e.Session != w.expected {
			w.failure = invalid
		}
		return
	case "toolset_info":
		if !e.Loading && e.Available != len(t.MCP.Tools) {
			w.failure = errors.New("unexpected_tool")
		}
		return
	case "hook_started", "hook_finished", "team_info", "mcp_init_started", "mcp_init_finished", "user_message", "agent_info", "message_added",
		"agent_choice_reasoning", "agent_choice_reasoning_reset", "partial_tool_call", "tool_call_output", "warning":
		return
	case "stream_started":
		if t.BackendID != "" || !sessionID.MatchString(e.Session) {
			w.failure = invalid
			return
		}
		t.BackendID = e.Session
		return
	case "error":
		w.failure = errors.New("driver_failed")
		return
	}
	if t.BackendID == "" {
		w.failure = invalid
		return
	}
	switch e.Type {
	case "agent_choice":
		if len(w.pending) != 0 {
			w.failure = invalid
			return
		}
		w.answer.WriteString(e.Content)
		if t.stream != nil && t.stream.preview && e.Content != "" && !w.ended {
			t.stream.Emit("delta", e.Content)
		}
	case "tool_call":
		name := e.Call.Function.Name
		if !slices.Contains(t.MCP.Tools, name) {
			w.failure = errors.New("unexpected_tool")
			return
		}
		if e.Call.ID == "" || w.pending[e.Call.ID] != "" {
			w.failure = invalid
			return
		}
		w.pending[e.Call.ID] = name
		w.continued = w.continued || name == "continue"
		w.answer.Reset()
		t.Usage.call(name)
		if t.stream != nil {
			t.stream.Emit("tool", "manager."+name)
		}
	case "tool_call_response":
		if w.pending[e.CallID] == "" || e.Result == nil {
			w.failure = invalid
		} else if e.Result.Error {
			w.failure = errors.New("tool_failed")
		} else if w.pending[e.CallID] == "continue" && t.Chain != nil {
			w.ended = w.ended || t.Chain.Recorded()
		}
		delete(w.pending, e.CallID)
	case "token_usage":
		if t.Usage.report(e.Usage) && t.Meter != nil {
			t.Meter.Usage(t.Usage.meter())
		}
	case "stream_stopped":
		if e.Session != t.BackendID || e.Reason != "normal" || e.Finish != "stop" || len(w.pending) != 0 {
			w.failure = invalid
		}
		w.stopped = true
	default:
		w.failure = invalid
	}
}

func (w *agentEvents) result(schema *jsonschema.Resolved) (json.RawMessage, error) {
	if w.failure == nil && w.buffer.Len() != 0 {
		w.consume(w.buffer.Bytes())
	}
	if w.failure != nil {
		return nil, w.failure
	}
	// A run that recorded continue ends here. Its reply is never read. Only
	// a run that called continue asks the registry.
	if c := w.task.Chain; w.stopped && w.continued && c != nil {
		if more, err := c.Next(); err != nil || more {
			return nil, cmp.Or(err, errContinued)
		}
	}
	if !w.stopped || strings.TrimSpace(w.answer.String()) == "" {
		return nil, errors.New("invalid_response")
	}
	return checkedResult(w.answer.String(), schema)
}
