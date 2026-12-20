// Package responses is the OpenAI Responses API provider (also the ChatGPT sign-in route): the transcript is the
// `input` item list. It ports class Responses of providers.py with its SSE reading, stall watch, and WebSocket
// steering. Transcript items are *jsonx.Object values.
package responses

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/providers/common"
	"github.com/SARTHAK2511/GoHand/internal/wsclient"
)

const (
	Name        = common.RESPONSES
	APIBase     = "https://api.openai.com/v1"
	APIKeyEnv   = "OPENAI_API_KEY"
	ImagePart   = "an input_image part"
	imageRemove = common.ImageRemoved
)

// Agent is what the provider needs from the loop (the Python agent's attributes and methods it touches).
type Agent interface {
	Cfg() *jsonx.Object
	Items() []any
	AppendItem(it any)
	Prompt() string
	Tools() any
	SessionID() string // agent.meta["session_id"]
	UserAgent() string
	Steerable() bool // agent.steerable: an interface someone types into
	WSOff() bool     // agent._ws_off
	Cancelled() bool // agent._cancel.is_set()
	CheckCancel() error
	Sending(body *jsonx.Object, field string)
	FallbackHTTP(msg string)
	SetAbort(f func()) // agent._set_abort (nil clears)
	SetLastTransport(string)
	SetResponseStarted(bool)
	SetResp(c io.Closer) // agent._resp (nil clears)
	SetSteer(f func(text string) bool)
	OnStream(kind string, d *jsonx.Object)
	Account(resp *jsonx.Object)
}

// Responses is the provider (stateless).
type Responses struct{}

func obj(kv ...any) *jsonx.Object { return jsonx.Obj(kv...) }

func (Responses) User(parts []any) *jsonx.Object {
	return obj("type", "message", "role", "user", "content", parts)
}

func (Responses) Note(text string) *jsonx.Object {
	return obj("type", "message", "role", "developer", "content", []any{obj("type", "input_text", "text", text)})
}

func (r Responses) AddNote(a Agent, text string) { a.AppendItem(r.Note(text)) }

func (Responses) ToolResult(callID any, output string) *jsonx.Object {
	return obj("type", "function_call_output", "call_id", callID, "output", output)
}

func typ(it any) string { o, _ := it.(*jsonx.Object); return common.Str(common.Get(o, "type")) }

// eq is Python == between two decoded JSON scalars (call IDs).
func eq(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case string:
		y, ok := b.(string)
		return ok && x == y
	}
	return fmt.Sprintf("%T:%v", a, a) == fmt.Sprintf("%T:%v", b, b)
}

func key(v any) string { return fmt.Sprintf("%T:%v", v, v) }

// PairCalls gives every call without a result an output right after the run of calls and outputs it belongs to.
func (Responses) PairCalls(items *[]any, text string) int {
	have := map[string]bool{}
	for _, it := range *items {
		if typ(it) == "function_call_output" {
			have[key(common.Get(it.(*jsonx.Object), "call_id"))] = true
		}
	}
	var out []any
	var pending []any
	added := 0
	flush := func() {
		for _, c := range pending {
			out = append(out, obj("type", "function_call_output", "call_id", c, "output", text))
		}
		added += len(pending)
		pending = nil
	}
	for _, it := range append(append([]any(nil), *items...), nil) {
		t := ""
		if it != nil {
			t = typ(it)
		}
		if len(pending) > 0 && t != "function_call" && t != "function_call_output" {
			flush()
		}
		if it != nil {
			out = append(out, it)
		}
		if t == "function_call" && !have[key(common.Get(it.(*jsonx.Object), "call_id"))] {
			pending = append(pending, common.Get(it.(*jsonx.Object), "call_id"))
		}
	}
	*items = out
	return added
}

