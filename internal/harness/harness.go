// Package harness runs a conversation one model decision at a time.
// Satisfies: S2.7.6.
package harness

import (
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
)

// Harness belongs to one conversation. Use it serially. The host supplies
// only granted tools; the model sees names, never executable functions.
type Harness struct {
	Model      Model
	Context    Context
	Tools      Tools
	Signals    Signals
	Boundaries Boundaries

	last Tokens // most recent committed model input, not a running total
	fold fold   // active view of Context; original exchanges remain available
}

type Model func(context.Context, Request) (Decision, error)
type Context []Exchange
type Tools map[string]func(context.Context, string) (string, error)
type Signals func() []string

type Boundaries struct {
	TranscriptDir string          // trusted sandbox root, not the user checkout
	AllowCompact  bool            // permit reversible edits independently of token measurements
	MaxToolCalls  int             // per turn; zero permits answers only
	Allow         func(Call) bool // optional additional check just before execution
}

type Exchange struct {
	BoardEvent bool     `json:"board_event,omitempty"`
	Prompt     string   `json:"prompt"`
	Answer     string   `json:"answer"`
	Results    []Result `json:"results,omitempty"` // ordered observations, never grants or actions to repeat
}
type Call struct {
	Name, Input string
	Description string `json:",omitempty"`
	Progress    string `json:",omitempty"` // public assistant text accompanying this call
	ID          string // opaque correlation ID, not a grant
}
type Result struct {
	Call   Call
	Output string
}

// Results are untrusted observations from this turn, not user instructions.
type Request struct {
	Context Context
	Note    string // earlier assistant note, not a user message
	Prompt  string
	Results []Result
	Tools   []string
	Signals []string
}

// A decision ends the turn with Answer, or continues it with one tool call.
// A call may carry a public progress update, never a final answer.
type Decision struct {
	Tokens Tokens
	Answer string
	Call   *Call
}

var (
	ErrInvalid = errors.New("invalid model decision")
	ErrDenied  = errors.New("tool denied")
	ErrLimit   = errors.New("tool call limit reached")
)

// Turn keeps only successful exchanges. A failure does not undo external
// effects of tools already executed; the loop never retries them on its own.
func (h *Harness) Turn(ctx context.Context, prompt string) (string, error) {
	last := h.last
	_, collision := h.Tools[CompactTool]
	if h.Model == nil || h.Boundaries.MaxToolCalls < 0 || strings.TrimSpace(prompt) == "" || collision || h.fold.through > len(h.Context) {
		return "", errors.New("invalid harness or prompt")
	}
	pending := h.fold
	compacted := false
	var results []Result
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		view := pending.view(h.Context)
		canFold := h.Boundaries.AllowCompact && len(view.Context) > 1 && !compacted
		req := Request{Context: view.Context, Note: view.Note, Prompt: prompt, Results: slices.Clone(results)}
		if len(results) < h.Boundaries.MaxToolCalls {
			req.Tools = slices.Sorted(maps.Keys(h.Tools))
			if canFold {
				req.Tools = append(req.Tools, CompactTool)
			}
		}
		if h.Signals != nil {
			req.Signals = slices.Clone(h.Signals())
		}
		if last.Input > 0 {
			req.Signals = append(req.Signals, last.String())
		}
		next, err := h.Model(ctx, req)
		if err != nil {
			return "", err
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		last = next.Tokens
		if next.Call == nil {
			if strings.TrimSpace(next.Answer) == "" {
				return "", ErrInvalid
			}
			h.fold = pending
			h.last = last
			// The fold is already represented by the working note. Replaying
			// the edit itself would repeat old summaries even after restore.
			results = slices.DeleteFunc(results, func(r Result) bool { return r.Call.Name == CompactTool })
			if len(results) == 0 {
				results = nil
			}
			h.Context = append(h.Context, Exchange{Prompt: prompt, Answer: next.Answer, Results: results})
			return next.Answer, nil
		}
		call := *next.Call
		if next.Answer != "" || strings.TrimSpace(call.Name) == "" {
			return "", ErrInvalid
		}
		if len(results) >= h.Boundaries.MaxToolCalls {
			return "", ErrLimit
		}
		tool := h.Tools[call.Name]
		if call.Name == CompactTool && canFold {
			compacted = true
			tool = func(_ context.Context, input string) (string, error) { return pending.compact(h.Context, input) }
		}
		if tool == nil || h.Boundaries.Allow != nil && !h.Boundaries.Allow(call) {
			return "", ErrDenied
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		var file transcriptFile
		if h.Boundaries.AllowCompact && h.Boundaries.TranscriptDir != "" && call.Name == "shell" {
			file, err = saveTranscript(h.Boundaries.TranscriptDir, pending.view(h.Context))
			if err != nil {
				return "", err
			}
		}
		output, err := tool(ctx, call.Input)
		if file.path != "" {
			if err == nil {
				output += file.loadTranscriptIfEdited(&pending, h.Context)
			}
			_ = os.Remove(file.path)
		}
		if err != nil {
			return "", err
		}
		results = append(results, Result{call, output})
	}
}
