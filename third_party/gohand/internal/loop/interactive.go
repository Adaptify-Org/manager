package loop

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
)

// The interactive half of class Agent (observer, inbox, steering, switch_api, sync, submit...). The headless runtime
// never calls most of it; cmd/gohand reaches it through `gohand drive` (drive.go), the same calls an interface
// (ui.py, control.py) makes on the oracle's Agent.

// queued is one inbox entry: a message paired with its image parts.
type queued struct {
	text   string
	images []any
}

func (q queued) imagesList() []any {
	if q.images == nil {
		return []any{}
	}
	return q.images
}

// Gate is a threading.Event: tools_gate is set once the files' snapshot is taken.
type Gate struct {
	once sync.Once
	ch   chan struct{}
}

func NewGate() *Gate { return &Gate{ch: make(chan struct{})} }

// Set releases every waiter.
func (g *Gate) Set() { g.once.Do(func() { close(g.ch) }) }

// Wait is Event.wait(timeout): whether the gate is set.
func (g *Gate) Wait(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-g.ch:
		return true
	case <-t.C:
		return false
	}
}

// SetObserver installs the display callback (Agent.observer); nil removes it.
func (a *Agent) SetObserver(f func(kind string, data *jsonx.Object)) { a.observer = f }

// SetToolsGate is `agent.tools_gate = gate`; nil removes it.
func (a *Agent) SetToolsGate(g *Gate) { a.toolsGate = g }

// SetBashHooks is agent.pre_bash_hook / post_bash_hook.
func (a *Agent) SetBashHooks(pre func(string) string, post func(string, int, float64)) {
	a.preBashHook, a.postBashHook = pre, post
}

// observe is Agent.observe(kind, **data): a display problem must never stop the agent.
func (a *Agent) observe(kind string, kv ...any) {
	if a.observer == nil {
		return
	}
	data := jsonx.NewObject()
	for i := 0; i+1 < len(kv); i += 2 {
		data.Set(kv[i].(string), kv[i+1])
	}
	defer func() { _ = recover() }()
	a.observer(kind, data)
}

// QueueMessage is queue_message(): keep a whole message for the next call. Only text-only messages use the live
// steering transport (SteerLive, the sender the Responses provider installs while a steerable call runs).
func (a *Agent) QueueMessage(text string, images []any) {
	a.inboxMu.Lock()
	a.inbox = append(a.inbox, queued{text, append([]any(nil), images...)})
	// Do not let a later text steer overtake an image waiting for the next call.
	hasImages := false
	for _, q := range a.inbox {
		if len(q.images) > 0 {
			hasImages = true
		}
	}
	a.inboxMu.Unlock()
	if !hasImages {
		a.SteerLive(text)
	}
}

// steered is Agent.steered(): messages the running response took in mid-turn, out of the inbox and into the
// journal where they went in. This is where steering enters the loop: whoever delivers a message into a live call
// (the Responses WebSocket transport) reports it here, through resp["_steered"] in runTurn.
func (a *Agent) steered(texts []any) {
	a.inboxMu.Lock()
	for _, t := range texts {
		for i, q := range a.inbox {
			if q.text == str(t) && len(q.images) == 0 {
				a.inbox = append(a.inbox[:i:i], a.inbox[i+1:]...)
				break
			}
		}
	}
	a.inboxMu.Unlock()
	for _, t := range texts {
		a.journal("user", "text", t, "queued", true, "steered", true)
		a.observe("delivered", "text", t, "steered", true)
	}
}

// Unqueue is unqueue(): take back the latest matching message, unless the live transport may already have it.
func (a *Agent) Unqueue(text string) bool {
	a.inboxMu.Lock()
	defer a.inboxMu.Unlock()
	for i := len(a.inbox) - 1; i >= 0; i-- {
		q := a.inbox[i]
		if q.text == text {
			if a.SteerReady() && len(q.images) == 0 {
				return false
			}
			a.inbox = append(a.inbox[:i:i], a.inbox[i+1:]...)
			return true
		}
	}
	return false
}

// takePending is take_pending(limit): queued messages with their image parts, in delivery order. limit < 0 is None.
func (a *Agent) takePending(limit int) []queued {
	a.inboxMu.Lock()
	defer a.inboxMu.Unlock()
	n := len(a.inbox)
	if limit >= 0 && limit < n {
		n = limit
	}
	taken := append([]queued(nil), a.inbox[:n]...)
	a.inbox = append([]queued(nil), a.inbox[n:]...)
	return taken
}

// TakeInbox is take_inbox(): the terminal interface's text-only inbox.
func (a *Agent) TakeInbox() []string {
	out := []string{}
	for _, q := range a.takePending(-1) {
		out = append(out, q.text)
	}
	return out
}