// Digest returns (items to append, tool calls, reply text) from a normalized response.
func (Responses) Digest(resp *jsonx.Object, keepReasoning bool) (kept []any, calls []any, text string) {
	kept = []any{}
	output, _ := common.Get(resp, "output").([]any)
	for _, x := range output {
		it := x.(*jsonx.Object)
		switch typ(it) {
		case "reasoning":
			if keepReasoning && common.Truthy(common.Get(it, "encrypted_content")) {
				kept = append(kept, pick(it, "type", "id", "summary", "encrypted_content", "content"))
			}
		case "message":
			if common.Get(it, "role") == "user" { // steered in mid-turn
				kept = append(kept, it)
				break
			}
			role := any("assistant")
			if v, ok := it.Get("role"); ok {
				role = v
			}
			content := any([]any{})
			if v, ok := it.Get("content"); ok {
				content = v
			}
			kept = append(kept, obj("type", "message", "role", role, "id", common.Get(it, "id"), "content", content))
			text += common.Text(common.Get(it, "content"))
		case "function_call":
			kept = append(kept, pick(it, "type", "id", "call_id", "name", "arguments"))
		default:
			kept = append(kept, it)
		}
	}
	calls = []any{}
	for _, x := range output {
		it := x.(*jsonx.Object)
		if typ(it) == "function_call" {
			args := common.Get(it, "arguments")
			if !common.Truthy(args) {
				args = "{}"
			}
			calls = append(calls, obj("call_id", common.Get(it, "call_id"), "name", common.Get(it, "name"), "arguments", args))
		}
	}
	return
}

func pick(it *jsonx.Object, keys ...string) *jsonx.Object {
	o := jsonx.NewObject()
	for _, k := range keys {
		if v, ok := it.Get(k); ok {
			o.Set(k, v)
		}
	}
	return o
}

// OpenCalls: call IDs that have no result yet.
func (Responses) OpenCalls(items []any) []any {
	answered := map[string]bool{}
	for _, it := range items {
		if typ(it) == "function_call_output" {
			answered[key(common.Get(it.(*jsonx.Object), "call_id"))] = true
		}
	}
	out := []any{}
	for _, it := range items {
		if typ(it) == "function_call" {
			if id := common.Get(it.(*jsonx.Object), "call_id"); !answered[key(id)] {
				out = append(out, id)
			}
		}
	}
	return out
}

// StripImages replaces every input_image part by a note, in place; returns the count.
func (Responses) StripImages(items []any) int {
	removed := 0
	for _, x := range items {
		it, ok := x.(*jsonx.Object)
		if !ok {
			continue
		}
		content, ok := common.Get(it, "content").([]any)
		if !ok {
			continue
		}
		kept := make([]any, 0, len(content))
		for _, p := range content {
			if po, ok := p.(*jsonx.Object); ok && common.Get(po, "type") == "input_image" {
				removed++
				kept = append(kept, obj("type", "input_text", "text", imageRemove))
			} else {
				kept = append(kept, p)
			}
		}
		it.Set("content", kept)
	}
	return removed
}

// StripReasoning drops reasoning items in place; returns the count.
func (Responses) StripReasoning(items *[]any) int {
	kept := make([]any, 0, len(*items))
	for _, it := range *items {
		if typ(it) != "reasoning" {
			kept = append(kept, it)
		}
	}
	removed := len(*items) - len(kept)
	*items = kept
	return removed
}

var unsentID = map[string]bool{"message": true, "reasoning": true, "function_call": true}

// Sendable is what of the transcript can go out: a reasoning item without encrypted content stays home.
func (Responses) Sendable(items []any) []any {
	out := make([]any, 0, len(items))
	for _, it := range items {
		if o, ok := it.(*jsonx.Object); ok && typ(o) == "reasoning" && !common.Truthy(common.Get(o, "encrypted_content")) {
			continue
		}
		out = append(out, it)
	}
	return out
}

