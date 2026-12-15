package driver

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"

	"manager/agent"
	"manager/internal/shell"
)

// Task is a validated, single-use driver invocation.
type Task struct {
	Engine        string
	EngineBinding string

	ResidentDir  string
	OpenTurn     func() (*Turn, error)
	ProcessID    string
	InboxBinding string
	Inbox        string
	remember     func(json.RawMessage)
	stream       *Stream
	MCP          MCP
	Usage        *Usage
	Meter        Meter
	Workspace    shell.Config
	Record       shell.Record
	BackendID    string
	Connection   string
	profile      connection
	timeout      time.Duration
	run          func(context.Context, *os.File) (json.RawMessage, error)
	words        engineWords

	// notesTeam marks an online Agent team written for tasks that start on
	// the Actor's notes.
	notesTeam bool
}

// onNotes reports whether the task starts on the Actor's notes: its shell
// uses a saved workspace or a development copy, never a review copy. Its
// engine's automatic compaction is off, so nothing summarises its context
// behind its back.
// Satisfies: F1.23.
func (t *Task) onNotes() bool { return t.notesTeam || t.Workspace.Notebook() }

// Meter receives a running task's deadline when its timer starts, and a
// copy of its usage after each reported model call or broken usage event.
// Each method runs on the task's own path, so it must return at once and
// can never fail the task.
type Meter interface {
	Deadline(time.Time)
	Usage(Usage)
}

// Ready checks the login with Docker Agent's doctor or the Claude CLI, in an
// engine process. The caller runs it after each refusal that needs none.
func (t *Task) Ready(ctx context.Context) error {
	return t.login().ready(ctx)
}

// Prepare checks the request and host policy before reserving a Process,
// without starting an engine process; Ready does that. The caller may
// select only an approved alias on the existing connection.
func Prepare(ctx context.Context, home, name string, a agent.Actor, brief string, input json.RawMessage, stream *Stream, timeout time.Duration, engine string) (*Task, error) {
	t := &Task{timeout: timeout}
	if engine != "" && !a.Agent.ModelTask() {
		return nil, errEngine
	}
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
	if !decode(input, &q) {
		return nil, fail("invalid_input", "fields")
	}
	if strings.TrimSpace(q.Prompt) == "" {
		return nil, fail("invalid_input", "prompt")
	}
	if a.Agent.Driver == "cortexos" && (q.System != "" || q.Schema != nil) {
		return nil, fail("invalid_input", "unsupported")
	}
	var schema *jsonschema.Resolved
	if q.Schema != nil {
		var s jsonschema.Schema
		var raw any
		// The schema goes to the engine on its command line, which shares
		// the system's argument limit (1 MiB on macOS) with the prompt and
		// environment. 64 KiB keeps it well inside; a larger one is refused
		// before the task starts.
		switch {
		case q.Schema[0] != '{':
			return nil, fail("invalid_schema", "not_object")
		case len(q.Schema) > 65536:
			return nil, fail("invalid_schema", "too_large")
		case json.Unmarshal(q.Schema, &raw) != nil:
			return nil, fail("invalid_schema", "not_object")
		case !inlineSchema(raw):
			return nil, fail("invalid_schema", "not_inline")
		case json.Unmarshal(q.Schema, &s) != nil:
			return nil, fail("invalid_schema", "keyword")
		}
		var err error
		schema, err = s.Resolve(nil)
		if err != nil {
			return nil, fail("invalid_schema", "keyword")
		}
	}
	approved, err := load(home, name, a)
	if err != nil {
		return nil, err
	}
	if engine == "" {
		engine = approved.defaultEngine()
	}
	t.Engine = engine
	t.EngineBinding, err = approved.engineKey(engine)
	if err != nil {
		return nil, err
	}
	t.InboxBinding = inboxBinding(a, approved)
	t.profile = approved
	t.Connection = approved.Name
	t.Usage = &Usage{PromptBytes: len(q.Prompt), SystemBytes: len(q.System), SchemaBytes: len(q.Schema), RoleBytes: len(brief)}
	if a.Agent.Driver == "cortexos" {
		// Reviews forward only the user prompt to the remote service.
		t.Usage.RoleBytes = 0
	}
	if stream != nil {
		if err := t.converse(stream, &q.Prompt, q.Schema == nil); err != nil {
			return nil, err
		}
	}
	switch a.Agent.Driver {
	case "docker-agent":
		t.run = func(ctx context.Context, lease *os.File) (json.RawMessage, error) {
			// The record keeps the request without inbox messages.
			request, _ := json.Marshal(q)
			// Inject the inbox after capturing the original turn for history.
			q.Prompt += t.Inbox
			envelope := struct {
				Role    string  `json:"role"`
				Request any     `json:"request"`
				Memory  *string `json:"memory,omitempty"`
				Record  *string `json:"record,omitempty"`
			}{Role: brief, Request: q}
			// Read the Actor's notes under the lease, from the save its shell
			// restores or the development copy as it is. Only the model
			// receives them.
			if notes, ok := t.Workspace.Notes(); ok {
				envelope.Memory, t.Usage.MemoryBytes = &notes, len(notes)
			}
			// One fixed line, counted as framing, names the record of the
			// Actor's earlier runs once there is one.
			if line, ok := t.Record.Line(); ok {
				envelope.Record = &line
			}
			body, err := json.Marshal(envelope)
			if err != nil {
				return nil, errors.New("invalid_input")
			}
			t.Record.Request(request)
			switch {
			case t.login().Driver == "claude":
				return t.runClaude(ctx, lease, body, schema)
			case t.ResidentDir != "":
				return t.runResident(ctx, body, schema)
			}
			return t.runAgent(ctx, lease, body, schema)
		}
	case "cortexos":
		t.BackendID = "mgr-" + strings.ToLower(rand.Text()[:18])
		t.run = func(ctx context.Context, lease *os.File) (json.RawMessage, error) {
			return t.profile.review(ctx, lease, t.BackendID, q.Prompt)
		}
	default:
		return nil, errors.New("connection_invalid")
	}
	return t, nil
}

// Run only returns safe error codes. Stderr, payloads and provider errors
// must never be copied into a Process record.
func (t *Task) Run(ctx context.Context, lease *os.File) (json.RawMessage, error) {
	if t.timeout > 0 {
		deadline := time.Now().Add(t.timeout)
		timed, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		ctx = timed
		if t.Meter != nil {
			t.Meter.Deadline(deadline)
		}
	}
	if t.Usage != nil {
		t.Usage.Attempts++
	}
	out, err := t.run(ctx, lease)
	if errors.Is(err, errCleanup) {
		return nil, err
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
func inlineSchema(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			if key == "$ref" || key == "$dynamicRef" || !inlineSchema(child) {
				return false
			}
		}
	case []any:
		for _, child := range v {
			if !inlineSchema(child) {
				return false
			}
		}
	}
	return true
}
