package driver

import (
	"bytes"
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
	expected    string
	task        *Task
	buffer      bytes.Buffer
	size        int
	pending     map[string]string
	answer      strings.Builder
	stopped     bool
	turnStarted bool
	toolFailed  bool
	failure     error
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
	switch w.task.profile.Driver {
	case "claude-code":
		w.failure = w.claude(line)
		return
	case "codex-cli":
		w.failure = w.codex(line)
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
		if t.stream != nil && t.stream.preview && e.Content != "" {
			t.stream.Emit("delta", e.Content)
		}
	case "tool_call":
		w.failure = w.startTool(e.Call.ID, e.Call.Function.Name)
	case "tool_call_response":
		if e.Result == nil {
			w.failure = invalid
			return
		}
		w.failure = w.endTool(e.CallID, e.Result.Error)
	case "token_usage":
		t.Usage.report(e.Usage)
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
	if w.toolFailed {
		return nil, errors.New("tool_failed")
	}
	if w.failure != nil {
		return nil, w.failure
	}
	if !w.stopped || strings.TrimSpace(w.answer.String()) == "" {
		return nil, errors.New("invalid_response")
	}
	return checkedResult(w.answer.String(), schema)
}

func (w *agentEvents) startTool(id, name string) error {
	t := w.task
	if !slices.Contains(t.MCP.Tools, name) {
		return errors.New("unexpected_tool")
	}
	if id == "" || w.pending[id] != "" {
		return errors.New("invalid_response")
	}
	w.pending[id] = name
	w.answer.Reset()
	t.Usage.call(name)
	if t.stream != nil {
		t.stream.Emit("tool", "manager."+name)
	}
	return nil
}

func (w *agentEvents) endTool(id string, failed bool) error {
	if w.pending[id] == "" {
		return errors.New("invalid_response")
	}
	delete(w.pending, id)
	if failed {
		// Native clients can still report billable usage at turn end. Keep
		// reading, but never accept their answer after a failed tool.
		if w.task.profile.Driver == "claude-code" || w.task.profile.Driver == "codex-cli" {
			w.toolFailed = true
			return nil
		}
		return errors.New("tool_failed")
	}
	return nil
}