// Body builds the request body; plan is true for the ChatGPT sign-in route.
func (r Responses) Body(a Agent, plan bool) (*jsonx.Object, error) {
	cfg := a.Cfg()
	var items []any
	for _, it := range r.Sendable(a.Items()) {
		o, ok := it.(*jsonx.Object)
		if ok && unsentID[typ(o)] {
			if _, has := o.Get("id"); has {
				c := common.Copy(o)
				c.Delete("id")
				items = append(items, c)
				continue
			}
		}
		items = append(items, it)
	}
	if items == nil {
		items = []any{}
	}
	effort := common.Get(cfg, "reasoning_effort")
	if !common.Truthy(effort) {
		effort = "medium"
	}
	model, ok := cfg.Get("model")
	if !ok {
		return nil, errors.New("KeyError: 'model'")
	}
	ptc := true
	if v, ok := cfg.Get("parallel_tool_calls"); ok {
		ptc = common.Truthy(v)
	}
	stream := true
	if v, ok := cfg.Get("stream"); ok {
		stream = common.Truthy(v)
	}
	reasoning := obj("effort", effort)
	body := obj(
		"model", common.Deployment(model, common.Get(cfg, "accounts")),
		"instructions", a.Prompt(), "input", items, "tools", a.Tools(),
		"parallel_tool_calls", ptc,
		"reasoning", reasoning,
		"store", false, "include", []any{"reasoning.encrypted_content"},
		"stream", stream || plan,
	)
	if v := common.Get(cfg, "service_tier"); v != nil {
		body.Set("service_tier", v)
	}
	if v := common.Get(cfg, "reasoning_summary"); common.Truthy(v) {
		reasoning.Set("summary", v)
	}
	pck := true
	if v, ok := cfg.Get("prompt_cache_key"); ok {
		pck = common.Truthy(v)
	}
	if pck {
		body.Set("prompt_cache_key", a.SessionID())
	}
	if v := common.Get(cfg, "max_output_tokens"); common.Truthy(v) && !plan {
		n, ok := common.PyInt(v)
		if !ok {
			return nil, errors.New("ValueError: invalid max_output_tokens")
		}
		body.Set("max_output_tokens", n)
	}
	return body, nil
}

// pyUUID is str(uuid.UUID(s)).
func pyUUID(s string) (string, error) {
	h := strings.ToLower(s)
	h = strings.NewReplacer("urn:", "", "uuid:", "", "{", "", "}", "", "-", "").Replace(h)
	if len(h) != 32 {
		return "", errors.New("ValueError: badly formed hexadecimal UUID string")
	}
	for _, c := range h {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return "", errors.New("ValueError: badly formed hexadecimal UUID string")
		}
	}
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

// Send makes one model call: the normalized response, or an error. kind "chatgpt" is the sign-in route.
func (r Responses) Send(a Agent, token string, kind string) (*jsonx.Object, error) {
	cfg := a.Cfg()
	body, err := r.Body(a, kind == "chatgpt")
	if err != nil {
		return nil, err
	}
	headers := [][2]string{{"Content-Type", "application/json"}}
	if token != "" {
		headers = append(headers, [2]string{"Authorization", "Bearer " + token})
	}
	pck := true
	if v, ok := cfg.Get("prompt_cache_key"); ok {
		pck = common.Truthy(v)
	}
	if pck {
		u, err := pyUUID(a.SessionID())
		if err != nil {
			return nil, err
		}
		headers = append(headers, [2]string{"session_id", u})
	} else if id, ok := common.Get(cfg, "manager_session_id").(string); ok && common.Truthy(common.Get(cfg, "manager")) {
		headers = append(headers, [2]string{"X-Session-ID", id})
	}
	base, _ := cfg.Get("api_base")
	url := strings.TrimRight(common.PyStr(base), "/") + "/responses"
	a.Sending(body, "input")
	if r.Steerable(a) {
		res, err := r.sendWS(a, url, headers, body)
		if err == nil {
			return res, nil
		}
		var he *wsclient.HandshakeError
		switch {
		case errors.As(err, &he):
			if he.Status == 401 || he.Status == 429 || he.Status >= 500 {
				return nil, &common.HTTPStatusError{Status: he.Status, Body: he.Body, RetryAfter: common.RetryAfterMap(he.Headers)}
			}
			a.FallbackHTTP(fmt.Sprintf("WebSocket mode refused (HTTP %d).", he.Status))
		case isOSLike(err):
			if cerr := a.CheckCancel(); cerr != nil {
				return nil, cerr
			}
			a.FallbackHTTP(fmt.Sprintf("WebSocket connection failed (%s).", err))
		default:
			return nil, err
		}
	}
	a.SetLastTransport("http")
	a.SetResponseStarted(false)
	out, err := post(a, url, headers, body, func(lines common.LineIter) (*jsonx.Object, error) {
		return common.ReadStream(lines, a.OnStream)
	})
	if err != nil {
		return nil, err
	}
	return common.CheckJSONReply(out, func(d *jsonx.Object) bool {
		st := common.Get(d, "status")
		if st != "completed" && st != "incomplete" {
			return false
		}
		o, has := d.Get("output")
		_, isList := o.([]any)
		return !has || isList
	})
}

