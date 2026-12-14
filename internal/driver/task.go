package driver

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"

	"manager/agent"
)

// Task is a validated, single-use driver invocation.
type Task struct {
	InboxBinding string
	Inbox        string
	remember     func(json.RawMessage)
	stream       *Stream
	MCP          MCP
	Usage        *Usage
	BackendID    string
	Connection   string
	profiles     []connection
	timeout      time.Duration
	run          func(context.Context, *os.File) (json.RawMessage, error)
}

// Prepare checks the request and host policy before reserving a Process.
// The caller never gets to supply a backend name or grant additional tools.
func Prepare(ctx context.Context, home, name string, a agent.Actor, brief string, input json.RawMessage, stream *Stream, timeout time.Duration) (*Task, error) {
	t := &Task{timeout: timeout}
	if a.Agent.Driver == "echo" {
		t.run = func(context.Context, *os.File) (json.RawMessage, error) { return input, nil }
		return t, nil
	}
	if a.Agent.Driver == "mcp" {
		return nil, errors.New("client_required")
	}
	var q struct {
		Prompt string          `json:"prompt"`
		System string          `json:"system,omitempty"`
		Schema json.RawMessage `json:"schema,omitempty"`
	}
	if !decode(input, &q) || strings.TrimSpace(q.Prompt) == "" {
		return nil, errors.New("invalid_input")
	}
	if a.Agent.Driver == "cortexos" && (q.System != "" || q.Schema != nil) {
		return nil, errors.New("invalid_input")
	}
	var schema *jsonschema.Resolved
	if q.Schema != nil {
		var s jsonschema.Schema
		var raw any
		if q.Schema[0] != '{' || len(q.Schema) > 65536 || json.Unmarshal(q.Schema, &raw) != nil ||
			!inlineSchema(raw, 0) || json.Unmarshal(q.Schema, &s) != nil {
			return nil, errors.New("invalid_schema")
		}
		var err error
		schema, err = s.Resolve(nil)
		if err != nil {
			return nil, errors.New("invalid_schema")
		}
	}
	approved, err := load(home, name, a)
	if err != nil {
		return nil, err
	}
	t.InboxBinding = inboxBinding(a, approved)
	profiles, err := ready(ctx, approved)
	if err != nil {
		return nil, err
	}
	t.profiles = profiles
	t.Connection = profiles[0].Name
	t.Usage = &Usage{PromptBytes: len(q.Prompt), SystemBytes: len(q.System), SchemaBytes: len(q.Schema), RoleBytes: len(brief)}
	if a.Agent.Driver == "cortexos" {
		// Reviews forward only the user prompt to the remote service.
		t.Usage.RoleBytes = 0
	}
	if stream != nil {
		if err := t.converse(stream, &q.Prompt, q.Schema == nil); err != nil {
			return nil, err
		}
		input, err = json.Marshal(q)
		if err != nil {
			return nil, errors.New("invalid_input")
		}
	}
	switch a.Agent.Driver {
	case "codex":
		t.run = func(ctx context.Context, lease *os.File) (json.RawMessage, error) {
			body := input
			if t.Inbox != "" {
				// Add transient data after converse captured the original
				// prompt. A retry must not append the same batch twice.
				current := q
				current.Prompt += t.Inbox
				body, _ = json.Marshal(current)
			}
			result, id, err := t.profiles[0].codex(ctx, lease, a.Agent.Model, brief, body, schema, t.MCP, t.Usage)
			t.BackendID = id
			return result, err
		}
	case "claude":
		t.BackendID = sessionID()
		system := brief + "\n\n" + q.System
		if schema != nil {
			system += "\nReturn only JSON matching this schema:\n" + string(q.Schema)
		}
		t.run = func(ctx context.Context, lease *os.File) (json.RawMessage, error) {
			return t.profiles[0].claude(ctx, lease, t.BackendID, a.Agent.Model, system, q.Prompt+t.Inbox, schema, t.MCP, t.Usage)
		}
	case "cortexos":
		t.BackendID = "mgr-" + strings.ToLower(rand.Text()[:18])
		t.run = func(ctx context.Context, lease *os.File) (json.RawMessage, error) {
			return t.profiles[0].review(ctx, lease, t.BackendID, q.Prompt)
		}
	}
	return t, nil
}

func sessionID() string {
	var id [16]byte
	rand.Read(id[:])
	id[6], id[8] = id[6]&15|64, id[8]&63|128
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

// Run only returns safe error codes. Stderr, payloads and provider errors
// must never be copied into a Process record.
func (t *Task) Run(ctx context.Context, lease *os.File) (json.RawMessage, error) {
	if t.stream != nil {
		t.stream.tools = t.MCP.Tools
		ctx = context.WithValue(ctx, streamKey{}, t.stream)
	}
	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	if t.Usage != nil {
		t.Usage.Attempts++
	}
	out, err := t.run(ctx, lease)
	for err == quotaRefused && ctx.Err() == nil && len(t.profiles) > 1 {
		next, unavailable := ready(ctx, t.profiles[1:])
		if unavailable != nil || ctx.Err() != nil {
			break
		}
		t.profiles, t.Connection = next, next[0].Name
		if next[0].Driver == "claude" {
			t.BackendID = sessionID()
		}
		t.Usage.Attempts++
		out, err = t.run(ctx, lease)
	}
	switch ctx.Err() {
	case context.Canceled:
		return nil, errors.New("interrupted")
	case context.DeadlineExceeded:
		return nil, errors.New("timeout")
	}
	if err == nil && t.Usage != nil {
		size := len(out)
		var text string
		if json.Unmarshal(out, &text) == nil {
			size = len(text)
		}
		t.Usage.AnswerBytes = &size
	}
	return out, err
}

// An application supplies a small inline result shape. Never resolve a
// remote reference or evaluate an unbounded recursive schema.
func inlineSchema(value any, depth int) bool {
	if depth > 32 {
		return false
	}
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			if key == "$ref" || key == "$dynamicRef" || !inlineSchema(child, depth+1) {
				return false
			}
		}
	case []any:
		for _, child := range v {
			if !inlineSchema(child, depth+1) {
				return false
			}
		}
	}
	return true
}
