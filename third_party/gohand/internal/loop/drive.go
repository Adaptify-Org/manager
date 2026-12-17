package loop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/hooks"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
)

// Drive is `gohand drive <plan.json>`: it runs the interactive entry points of the Agent (observer, hooks, inbox,
// steering, switch_api, tools gate, sync, session lock, submit, interrupted...) from a JSON plan, the way an
// interface (ui.py / control.py in the oracle) does, and writes log/drive.json. parity/diff/drive.py is the Python
// twin driving the oracle's Agent from the same plan. Plan: {"ops": [{"op": ..., ...}]}.
func Drive(planPath string) int {
	raw, err := os.ReadFile(planPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	plan, err := jsonx.UnmarshalBytes(raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	po, _ := plan.(*jsonx.Object)
	ops, _ := get(po, "ops").([]any)
	root := SessionDir()
	if len(ops) > 0 {
		if first, _ := ops[0].(*jsonx.Object); first != nil && str(get(first, "op")) == "main" {
			return runMain(first)
		}
	}
	a, err := NewAgent(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	d := &driver{a: a, root: root, events: []any{}, steerCalls: []any{}}
	results := []any{}
	for _, o := range ops {
		op, _ := o.(*jsonx.Object)
		results = append(results, d.run(op))
	}
	d.wg.Wait()
	out := obj("results", results, "events", d.events, "steer_calls", d.steerCalls)
	_ = os.MkdirAll(filepath.Join(root, "log"), 0o777)
	if _, err := writeJSON(filepath.Join(root, "log", "drive.json"), out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// runMain is the plan's `main` op: the headless runtime with an interface that types into it (see run_main in
// parity/diff/drive.py): Steerable is set and each of `messages` ({text, delay}) is sent in order once a steerable
// call is running, `delay` seconds later.
func runMain(op *jsonx.Object) int {
	msgs, _ := get(op, "messages").([]any)
	return MainWith(func(a *Agent) {
		a.Steerable = truthy(get(op, "steerable"))
		go func() {
			for _, m := range msgs {
				mo, _ := m.(*jsonx.Object)
				for !a.SteerReady() {
					time.Sleep(2 * time.Millisecond)
				}
				if d := get(mo, "delay"); d != nil {
					f, _ := pyx.Float(d)
					time.Sleep(time.Duration(f * float64(time.Second)))
				}
				a.QueueMessage(str(get(mo, "text")), nil)
			}
		}()
	})
}

type driver struct {
	a          *Agent
	root       string
	events     []any
	steerCalls []any
	wg         sync.WaitGroup
	mu         sync.Mutex
}

// errRecord is the plan's err(): the exception's class name and message.
func errRecord(e error) (string, string) {
	var ve *ValueError
	var sb *SessionBusy
	var ca *Cancelled
	var pe *pyx.Error
	switch {
	case errors.As(e, &ve):
		return "ValueError", ve.Msg
	case errors.As(e, &sb):
		return "SessionBusy", sb.Msg
	case errors.As(e, &ca):
		return "Cancelled", ""
	case errors.As(e, &pe):
		return pe.Type, pe.Msg
	}
	return pyClassName(e), e.Error()
}

func setErr(res *jsonx.Object, e error) {
	n, m := errRecord(e)
	res.Set("error", n)
	res.Set("message", m)
}

func (d *driver) after(ms int64, f func()) {
	d.wg.Add(1)
	time.AfterFunc(time.Duration(ms)*time.Millisecond, func() { defer d.wg.Done(); f() })
}

func listOf(v any) []any {
	l, _ := v.([]any)
	return l
}

func (d *driver) workdir() string {
	if w := get(d.a.cfg, "workdir"); truthy(w) {
		return str(w)
	}
	return "/app"
}

func (d *driver) run(op *jsonx.Object) (res *jsonx.Object) {
	name := str(get(op, "op"))
	res = obj("op", name)
	a := d.a
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				setErr(res, e)
				return
			}
			setErr(res, fmt.Errorf("%v", r))
		}
	}()
	ms := func(k string) int64 { n, _ := asInt(get(op, k)); return n }
	switch name {
	case "start":
		res.Set("resumed", a.Start())
	case "hooks":
		pre, post := hooks.Attach(d.root, d.workdir())
		a.SetBashHooks(pre, post)
	case "observe":
		if v := get(op, "on"); v == nil || truthy(v) {
			a.SetObserver(func(kind string, data *jsonx.Object) {
				rec := jsonx.NewObject()
				data.Each(func(k string, v any) bool {
					if k == "retry_at" { // wall-clock reading inside observer data
						return true
					}
					if _, isF := v.(float64); k == "wait_s" && isF && kind == "retry" &&
						(get(data, "layer") == "request" || get(data, "layer") == "stream") {
						v = "<jittered>" // retry_delay() is random (ALLOWLIST A-013)
					}
					rec.Set(k, v)
					return true
				})
				d.mu.Lock()
				d.events = append(d.events, obj("kind", kind, "data", rec))
				d.mu.Unlock()
			})
		} else {
			a.SetObserver(nil)
		}
	case "observe_raises":
		a.SetObserver(func(string, *jsonx.Object) { panic("display failed") })
	case "gate":
		g := NewGate()
		a.SetToolsGate(g)
		if truthy(get(op, "closed")) {
			// never set: commands wait for it until the turn is cancelled
		} else if get(op, "after_ms") == nil {
			g.Set()
		} else {
			d.after(ms("after_ms"), g.Set)
		}
	case "no_gate":
		a.SetToolsGate(nil)
	case "steer":
		if v := get(op, "on"); v == nil || truthy(v) {
			a.setSteer(func(text string) bool { d.steerCalls = append(d.steerCalls, text); return true })
		} else {
			a.setSteer(nil)
		}
	case "queue":
		a.QueueMessage(str(get(op, "text")), listOf(get(op, "images")))
	case "unqueue":
		res.Set("removed", a.Unqueue(str(get(op, "text"))))
	case "take_pending":
		limit := -1
		if v := get(op, "limit"); v != nil {
			n, _ := asInt(v)
			limit = int(n)
		}
		taken := []any{}
		for _, q := range a.takePending(limit) {
			taken = append(taken, []any{q.text, q.imagesList()})
		}
		res.Set("taken", taken)
	case "take_inbox":
		taken := []any{}
		for _, t := range a.TakeInbox() {
			taken = append(taken, t)
		}
		res.Set("taken", taken)
	case "steered":
		a.steered(listOf(get(op, "texts")))
	case "submit":
		clear := true
		if v := get(op, "clear_cancel"); v != nil {
			clear = truthy(v)
		}
		status, summary, err := a.Submit(str(get(op, "text")), listOf(get(op, "images")), clear, nil)
		if err != nil {
			var ca *Cancelled
			var sb *SessionBusy
			if !errors.As(err, &ca) && !errors.As(err, &sb) {
				panic(err)
			}
			setErr(res, err)
		} else {
			res.Set("status", status)
			res.Set("summary", summary)
		}
	case "queue_after": // a message typed while a turn runs
		text, imgs := str(get(op, "text")), listOf(get(op, "images"))
		d.after(ms("ms"), func() { a.QueueMessage(text, imgs) })
	case "cancel_after":
		d.after(ms("ms"), a.Cancel)
	case "cancel":
		a.Cancel()
	case "interrupted":
		a.Interrupted()
	case "switch_api":
		var settings *jsonx.Object
		if s, ok := get(op, "settings").(*jsonx.Object); ok {
			settings = s
		}
		if err := a.SwitchAPI(str(get(op, "model")), str(get(op, "provider")), settings); err != nil {
			setErr(res, err)
		}
	case "add_user_context":
		if err := a.AddUserContext(str(get(op, "text"))); err != nil {
			setErr(res, err)
		}
	case "sync":
		res.Set("synced", a.Sync())
	case "lock_conflict":
		unlock, err := a.sessionLock()
		if err != nil {
			setErr(res, err)
			break
		}
		func() {
			defer unlock()
			other, err := NewAgent(d.root)
			if err != nil {
				panic(err)
			}
			if err := other.AddUserContext("must not be written"); err != nil {
				setErr(res, err)
			} else {
				res.Set("other", "ran")
			}
			if _, _, err := other.Submit("must not run", nil, true, nil); err != nil {
				e := jsonx.NewObject()
				setErr(e, err)
				res.Set("submit", e)
			}
		}()
	case "other_process", "edit_transcript":
		raw := indentedItems(get(op, "items"))
		if err := os.WriteFile(filepath.Join(d.root, "transcript.json"), raw, 0o666); err != nil {
			panic(err)
		}
		if name == "other_process" {
			mp := filepath.Join(d.root, ".state", "meta.json")
			m, err := readJSON(mp, jsonx.NewObject())
			if err != nil {
				panic(err)
			}
			mo, _ := m.(*jsonx.Object)
			mo.Set("transcript_sha", sha(raw))
			if _, err := writeJSON(mp, mo); err != nil {
				panic(err)
			}
		}
	case "post_turn":
		payload := obj("session", filepath.Base(d.root), "cwd", d.workdir())
		if p, ok := get(op, "payload").(*jsonx.Object); ok {
			p.Each(func(k string, v any) bool { payload.Set(k, v); return true })
		}
		hooks.RunEvent("post_turn", payload, d.workdir(), false)
	case "finish":
		status, summary := "done", ""
		if v := get(op, "status"); v != nil {
			status = str(v)
		}
		if v := get(op, "summary"); v != nil {
			summary = str(v)
		}
		a.finish(status, summary)
	case "sleep":
		time.Sleep(time.Duration(ms("ms")) * time.Millisecond)
	case "state":
		notes := []any{}
		for _, n := range a.notes {
			notes = append(notes, n)
		}
		inbox := []any{}
		for _, q := range a.takePending(-1) {
			inbox = append(inbox, []any{q.text, q.imagesList()})
			a.inbox = append(a.inbox, q)
		}
		res.Set("items", int64(len(a.items)))
		res.Set("notes", notes)
		res.Set("provider", a.provider.Name())
		res.Set("model", get(a.cfg, "model"))
		res.Set("inbox", inbox)
		res.Set("edited_pending", a.editedPending)
		if keys := listOf(get(op, "cfg_keys")); len(keys) > 0 {
			c := jsonx.NewObject()
			for _, k := range keys {
				c.Set(str(k), get(a.cfg, str(k)))
			}
			res.Set("cfg", c)
		}
	default:
		fmt.Fprintln(os.Stderr, "unknown op "+name)
		os.Exit(1)
	}
	return res
}

// indentedItems is (json.dumps({"items": items}, indent=1, ensure_ascii=False) + "\n").encode().
func indentedItems(items any) []byte {
	return []byte(jsonx.MustMarshal(obj("items", items), jsonx.Indent1) + "\n")
}
