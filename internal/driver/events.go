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
	expected string
	task     *Task
	buffer   bytes.Buffer
	size     int
	pending  map[string]string
	// keys holds each pending call's key, its tool and arguments.
	keys    map[string]string
	answer  strings.Builder
	stopped bool
	failure error
	// seen marks a reply with at least one event, overflow one past the
	// size limit, and reported one with an error event.
	seen        bool
	overflow    bool
	reported    bool
	turnStarted bool
	toolFailed  bool
}

func (w *agentEvents) Write(p []byte) (int, error) {
	if len(p) > maxOutput-w.size {
		w.overflow = true
		return 0, fail("response_too_large", "too_large")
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
	w.seen = true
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
			Function struct {
				Name string
				// Docker Agent writes the arguments as a JSON string.
				Arguments json.RawMessage
			}
		} `json:"tool_call"`
		CallID string `json:"tool_call_id"`
		Result *struct {
			Error bool `json:"isError"`
		}
		// An error event's message, a string or an object, is the
		// engine's words: it goes only to the operator's private file.
		Error json.RawMessage
	}
	t := w.task
	invalid := func(reason string) { w.failure = fail("invalid_response", reason) }
	switch {
	case w.stopped:
		invalid("out_of_order")
		return
	case json.Unmarshal(line, &e) != nil || e.Type == "":
		invalid("unreadable")
		return
	case e.Agent != "" && e.Agent != "root" || w.expected != "" && e.Session != "" && e.Session != w.expected ||
		t.BackendID != "" && e.Session != "" && t.BackendID != e.Session:
		invalid("other_session")
		return
	}
	switch e.Type {
	case "session_title":
		if w.expected == "" {
			invalid("unknown_event")
		} else if e.Session != w.expected {
			invalid("other_session")
		}
		return
	case "toolset_info":
		if !e.Loading && e.Available != len(t.MCP.Tools) {
			w.failure = fail("unexpected_tool", "wrong_toolset")
		}
		return
	case "hook_started", "hook_finished", "team_info", "mcp_init_started", "mcp_init_finished", "user_message", "agent_info", "message_added",
		"agent_choice_reasoning", "agent_choice_reasoning_reset", "partial_tool_call", "tool_call_output", "warning":
		return
	case "stream_started":
		if t.BackendID != "" {
			invalid("out_of_order")
		} else if !sessionID.MatchString(e.Session) {
			invalid("unreadable")
		} else {
			t.BackendID = e.Session
		}
		return
	case "error":
		w.failure, w.reported = fail("driver_failed", "engine_error"), true
		var text string
		if json.Unmarshal(e.Error, &text) != nil {
			text = string(e.Error)
		}
		t.words.keep(text)
		return
	}
	if t.BackendID == "" {
		invalid("out_of_order")
		return
	}
	switch e.Type {
	case "agent_choice":
		if len(w.pending) != 0 {
			invalid("out_of_order")
			return
		}
		w.answer.WriteString(e.Content)
		if t.stream != nil && t.stream.preview && e.Content != "" {
			t.stream.Emit("delta", e.Content)
		}
	case "tool_call":
		name := e.Call.Function.Name
		if !slices.Contains(t.MCP.Tools, name) {
			w.failure = fail("unexpected_tool", "not_granted")
			return
		}
		if e.Call.ID == "" {
			invalid("unreadable")
			return
		}
		if w.pending[e.Call.ID] != "" {
			invalid("out_of_order")
			return
		}
		w.pending[e.Call.ID] = name
		args := []byte(e.Call.Function.Arguments)
		var text string
		if json.Unmarshal(args, &text) == nil {
			args = []byte(text)
		}
		if w.keys == nil {
			w.keys = make(map[string]string)
		}
		w.keys[e.Call.ID] = callArgs("manager."+name, args)
		w.answer.Reset()
		t.Usage.call(name)
		if t.stream != nil {
			t.stream.Emit("tool", "manager."+name)
		}
	case "tool_call_response":
		if w.pending[e.CallID] == "" {
			invalid("out_of_order")
		} else if e.Result == nil {
			invalid("unreadable")
		} else if e.Result.Error {
			w.failure = toolFailed(w.pending[e.CallID], w.keys[e.CallID])
		}
		delete(w.pending, e.CallID)
		delete(w.keys, e.CallID)
	case "token_usage":
		if t.Usage.report(e.Usage) && t.Meter != nil {
			t.Meter.Usage(t.Usage.meter())
		}
	case "stream_stopped":
		if e.Session != t.BackendID {
			invalid("other_session")
		} else if e.Reason != "normal" || e.Finish != "stop" || len(w.pending) != 0 {
			invalid("unfinished")
		}
		w.stopped = true
	default:
		invalid("unknown_event")
	}
}

// exited names how the reply of an engine that exited with an error
// ended: past the size limit, with an error event, part way through its
// stream, or with no word of its own about the failure.
func (w *agentEvents) exited() error {
	switch {
	case w.overflow:
		// The one-shot reply has always failed as driver_failed past the
		// size limit; its cause says so.
		return fail("driver_failed", "too_large")
	case w.reported:
		return fail("driver_failed", "engine_error")
	case w.seen && !w.stopped:
		return fail("driver_failed", "no_result")
	}
	return fail("driver_failed", "exit")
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
	switch {
	case !w.seen:
		return nil, fail("invalid_response", "empty")
	case !w.stopped:
		return nil, fail("invalid_response", "cut_off")
	case strings.TrimSpace(w.answer.String()) == "":
		return nil, fail("invalid_response", "no_answer")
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
