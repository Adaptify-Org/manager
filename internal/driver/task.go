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
	"manager/internal/shell"
)

// Task is a validated, single-use driver invocation.
// Satisfies: S1.9.3, F1.10.
type Task struct {
	// Account names the approved account that serves this task, and
	// AccountBinding binds its approvals to that account and the model.
	Account        string
	AccountBinding string
	model          string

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
	workflow     string
	profile      connection
	timeout      time.Duration
	deadline     time.Time
	run          func(context.Context, *os.File) (json.RawMessage, error)
	words        engineWords

	// conv is the conversation the Claude CLI keeps for this turn of the
	// operator's text session, and resume marks a turn that continues it.
	conv   *conversation
	resume bool

	// notesTeam marks an online Agent team written for tasks that start on
	// the Actor's notes.
	notesTeam bool

	// Groups is the folder of groups of the run whose message this task
	// answers, where its engine lists its process group.
	Groups string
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

// ValidSkillHint accepts a short, advisory user signal, never a tool grant,
// prompt template or filesystem path to resolve. No hint is also valid.
func ValidSkillHint(text string) bool {
	return text == "" || utf8.ValidString(text) && utf8.RuneCountInString(text) <= 80 && strings.TrimSpace(text) != "" && strings.IndexFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

// Ready checks the selected account's login with Docker Agent's doctor or
// the Claude CLI, in an engine process. The caller runs it after each
// refusal that needs none. A signed-out account refuses the model and
// names the account, so the application can pick another model and the
// operator knows which account to sign in.
func (t *Task) Ready(ctx context.Context) error {
	err := t.login().ready(ctx)
	if errors.Is(err, errLogin) {
		return signedOut(t.Account)
	}
	return forAccount(err, t.Account)
}

// Prepare checks the request and host policy before reserving a Process,
// without starting an engine process; Ready does that. The model is the
// caller's free choice, the Actor's own for none. Its provider selects an
// approved account, the one named when the caller names one. The caller
// cannot reach another account or change one.
func Prepare(ctx context.Context, home, name string, a agent.Actor, brief string, input json.RawMessage, stream *Stream, timeout time.Duration, model, account string) (*Task, error) {
	t := &Task{timeout: timeout, workflow: a.Agent.EffectiveWorkflow()}
	if (model != "" || account != "") && !a.Agent.ModelTask() {
		return nil, errNoAccount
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
	if !decode(input, &q) {
		return nil, fail("invalid_input", "fields")
	}
	if !ValidSkillHint(q.SkillHint) {
		return nil, fail("invalid_input", "fields")
	}
	if strings.TrimSpace(q.Prompt) == "" {
		return nil, fail("invalid_input", "prompt")
	}
	if a.Agent.Driver == "cortexos" && (q.System != "" || q.Schema != nil || q.SkillHint != "") {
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
	if a.Agent.ModelTask() {
		if model == "" {
			model = a.Agent.Model
		}
		if t.Account, err = approved.serve(model, account); err != nil {
			return nil, err
		}
		t.model = model
	}
	t.AccountBinding, err = approved.accountKey(t.Account, t.model)
	if err != nil {
		return nil, err
	}
	t.InboxBinding = inboxBinding(a, approved)
	t.profile = approved
	t.Connection = approved.Name
	t.Usage = &Usage{PromptBytes: len(q.Prompt) + len(q.SkillHint), SystemBytes: len(q.System), SchemaBytes: len(q.Schema), RoleBytes: len(brief)}
	if a.Agent.Driver == "cortexos" {
		// Reviews forward only the user prompt to the remote service.
		t.Usage.RoleBytes = 0
	}
	if stream != nil {
		if err := t.converse(stream, &q.Prompt, q.Schema == nil, a.Agent.PackRepeats, home, account); err != nil {
			return nil, err
		}
	}
	switch a.Agent.Driver {
	case "docker-agent", "claude-code", "codex-cli":
		t.run = func(ctx context.Context, lease *os.File) (json.RawMessage, error) {
			// The record keeps the request without inbox messages.
			request, _ := json.Marshal(q)
			// Inject the inbox after capturing the original turn for history.
			q.Prompt += t.Inbox
			envelope := struct {
				Role             string  `json:"role"`
				Request          any     `json:"request"`
				Memory           *string `json:"memory,omitempty"`
				Record           *string `json:"record,omitempty"`
				HistoryTruncated bool    `json:"history_truncated,omitempty"`
			}{Role: brief, Request: q, HistoryTruncated: t.workflow == "freehand" && stream != nil && stream.truncated}
			// Read the Actor's notes under the lease, from the save its shell
			// restores or the development copy as it is. Only the model
			// receives them. A turn that resumes the CLI's conversation has
			// them, and the record line, from its first turn.
			if notes, ok := t.Workspace.Notes(); ok && !t.resume {
				envelope.Memory, t.Usage.MemoryBytes = &notes, len(notes)
			}
			// One fixed line, counted as framing, names the record of the
			// Actor's earlier runs once there is one.
			if line, ok := t.Record.Line(); ok && !t.resume {
				envelope.Record = &line
			}
			body, err := json.Marshal(envelope)
			if err != nil {
				return nil, errors.New("invalid_input")
			}
			t.Record.Request(request)
			switch {
			case t.login().native():
				return t.runNative(ctx, lease, body, schema)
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

// Start fixes the task's one deadline, its timeout from now, and returns
// ctx bound to it, so that what runs before the engine, as a review's
// gate, takes its time from the same deadline as the engine's turn. Run
// keeps that deadline; a task Run without Start begins it there.
func (t *Task) Start(ctx context.Context) (context.Context, context.CancelFunc) {
	if t.timeout <= 0 {
		return context.WithCancel(ctx)
	}
	if t.deadline.IsZero() {
		t.deadline = time.Now().Add(t.timeout)
		if t.Meter != nil {
			t.Meter.Deadline(t.deadline)
		}
	}
	return context.WithDeadline(ctx, t.deadline)
}

// Run only returns safe error codes. Stderr, payloads and provider errors
// must never be copied into a Process record.
func (t *Task) Run(ctx context.Context, lease *os.File) (json.RawMessage, error) {
	if t.timeout > 0 {
		timed, cancel := t.Start(ctx)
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
