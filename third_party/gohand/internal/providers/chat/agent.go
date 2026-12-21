package chat

import (
	"sync"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// SimpleAgent is a minimal Agent: tests use it, and the loop can embed or replace it. OnStream records every
// event and returns Cancel's error when set.
type SimpleAgent struct {
	Config      *Object
	Transcript  []any
	PromptText  string
	ToolSpecs   []any
	Session     string
	UA          string
	NoStreamOpt bool

	mu       sync.Mutex
	Sent     []*Object // every body passed to Sending
	Events   []StreamEvent
	Started  bool
	Abort    func()
	CancelOn error // returned by OnStream/CheckCancel when non-nil
}

// StreamEvent is one OnStream call.
type StreamEvent struct {
	Kind string
	Data *Object
}

func (a *SimpleAgent) Cfg() *Object {
	if a.Config == nil {
		a.Config = jsonx.NewObject()
	}
	return a.Config
}
func (a *SimpleAgent) Items() []any              { return a.Transcript }
func (a *SimpleAgent) Prompt() string            { return a.PromptText }
func (a *SimpleAgent) Tools() []any              { return a.ToolSpecs }
func (a *SimpleAgent) SessionID() string         { return a.Session }
func (a *SimpleAgent) UserAgent() string         { return a.UA }
func (a *SimpleAgent) NoStreamOptions() bool     { return a.NoStreamOpt }
func (a *SimpleAgent) SetNoStreamOptions(b bool) { a.NoStreamOpt = b }
func (a *SimpleAgent) Sending(body *Object, key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Sent = append(a.Sent, body)
}
func (a *SimpleAgent) OnStream(kind string, data *Object) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Events = append(a.Events, StreamEvent{kind, data})
	return a.CancelOn
}
func (a *SimpleAgent) CheckCancel() error { return a.CancelOn }
func (a *SimpleAgent) SetAbort(fn func()) {
	a.mu.Lock()
	a.Abort = fn
	a.mu.Unlock()
}
func (a *SimpleAgent) ResponseStarted() { a.Started = true }