// isOSLike: what Python catches as (Closed, OSError, TimeoutError) around the WebSocket attempt, i.e. everything
// but the stream errors, HTTP statuses and decode errors.
func isOSLike(err error) bool {
	var sf *common.StreamFailure
	var si *common.StreamInterrupted
	var hs *common.HTTPStatusError
	var de *wsclient.DecodeError
	return !(errors.As(err, &sf) || errors.As(err, &si) || errors.As(err, &hs) || errors.As(err, &de))
}

var gptRe = regexp.MustCompile(`^gpt-(?:[6-9]|\d{2,})(?:[.\-]|\n?\z)`)

func eqFalse(v any) bool {
	switch x := v.(type) {
	case bool:
		return !x
	case int64:
		return x == 0
	case float64:
		return x == 0
	case string:
		return x == "off"
	}
	return false
}

func eqTrue(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x == 1
	case float64:
		return x == 1
	case string:
		return x == "on"
	}
	return false
}

// Steerable: whether this call goes over the WebSocket mode (mid_turn_steering "auto", true or false).
func (Responses) Steerable(a Agent) bool {
	cfg := a.Cfg()
	var setting any = "auto"
	if v, ok := cfg.Get("mid_turn_steering"); ok {
		setting = v
	}
	if eqFalse(setting) || !a.Steerable() || a.WSOff() {
		return false
	}
	if eqTrue(setting) {
		return true
	}
	base := ""
	if v := common.Get(cfg, "api_base"); common.Truthy(v) {
		base = common.PyStr(v)
	}
	host := ""
	if u, err := url.Parse(base); err == nil {
		host = strings.ToLower(u.Hostname())
	}
	model := ""
	if v := common.Get(cfg, "model"); common.Truthy(v) {
		model = common.PyStr(v)
	}
	parts := strings.Split(model, "/")
	slug := strings.ToLower(parts[len(parts)-1])
	return host == "api.openai.com" && gptRe.MatchString(slug)
}

// openWS is _wsclient() plus the WebSocket constructor call: Python imports the wsclient module lazily (its own
// directory holds the siblings when the runtime runs as a script); Go links the package, so what is left is the
// connect, with the socket timeout and every socket of the connection registered with the call's tracker.
func openWS(wsURL string, headers [][2]string, timeout float64, tracker *SocketTracker) (*wsclient.WebSocket, error) {
	return wsclient.Dial(wsURL, headers, timeout, 15.0, tracker.Track)
}

