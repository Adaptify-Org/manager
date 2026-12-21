package direct

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"manager/internal/harness"
)

// Terminal presents an open session. Provider and workspace credentials stay here.
type Terminal func(context.Context, *Chat) error

type Chat struct {
	TaskLabel                string // immutable, set only by the task launcher
	mu                       sync.Mutex
	pending                  []string
	abortRequest             func()
	urgent                   bool
	interrupted              bool
	Model, Mode, ID, Runtime string
	Connection               string
	account                  string
	Verbose                  bool
	c                        *conversation
}

// Update carries public output only. Text is incremental; Activity is a
// transient status, not part of the assistant's final reply.
type Update struct {
	Clarify        *Clarification
	SignIn         *SignInPause
	Text, Activity string
	RequestStart   bool
	Budget         *ContextBudget
	Replay         *ReplayHint
	// FollowUp is user input picked up between model requests.
	FollowUp  string
	Call      *harness.Call
	ToolDone  bool // completion only, never raw command output
	ShellExit *int // nil unless the shell reported an exit code
	TimedOut  bool
	Usage     *harness.Tokens
}

// Extract only the shell wrapper's status, never a line of command output.
func toolCompletion(name, output string) Update {
	u := Update{ToolDone: true}
	if name != "shell" {
		return u
	}
	status, _, _ := strings.Cut(output, "\n")
	if raw, ok := strings.CutPrefix(status, "exit="); ok {
		if n, err := strconv.Atoi(raw); err == nil {
			u.ShellExit = &n
		}
	} else if status == "command timed out" || strings.HasPrefix(status, "timeout=") {
		u.TimedOut = true
	}
	return u
}

// Read conversation state only between turns. History includes exchanges
// folded out of the model's view, so the human scrollback remains intact.
func (chat *Chat) History() harness.Context { return chat.c.Context }
func (chat *Chat) Meter() harness.Tokens    { return chat.c.LastInput() }
func (chat *Chat) Inspect(command string) (string, error) {
	if command == "/desk" {
		return deskReport(chat.Desk()), nil
	}
	if command == "/usage" {
		return chat.c.usage() + "\n", nil
	}
	if chat.c.engine != nil && chat.c.engine.protocol != claudeProtocol && (command == "/context" || command == "/context restore") {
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

// CanShareTerminal reports whether the active runner supports pane requests.
func (chat *Chat) CanShareTerminal() bool {
	return chat.CanInspectTeam()
}

// SetTerminal is a per-turn grant for the direct GoHand UI only.
func (chat *Chat) SetTerminal(call func(context.Context, string) (string, error), propose bool) {
	if !chat.CanShareTerminal() {
		return
	}
	chat.c.pane, chat.c.paneWrite = call, propose
}

func (chat *Chat) Submit(ctx context.Context, prompt string, report func(Update)) (string, error) {
	if chat.Owned() {
		m := chat.c.messaging
		if m == nil || m.Working == nil {
			return "", errActorPinned
		}
		if err := m.Working(true); err != nil {
			return "", err
		}
		answer, err := chat.submit(ctx, prompt, report)
		return answer, errors.Join(err, m.Working(false))
	}
	if l := chat.c.launch.task; l != nil {
		l.markWorking('1')
		defer l.markWorking('0')
		l.work.Turns++
		l.work.Interrupted = true
		answer, err := chat.submit(ctx, prompt, report)
		l.work.Interrupted = err != nil
		return answer, err
	}
	return chat.submit(ctx, prompt, report)
}

// SubmitBoard is called only inside a runtime-admitted turn. The label is
// constructed by the runtime from IDs; no Board text enters the user queue.
// A peer never inherits the participant's private conversation. Only the
// original session may continue its own work after a matching answer.
func (chat *Chat) SubmitBoard(ctx context.Context, label string, continuation, shell bool, report func(Update)) (string, error) {
	if !chat.Owned() || chat.c.messaging == nil || !chat.CanInspectTeam() && (!chat.BoardOnly() || shell) {
		return "", errActorPinned
	}
	return chat.submit(context.WithValue(ctx, boardEventKey{}, boardEvent{continuation, shell}), label, report)
}

type boardEventKey struct{}
type boardEvent struct{ continuation, shell bool }

func (chat *Chat) submit(ctx context.Context, prompt string, report func(Update)) (string, error) {
	c := chat.c
	c.session.markTurn('1')
	defer c.session.markTurn('0')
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
	var before usageCounts
	if c.session != nil && c.engine != nil {
		before = engineCounts(c.engine.state)
	}
	run := c.Turn
	if c.engine != nil {
		c.pending = chat.takePending
		c.requestAbort = chat.requestAbort
		defer func() { c.pending = nil; c.requestAbort = nil; chat.requestAbort(nil) }()
		run = c.submitEngine
	}
	answer, err := run(ctx, prompt)
	if err != nil {
		return "", err
	}
	if s := c.session; s != nil {
		if c.engine == nil || c.engine.protocol == claudeProtocol {
			s.usage.record(time.Now(), lastCounts(c.LastInput()))
			if c.engine == nil && len(c.Context[len(c.Context)-1].Results) > 0 {
				s.usage.Partial = true
			}
		} else {
			if e, ok := ctx.Value(boardEventKey{}).(boardEvent); !ok || e.continuation {
				s.usage.record(time.Now(), engineCounts(c.engine.state).minus(before))
			}
		}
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
		if c.report != nil {
			b := replayBudget(r.Context, r.Note, r.Prompt, r.Results)
			c.report(Update{RequestStart: true, Budget: &b})
		}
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

// Steer promotes the entire pending group, preserving order. Only the
// provider's active request is interruptible, never a tool or the whole turn.
func (chat *Chat) Steer(text string) bool {
	chat.mu.Lock()
	if text != "" {
		chat.pending = append(chat.pending, text)
	}
	if len(chat.pending) == 0 {
		chat.mu.Unlock()
		return false
	}
	chat.urgent = true
	abort := chat.abortRequest
	if abort != nil {
		chat.interrupted = true
		chat.abortRequest = nil
	}
	chat.mu.Unlock()
	if abort != nil {
		abort()
		return true
	}
	return false
}

// Register for one request only. An explicit steer that arrived while the
// provider was starting must not have to wait for that response either.
func (chat *Chat) requestAbort(abort func()) bool {
	chat.mu.Lock()
	if abort == nil {
		interrupted := chat.interrupted
		chat.abortRequest = nil
		chat.interrupted = false
		chat.mu.Unlock()
		return interrupted
	}
	chat.abortRequest = abort
	urgent := chat.urgent
	if urgent {
		chat.interrupted = true
		chat.abortRequest = nil
	}
	chat.mu.Unlock()
	if urgent {
		abort()
	}
	return false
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
	if n == 0 || chat.interrupted {
		return ""
	}
	if n == 1 {
		chat.urgent = false
	}
	s := chat.pending[n-1]
	chat.pending = chat.pending[:n-1]
	return s
}
func (chat *Chat) takePending() []string {
	chat.mu.Lock()
	defer chat.mu.Unlock()
	q := chat.pending
	chat.urgent = false
	chat.pending = nil
	return q
}
func (chat *Chat) Next() string {
	chat.mu.Lock()
	defer chat.mu.Unlock()
	if len(chat.pending) == 0 {
		return ""
	}
	chat.urgent = false
	s := chat.pending[0]
	chat.pending = chat.pending[1:]
	return s
}
