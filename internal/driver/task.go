package driver

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"

	"manager/agent"
)

// Task is a validated, single-use driver invocation.
// Satisfies: S1.9.3, F1.10.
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
	BackendID    string
	Connection   string
	workflow     string
	profile      connection
	timeout      time.Duration
	run          func(context.Context, *os.File) (json.RawMessage, error)
}

// ValidSkillHint accepts a short, advisory user signal, never a tool grant,
// prompt template or filesystem path to resolve. No hint is also valid.
func ValidSkillHint(text string) bool {
	return text == "" || utf8.ValidString(text) && utf8.RuneCountInString(text) <= 80 && strings.TrimSpace(text) != "" && strings.IndexFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

// Prepare checks the request and host policy before reserving a Process.
// An alternate model must be granted on the same connection.
func Prepare(ctx context.Context, home, name string, a agent.Actor, brief string, input json.RawMessage, stream *Stream, timeout time.Duration, engine string) (*Task, error) {
	t := &Task{timeout: timeout, workflow: a.Agent.EffectiveWorkflow()}
	if engine != "" && !a.Agent.ModelTask() {
		return nil, errEngine
	}
	if a.Agent.Driver == "echo" {
		t.run = func(context.Context, *os.File) (json.RawMessage, error) { return input, nil }
		return t, nil
	}
	if a.Agent.Driver == "mcp" || a.Agent.Driver == "harness" {
		return nil, errors.New("client_required")
	}
	var q struct {
		Prompt    string          `json:"prompt"`
		SkillHint string          `json:"skill_hint,omitempty"`
		System    string          `json:"system,omitempty"`
		Schema    json.RawMessage `json:"schema,omitempty"`
	}
	if !decode(input, &q) || strings.TrimSpace(q.Prompt) == "" || !ValidSkillHint(q.SkillHint) {
		return nil, errors.New("invalid_input")
	}
	if a.Agent.Driver == "cortexos" && (q.System != "" || q.Schema != nil || q.SkillHint != "") {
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
	if err := approved.ready(ctx); err != nil {
		return nil, err
	}
	t.profile = approved
	t.Connection = approved.Name
	t.Usage = &Usage{PromptBytes: len(q.Prompt) + len(q.SkillHint), SystemBytes: len(q.System), SchemaBytes: len(q.Schema), RoleBytes: len(brief)}
	if a.Agent.Driver == "cortexos" {
		// Reviews forward only the user prompt to the remote service.
		t.Usage.RoleBytes = 0
	}
	if stream != nil {
		if err := t.converse(stream, &q.Prompt, q.Schema == nil, a.Agent.PackRepeats); err != nil {
			return nil, err
		}
	}
	switch a.Agent.Driver {
	case "docker-agent", "claude-code", "codex-cli":
		t.run = func(ctx context.Context, lease *os.File) (json.RawMessage, error) {
			// Inject the inbox after capturing the original turn for history.
			q.Prompt += t.Inbox
			body, err := json.Marshal(struct {
				Role             string `json:"role"`
				Request          any    `json:"request"`
				HistoryTruncated bool   `json:"history_truncated,omitempty"`
			}{brief, q, t.workflow == "freehand" && stream != nil && stream.truncated})
			if err != nil {
				return nil, errors.New("invalid_input")
			}
			if a.Agent.Driver != "docker-agent" {
				return t.runNative(ctx, lease, body, schema)
			}
			if t.ResidentDir != "" {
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
		timed, cancel := context.WithTimeout(ctx, t.timeout)
		defer cancel()
		ctx = timed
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