func (r Responses) sendWS(a Agent, url string, headers [][2]string, body *jsonx.Object) (*jsonx.Object, error) {
	timeout, err := common.ResponseTimeout(a.Cfg())
	if err != nil {
		return nil, err
	}
	stall, err := common.StallTimeout(a.Cfg())
	if err != nil {
		return nil, err
	}
	tracker := newTracker(a)
	defer tracker.release()
	a.SetLastTransport("websocket")
	wsURL := url
	if strings.HasPrefix(url, "http") {
		wsURL = "ws" + url[len("http"):]
	}
	ws, err := openWS(wsURL, headers, timeout, tracker)
	if err != nil {
		return nil, err
	}
	a.SetResponseStarted(true)
	request := jsonx.NewObject()
	body.Each(func(k string, v any) bool {
		if k != "stream" && k != "background" {
			request.Set(k, v)
		}
		return true
	})
	request.Set("type", "response.create")

	var lock sync.Mutex
	var current any
	var pending, accepted, early []string
	open := true

	sendSteer := func(text string) bool { // with the lock held
		if err := ws.SendJSON(obj("type", "response.steer", "previous_response_id", current, "input", text)); err != nil {
			return false
		}
		pending = append(pending, text)
		return true
	}
	steer := func(text string) bool {
		lock.Lock()
		defer lock.Unlock()
		if !open {
			return false
		}
		if current == nil {
			early = append(early, text)
			return true
		}
		return sendSteer(text)
	}

	output := []any{}
	consumed := []any{}
	type item struct {
		idx int64
		it  any
	}
	var items []item
	var last *jsonx.Object
	streaming := true
	a.SetResp(ws)
	watch := newStallWatch(tracker, stall)
	defer func() {
		watch.Stop()
		lock.Lock()
		open = false
		lock.Unlock()
		a.SetSteer(nil)
		a.SetResp(nil)
		ws.Close()
	}()
	a.SetSteer(steer)
	if err := ws.SendJSON(request); err != nil {
		return nil, err
	}
	watch.Start()
	for {
		dv, err := ws.RecvJSON()
		if err != nil {
			var de *wsclient.DecodeError
			if errors.As(err, &de) {
				return nil, err
			}
			if watch.Fired() {
				return nil, &common.StreamInterrupted{Msg: "the WebSocket stalled: " + watch.Error().Error()}
			}
			return nil, &common.StreamInterrupted{Msg: fmt.Sprintf("the WebSocket closed before the response finished (%s)", err)}
		}
		watch.Data()
		d, ok := dv.(*jsonx.Object)
		if !ok {
			continue
		}
		kind := common.Str(common.Get(d, "type"))
		if t := common.Get(d, "type"); common.Truthy(t) {
			if _, isStr := t.(string); !isStr {
				kind = "\x00"
			}
		}
		ended := false
		switch kind {
		case "response.steer.accepted":
			lock.Lock()
			if len(pending) > 0 {
				accepted = append(accepted, pending[0])
				pending = pending[1:]
			}
			lock.Unlock()
		case "response.steer.failed":
			lock.Lock()
			if len(pending) > 0 {
				pending = pending[1:]
			}
			lock.Unlock()
		default:
			if kind == "response.created" {
				lock.Lock()
				if current != nil { // a continuation: it carries what was steered in
					for _, t := range accepted {
						output = append(output, r.User([]any{obj("type", "input_text", "text", t)}))
						consumed = append(consumed, t)
					}
					accepted = nil
				}
				current = common.Get(common.Obj(common.Get(d, "response")), "id")
				e := early
				early = nil
				for _, t := range e {
					sendSteer(t)
				}
				lock.Unlock()
				items, streaming = nil, true
			}
			a.OnStream(kind, d)
			switch kind {
			case "response.output_item.done":
				if it, ok := common.Get(d, "item").(*jsonx.Object); ok {
					idx := int64(len(items))
					if raw, has := d.Get("output_index"); has {
						n, ok := common.PyInt(raw)
						if !ok {
							return nil, errors.New("TypeError: int() argument must be a string or a number")
						}
						idx = n
					}
					items = append(items, item{idx, it})
				}
			case "response.completed", "response.incomplete":
				final := common.Copy(common.Obj(common.Get(d, "response")))
				if len(items) > 0 {
					sortItems(items, func(i, j int) bool { return items[i].idx < items[j].idx })
					out := make([]any, len(items))
					for i, it := range items {
						out[i] = it.it
					}
					final.Set("output", out)
				}
				if o, ok := common.Get(final, "output").([]any); ok {
					output = append(output, o...)
				}
				if last != nil {
					a.Account(last) // an earlier response of the chain
				}
				last, streaming = final, false
				ended = true
			case "response.failed":
				e := common.Obj(common.Get(common.Obj(common.Get(d, "response")), "error"))
				return nil, common.NewStreamFailure(common.Get(e, "code"), jsonx.MustMarshal(obj("error", e), jsonx.Default), nil)
			case "error":
				code := common.Get(d, "code")
				if !common.Truthy(code) {
					code = common.Get(common.Obj(common.Get(d, "error")), "code")
				}
				return nil, common.NewStreamFailure(code, jsonx.MustMarshal(d, jsonx.Default), nil)
			}
		}
		if !streaming && (ended || strings.HasPrefix(kind, "response.steer.")) {
			lock.Lock()
			calls := false
			if lo, ok := common.Get(last, "output").([]any); ok {
				for _, x := range lo {
					if typ(x) == "function_call" {
						calls = true
					}
				}
			}
			if calls || !(len(pending) > 0 || len(accepted) > 0) {
				current, open = nil, false // what is left waits in the inbox
				lock.Unlock()
				break
			}
			lock.Unlock()
		}
	}
	result := jsonx.NewObject()
	if last != nil {
		result = common.Copy(last)
	}
	result.Set("output", output)
	result.Set("_steered", consumed)
	return result, nil
}
