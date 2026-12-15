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
	"manager/internal/shell"
)

// continuedRun opens each fresh run of a task that called continue.
// Satisfies: F1.24.
const continuedRun = "This is run %d of the same task, started fresh after continue. Only memory carries over from the earlier runs."

var errContinued = errors.New("continued")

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
	BackendID    string
	Connection   string
	profile      connection
	timeout      time.Duration
	run          func(context.Context, *os.File) (json.RawMessage, error)

	// Chain links the runs of a task that may call continue.
	Chain *Chain
}

// Chain reads and records a task's continue in the registry. Recorded
// tells whether the current run recorded continue, so its later text is
// never streamed. Next runs after a run that called continue ended
// normally, before its reply is read: it tells whether a fresh run of the
// same task starts, or fails the task with a safe error. Started records
// that run n starts, once the workspace is free.
type Chain struct {
	Recorded func() bool
	Next     func() (bool, error)
	Started  func(run int) error
}

// handOver bounds the wait for the last run's tool server to let go of the
// workspace. Closing takes it a few seconds; past this bound another
// session holds it, and the next run's first command would fail.
var handOver = 30 * time.Second

// Meter receives a running task's deadline when its timer starts, and a
// copy of its usage after each reported model call or broken usage event.
// Each method runs on the task's own path, so it must return at once and
// can never fail the task.
type Meter interface {
	Deadline(time.Time)
	Usage(Usage)
}

// Ready checks the engine's version, or the Claude CLI's login, in an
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
			prompt := q.Prompt
			// Inject the inbox after capturing the original turn for history.
			q.Prompt += t.Inbox
			envelope := struct {
				Role      string  `json:"role"`
				Request   any     `json:"request"`
				Memory    *string `json:"memory,omitempty"`
				Continued string  `json:"continued,omitempty"`
			}{Role: brief, Request: q}
			for {
				// Read the Actor's notes under the lease, from the save its shell
				// restores or the development copy as it is. Only the model
				// receives them.
				envelope.Memory = nil
				if notes, ok := t.Workspace.Notes(); ok {
					envelope.Memory = &notes
					t.Usage.notes(len(notes))
				}
				body, err := json.Marshal(envelope)
				if err != nil {
					return nil, errors.New("invalid_input")
				}
				var out json.RawMessage
				switch {
				case t.login().Driver == "claude":
					out, err = t.runClaude(ctx, lease, body, schema)
				case t.ResidentDir != "":
					out, err = t.runResident(ctx, body, schema)
				default:
					out, err = t.runAgent(ctx, lease, body, schema)
				}
				if !errors.Is(err, errContinued) {
					return out, err
				}
				// The same request goes on in a fresh engine run once the last
				// one has let go of the workspace. The inbox came only once.
				q.Prompt, t.BackendID = prompt, ""
				envelope.Request = q
				wait, cancel := context.WithTimeout(ctx, handOver)
				err = t.Workspace.Released(wait)
				cancel()
				if err != nil {
					return nil, errors.New("workspace_failed")
				}
				run := max(t.Usage.ModelRuns, 1) + 1
				if t.Chain.Started(run) != nil {
					return nil, errors.New("registry_unavailable")
				}
				t.Usage.rerun()
				t.Usage.ModelRuns = run
				envelope.Continued = fmt.Sprintf(continuedRun, run)
			}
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
