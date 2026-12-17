package direct

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"manager/internal/harness"
)

// Terminal presents an open session. Provider and workspace credentials stay here.
type Terminal func(context.Context, *Chat) error

type Chat struct {
	mu                       sync.Mutex
	pending                  []string
	Model, Mode, ID, Runtime string
	Connection               string
	Verbose                  bool
	c                        *conversation
}

// Update carries public output only. Text is incremental; Activity is a
// transient status, not part of the assistant's final reply.
type Update struct {
	Text, Activity string
	// FollowUp is user input picked up between model requests.
	FollowUp string
	Call     *harness.Call
	ToolDone bool // completion only, never raw command output
	Usage    *harness.Tokens
}

// Read conversation state only between turns. History includes exchanges
// folded out of the model's view, so the human scrollback remains intact.
func (chat *Chat) History() harness.Context { return chat.c.Context }
func (chat *Chat) Meter() harness.Tokens    { return chat.c.LastInput() }
func (chat *Chat) Inspect(command string) (string, error) {
	if command == "/usage" {
		return chat.c.usage() + "\n", nil
	}
	if chat.c.engine != nil && (command == "/context" || command == "/context restore") {
		return chat.c.engineContext(command)
	}
	var out strings.Builder
	showContext(&out, chat.c.Harness, command)
	if command == "/context restore" && len(chat.c.Context) > 0 {
		return out.String(), chat.c.session.save(chat.c.Harness)
	}
	return out.String(), nil
}

// CanInspectTeam excludes classic, private-copy and chat-only sessions.
func (chat *Chat) CanInspectTeam() bool {
	c := chat.c
	return c != nil && c.live && c.engine != nil && c.Tools["shell"] != nil
}

// SetActorStatus is a terminal-only grant, changed only between turns.
func (chat *Chat) SetActorStatus(read func(context.Context) (string, error)) error {
	if !chat.CanInspectTeam() {
		return harness.ErrDenied
	}
	chat.c.actorStatus = read
	return nil
}

func (chat *Chat) Submit(ctx context.Context, prompt string, report func(Update)) (string, error) {
	c := chat.c
	// Keep opted-in diagnostics and private workspaces reachable if the first
	// request fails. An empty checkpoint never contains an unfinished turn.
	if c.session != nil && !c.session.committed && ((c.engine != nil && c.engine.trace) || (!c.live && c.Tools["shell"] != nil)) {
		if err := c.session.save(c.Harness); err != nil {
			return "", fmt.Errorf("cannot create session checkpoint: %w", err)
		}
	}
	if c.undo != nil {
		defer c.undo.finish()
	}
	c.report = report
	defer func() { c.report = nil }()
	if !c.live {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 4*time.Minute)
		defer cancel()
	}
	run := c.Turn
	if c.engine != nil {
		c.pending = chat.takePending
		defer func() { c.pending = nil }()
		run = c.submitEngine
	}
	answer, err := run(ctx, prompt)
	if err != nil {
		return "", err
	}
	if err := c.session.save(c.Harness); err != nil {
		return answer, fmt.Errorf("cannot save session: %w", err)
	}
	if c.gateway != nil && c.gateway.Model != c.modelID {
		if err := c.gateway.rememberModel(c.modelID); err != nil {
			return answer, fmt.Errorf("cannot remember model: %w", err)
		}
	}
	return answer, nil
}

func (c *conversation) stream(text string) {
	if c.report != nil {
		c.report(Update{Text: display(text)})
	} else {
		fmt.Print(display(text))
	}
}

func (c *conversation) observeModel() {
	model := c.Model
	c.Model = func(ctx context.Context, r harness.Request) (harness.Decision, error) {
		d, err := model(ctx, r)
		if err != nil {
			return d, err
		}
		c.present(d)
		return d, nil
	}
}

func (c *conversation) present(d harness.Decision) {
	if c.report != nil {
		c.report(Update{Call: d.Call, Usage: &d.Tokens})
		return
	}
	if call := d.Call; call != nil {
		if call.Progress != "" {
			if !c.streaming {
				fmt.Fprint(os.Stderr, display(call.Progress))
			}
			if !strings.HasSuffix(call.Progress, "\n") {
				fmt.Fprintln(os.Stderr)
			}
		}
		if call.Description != "" {
			fmt.Fprintf(os.Stderr, "› %s\n", strings.Join(strings.Fields(display(call.Description)), " "))
		}
		if call.Name == "shell" && (c.verbose || !c.interactive || call.Description == "") {
			fmt.Fprintf(os.Stderr, "[shell] %q\n", call.Input)
		}
	}
}

// Queue is the only mutable part shared with the foreground terminal. When a
// response ends the turn instead of calling a tool the UI submits the rest
// as the next turn. No queued text is automatically sent after cancellation.
func (chat *Chat) Queue(s string) {
	chat.mu.Lock()
	defer chat.mu.Unlock()
	chat.pending = append(chat.pending, s)
}
func (chat *Chat) Pending() int { chat.mu.Lock(); defer chat.mu.Unlock(); return len(chat.pending) }

// QueuePreview snapshots the newest messages and total under the same lock.
// The worker can take the queue while the terminal is drawing.
func (chat *Chat) QueuePreview(limit int) ([]string, int) {
	chat.mu.Lock()
	defer chat.mu.Unlock()
	n := len(chat.pending)
	start := max(0, n-max(0, limit))
	return slices.Clone(chat.pending[start:]), n
}

func (chat *Chat) TakeBack() string {
	chat.mu.Lock()
	defer chat.mu.Unlock()
	n := len(chat.pending)
	if n == 0 {
		return ""
	}
	s := chat.pending[n-1]
	chat.pending = chat.pending[:n-1]
	return s
}
func (chat *Chat) takePending() []string {
	chat.mu.Lock()
	defer chat.mu.Unlock()
	q := chat.pending
	chat.pending = nil
	return q
}
func (chat *Chat) Next() string {
	chat.mu.Lock()
	defer chat.mu.Unlock()
	if len(chat.pending) == 0 {
		return ""
	}
	s := chat.pending[0]
	chat.pending = chat.pending[1:]
	return s
}
