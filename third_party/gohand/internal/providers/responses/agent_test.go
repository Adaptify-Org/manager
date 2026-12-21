package responses

import (
	"io"
	"sync"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// fakeAgent is a minimal Agent for tests.
type fakeAgent struct {
	mu        sync.Mutex
	cfg       *jsonx.Object
	items     []any
	prompt    string
	tools     any
	steerable bool
	wsOff     bool
	cancelled bool
	sent      []*jsonx.Object
	events    []string
	fallbacks []string
	transport string
	started   bool
	abort     func()
	steer     func(string) bool
	accounted []*jsonx.Object
	resp      io.Closer
	onEvent   func(kind string, d *jsonx.Object)
}

func newAgent(cfg *jsonx.Object) *fakeAgent {
	return &fakeAgent{cfg: cfg, prompt: "PROMPT é", tools: []any{jsonx.Obj("type", "function", "name", "bash")}}
}

func (a *fakeAgent) Cfg() *jsonx.Object { return a.cfg }
func (a *fakeAgent) Items() []any       { return a.items }
func (a *fakeAgent) AppendItem(it any)  { a.items = append(a.items, it) }
func (a *fakeAgent) Prompt() string     { return a.prompt }
func (a *fakeAgent) Tools() any         { return a.tools }
func (a *fakeAgent) SessionID() string  { return "11111111-2222-3333-4444-555555555555" }
func (a *fakeAgent) UserAgent() string  { return "fake-agent/1" }
func (a *fakeAgent) Steerable() bool    { return a.steerable }
func (a *fakeAgent) WSOff() bool        { return a.wsOff }
func (a *fakeAgent) Cancelled() bool    { return a.cancelled }
func (a *fakeAgent) CheckCancel() error { return nil }
func (a *fakeAgent) Sending(b *jsonx.Object, f string) {
	a.mu.Lock()
	a.sent = append(a.sent, b)
	a.mu.Unlock()
}
func (a *fakeAgent) FallbackHTTP(m string) {
	a.mu.Lock()
	a.fallbacks = append(a.fallbacks, m)
	a.mu.Unlock()
}
func (a *fakeAgent) SetAbort(f func())            { a.mu.Lock(); a.abort = f; a.mu.Unlock() }
func (a *fakeAgent) SetLastTransport(s string)    { a.mu.Lock(); a.transport = s; a.mu.Unlock() }
func (a *fakeAgent) SetResponseStarted(b bool)    { a.mu.Lock(); a.started = b; a.mu.Unlock() }
func (a *fakeAgent) SetResp(c io.Closer)          { a.mu.Lock(); a.resp = c; a.mu.Unlock() }
func (a *fakeAgent) SetSteer(f func(string) bool) { a.mu.Lock(); a.steer = f; a.mu.Unlock() }
func (a *fakeAgent) OnStream(k string, d *jsonx.Object) {
	a.mu.Lock()
	a.events = append(a.events, k)
	a.mu.Unlock()
	if a.onEvent != nil {
		a.onEvent(k, d)
	}
}
func (a *fakeAgent) Account(r *jsonx.Object) {
	a.mu.Lock()
	a.accounted = append(a.accounted, r)
	a.mu.Unlock()
}
func (a *fakeAgent) getSteer() func(string) bool { a.mu.Lock(); defer a.mu.Unlock(); return a.steer }

func ioEOF() error { return io.EOF }