// SwitchAPI is switch_api(): interactive, between turns, move the session to another API. transcript.json is
// converted to that API's format, earlier reasoning is left out, and the model is told.
func (a *Agent) SwitchAPI(model, provider string, settings *jsonx.Object) error {
	a.loadTranscriptIfEdited("between turns")
	old := a.provider.Name()
	items, ok := Convert(a.items, old, provider)
	if !ok {
		return &ValueError{"a session cannot move from " + old + " to " + provider + "; start a new one with /new"}
	}
	before, previous := len(a.items), get(a.cfg, "model")
	a.items = items
	a.cfg.Set("model", model)
	a.cfg.Set("provider", provider)
	if settings != nil {
		settings.Each(func(k string, v any) bool { a.cfg.Set(k, v); return true })
	}
	a.provider.Close()
	p, err := GetProvider(provider)
	if err != nil {
		return err
	}
	a.provider = p
	a.loadPrompt() // the image note names the new format
	a.reqEnds = nil
	a.editedPending = false
	if before > 0 {
		name := provider
		if n, ok := FormatNames[provider]; ok {
			name = n
		}
		a.notes = append(a.notes, "[harness] the person switched the model from "+pyx.Str(previous)+" to "+model+". "+
			filepath.Join(a.h, "transcript.json")+" was converted to the "+name+
			" API format; earlier reasoning could not be carried over.")
		a.journal("api_switch", "model", model, "before", old, "after", provider, "items_before", int64(before),
			"items_after", int64(len(items)))
		a.saveTranscript(true)
		a.saveMeta()
	}
	return nil
}

// Sync is sync(): between turns, take up what another Freehand process did with this session since this one last
// saved it. Its saved transcript's hash is in meta.json; a person's edit of transcript.json leaves meta.json as it
// was and is taken up as an edit instead.
func (a *Agent) Sync() bool {
	disk, err := readJSON(filepath.Join(a.stateDir, "meta.json"), nil)
	if err != nil {
		panic(err)
	}
	var theirs string
	if o, ok := disk.(*jsonx.Object); ok {
		if v, ok := get(o, "transcript_sha").(string); ok {
			theirs = v
		}
	}
	if theirs == "" || theirs == a.transcriptSha {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(a.h, "transcript.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return false
		}
		panic(err)
	}
	if sha(raw) != theirs {
		return false
	}
	a.loadState()
	a.contextEst = nil
	return true
}

// Start is start(): load state, config and prompt; whether an earlier run of this session was resumed.
func (a *Agent) Start() bool { return a.start() }

// AddUserContext is add_user_context(): something the person shares without asking for a turn (e.g. `!command`).
// SessionBusy while another Freehand process runs a turn of this session.
func (a *Agent) AddUserContext(text string) error {
	unlock, err := a.sessionLock()
	if err != nil {
		return err
	}
	defer unlock()
	// Unlocked, this save could land inside another process's turn and replace what that turn had written.
	a.Sync()
	a.loadTranscriptIfEdited("between turns")
	a.items = append(a.items, a.provider.User([]any{obj("type", "input_text", "text", text)}))
	a.journal("user", "text", text, "context_only", true)
	a.saveTranscript(true)
	return nil
}

// Submit is submit(): add the person's message (and any images) and run one turn. A turn the person stops is
// tidied here (onCancel, by default interrupted()) before the Cancelled error goes on to the caller.
func (a *Agent) Submit(text string, images []any, clearCancel bool, onCancel func()) (status, summary string, err error) {
	unlock, lerr := a.sessionLock()
	if lerr != nil {
		return "", "", lerr
	}
	defer unlock()
	err = func() error {
		a.Sync() // first, so that a stop before the turn began tidies the session as it is
		if clearCancel {
			a.resetCancel()
		}
		if e := a.checkCancel(); e != nil {
			return e
		}
		a.loadTranscriptIfEdited("between turns") // e.g. edited by the person with /context
		a.flushNotes()
		a.items = append(a.items, a.provider.User(append([]any{obj("type", "input_text", "text", text)}, images...)))
		if a.host != nil {
			a.host.request = a.items[len(a.items)-1]
			a.host.archive = append(a.host.archive, a.host.request)
		}
		a.journal("user", "text", text, "images", int64(len(images)))
		a.meta.Set("status", "running")
		a.saveTranscript(true)
		var e error
		status, summary, e = a.runTurn(true)
		return e
	}()
	if err != nil {
		var c *Cancelled
		if errors.As(err, &c) {
			// Saved while the lock is still held: once it is free another process may start a turn.
			if onCancel != nil {
				onCancel()
			} else {
				a.Interrupted()
			}
		}
		return "", "", err
	}
	if status == "replied" || status == "done" {
		a.meta.Set("status", "idle")
		a.meta.Set("finish_summary", nil)
	} else {
		a.meta.Set("status", status)
		a.meta.Set("finish_summary", summary)
	}
	if status == "error" {
		a.journal("turn_end", "status", status, "summary", summary)
	}
	a.saveMeta()
	return status, summary, nil
}

// Interrupted is interrupted(): the person stopped the turn. Close tool calls left without a result so the
// transcript stays valid.
func (a *Agent) Interrupted() {
	for _, id := range a.provider.OpenCalls(a.items) {
		a.items = append(a.items, a.provider.ToolResult(id, "[interrupted by the user before this finished]"))
	}
	a.notes = append(a.notes, "[harness] the user interrupted your previous turn.")
	a.journal("interrupt")
	a.meta.Set("status", "idle")
	a.resetCancel()
	a.saveTranscript(true)
	a.saveMeta()
}
