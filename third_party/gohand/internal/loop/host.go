// Manager-specific embedding surface. All external authority is supplied at
// call time. No config, login, account, prompt or hook is loaded from disk.
package loop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/progress"
)

// Snapshot contains only provider transcript items and accounting data.
type Snapshot struct {
	Items, Meta string
	Original    string `json:",omitempty"`
}
type Meter struct {
	Input, Cached, Output int64
	CacheKnown            bool
}
type Invocation struct {
	ID, Command, Description, Progress string
	Timeout                            time.Duration
}
type Host struct {
	// ActorStatus is a separate, zero-argument capability. The host, not
	// the provider, selects the team. Never dispatch it through Execute.
	ActorStatus func(Invocation) (string, error)
	// ChatGPT is an explicit account-bound token source, never an API key fallback.
	ChatGPT   func(force bool) (string, error)
	Effort    string
	Trace     func(request, reply string, status int, ms int64)
	traceBody string
	Protocol  string
	// Drain only at a model boundary; never mutate an in-flight HTTP request.
	Pending  func() []string
	Images   []string
	Fallback bool

	Base, Key, Model, Prompt, ShellDescription string
	Stream, Compact                            bool
	Window                                     int64
	MaxCalls                                   int
	Execute                                    func(Invocation, string) (output, edit string, err error)
	Text                                       func(string)
	Usage                                      func(Meter)
	Activity                                   func(string)
	request                                    any
	archive                                    []any
	projection                                 []any
	changed                                    bool
	ctx                                        context.Context
	progress                                   string
	calls                                      int
	failure                                    error
}

func (h *Host) account(resp *jsonx.Object) {
	if h.Usage == nil {
		return
	}
	usage, _ := get(resp, "usage").(*jsonx.Object)
	if usage == nil {
		h.Usage(Meter{})
		return
	}
	var m Meter
	m.Input, _ = get(usage, "input_tokens").(int64)
	m.Output, _ = get(usage, "output_tokens").(int64)
	m.Cached, m.CacheKnown = get(resp, "_manager_cached").(int64)
	if h.Protocol == RESPONSES {
		if details, ok := get(usage, "input_tokens_details").(*jsonx.Object); ok {
			m.Cached, m.CacheKnown = get(details, "cached_tokens").(int64)
		}
	}
	if m.Input <= 0 || m.Cached < 0 || m.Cached > m.Input {
		m.CacheKnown = false
	}
	h.Usage(m)
}
func (h *Host) checkCalls(calls []Call, resp *jsonx.Object) error {
	if len(calls) == 0 {
		return nil
	}
	if h.Execute == nil {
		return errors.New("shell not granted")
	}
	if len(calls) > h.MaxCalls-h.calls {
		return errors.New("tool call limit reached")
	}
	if get(resp, "status") != "completed" {
		return errors.New("incomplete tool response")
	}
	switch h.Protocol {
	case ANTHROPIC:
		if get(resp, "stop_reason") != "tool_use" {
			return errors.New("incomplete Messages call")
		}
	case RESPONSES:
		for _, item := range get(resp, "output").([]any) {
			o := item.(*jsonx.Object)
			if get(o, "type") == "function_call" && get(o, "status") != nil && get(o, "status") != "completed" {
				return errors.New("incomplete Responses call")
			}
		}
	default:
		output, _ := get(resp, "output").(*jsonx.Object)
		rawCalls, _ := get(output, "tool_calls").([]any)
		if len(rawCalls) != len(calls) {
			return errors.New("invalid tool response")
		}
		for _, item := range rawCalls {
			if get(item.(*jsonx.Object), "type") != "function" {
				return errors.New("invalid tool type")
			}
		}
	}
	ids := map[string]bool{}
	for _, c := range calls {
		id, _ := c.ID.(string)
		raw, _ := c.Arguments.(string)
		if id == "" || ids[id] || truthy(c.Invalid) {
			return errors.New("invalid tool call or duplicate ID")
		}
		ids[id] = true
		args, err := jsonx.Unmarshal(raw)
		if err != nil || InvalidArguments(c.Name, args) != "" {
			return errors.New("invalid tool arguments")
		}
		o := args.(*jsonx.Object)
		switch c.Name {
		case "bash":
			if strings.TrimSpace(str(get(o, "command"))) == "" {
				return errors.New("empty shell command")
			}
		case "actor_status":
			if h.ActorStatus == nil || o.Len() != 0 {
				return errors.New("actor_status requires a selected team and no arguments")
			}
		default:
			return errors.New("invalid tool call")
		}
	}
	h.calls += len(calls)
	return nil
}
func (h *Host) execute(a *Agent, call Call, args *jsonx.Object) (string, error) {
	if h.ctx.Err() != nil {
		return "", &Cancelled{}
	}
	if call.Name == "actor_status" {
		x := Invocation{ID: call.ID.(string), Progress: h.progress}
		h.progress = ""
		out, err := h.ActorStatus(x)
		if err != nil {
			h.failure = err
			return "", &Cancelled{}
		}
		return out, nil
	}
	desc, _ := get(args, "description").(string)
	x := Invocation{ID: call.ID.(string), Command: get(args, "command").(string), Description: desc, Progress: h.progress}
	h.progress = ""
	if n, err := asInt(get(args, "timeout_s")); err == nil && n > 0 && n <= 120 {
		x.Timeout = time.Duration(n) * time.Second
	}
	// Save only completed exchanges to the shell-visible projection. A
	// batch may operate on the previous call's proposal before load.
	if h.projection == nil {
		h.projection = append([]any{}, a.items[:prior(a.items, h.request)]...)
	}
	out, edit, err := h.Execute(x, jsonx.MustMarshal(obj("items", h.projection), jsonx.Compact))
	if err == nil && edit != "" {
		items, ok := checkedEdit(edit, h.projection)
		if !ok {
			out += "\n[harness] transcript edit rejected; keep prior user text and tool pairs unchanged."
		} else {
			h.projection = items
			// GoHand appends the in-flight response and results itself. Keep
			// the original current request and everything already saved after it.
			start := prior(a.items, h.request)
			full := append(append([]any{}, items...), a.items[start:a.savedLen]...)
			_, err = writeJSON(filepath.Join(a.h, "transcript.json"), obj("items", full))
			h.changed = true
		}
	}
	if err != nil {
		h.failure = err
		return "", &Cancelled{}
	}
	return out, nil
}

// Submit uses Agent.Submit and Agent.runTurn, with a scratch state directory
// for a single transaction. Only the returned state is eligible for commit.
func (h Host) Submit(ctx context.Context, s Snapshot, prompt string) (next Snapshot, reply string, err error) {
	defer func() {
		if recover() != nil {
			next = Snapshot{}
			reply = ""
			err = errors.New("runtime rejected invalid provider data or session state")
		}
	}()
	if ctx.Err() != nil {
		return next, "", ctx.Err()
	}
	if h.ChatGPT != nil && (h.Key != "" || h.Protocol != RESPONSES || h.Base != "https://api.openai.com/v1") {
		return next, "", errors.New("ChatGPT requires direct OpenAI Responses")
	}
	if (h.Key == "" && h.ChatGPT == nil) || h.Model == "" || h.Base == "" {
		return next, "", errors.New("incomplete connection")
	}
	h.ctx = ctx
	tmp, e := os.MkdirTemp("", "manager-loop-")
	if e != nil {
		return next, "", e
	}
	defer os.RemoveAll(tmp)
	a, e := NewAgent(filepath.Join(tmp, "turn"))
	if e != nil {
		return next, "", e
	}
	a.host = &h
	a.LogToStderr = false
	a.stateLoaded = true
	if h.Protocol == "" {
		h.Protocol = CHAT
	}
	switch h.Protocol {
	case CHAT, RESPONSES, ANTHROPIC:
	default:
		return next, "", errors.New("unsupported provider")
	}
	a.provider, e = GetProvider(h.Protocol)
	if e != nil {
		return next, "", e
	}
	defer a.provider.Close()
	for k, v := range map[string]any{
		"manager": true, "provider": h.Protocol, "auth": "api_key", "api_base": h.Base,
		"model": h.Model, "stream": h.Stream, "keep_reasoning_items": false,
		"progress_updates": h.Execute != nil, "request_max_retries": int64(0),
		"stream_max_retries": int64(0), "unbounded_connection_retries": false,
		"max_turns": nil, "compaction": obj("enabled", h.Compact),
	} {
		a.cfg.Set(k, v)
	}
	if h.ChatGPT != nil {
		a.cfg.Set("auth", "chatgpt")
	}
	if h.Effort != "" {
		a.cfg.Set("reasoning_effort", h.Effort)
	}
	if h.Protocol == RESPONSES {
		a.cfg.Set("prompt_cache_key", false)
	}
	if h.Window > 0 {
		a.cfg.Set("context_window", h.Window)
	}
	a.prompt = h.Prompt
	a.toolSpecs = []any{}
	if h.Execute != nil {
		a.prompt += progress.Prompt
		a.toolSpecs = ToolSpecs(a.user)
		a.toolSpecs[0].(*jsonx.Object).Set("description", h.ShellDescription)
		if h.ActorStatus != nil {
			a.toolSpecs = append(a.toolSpecs, obj("type", "function", "name", "actor_status",
				"description", "Read the selected Manager team's current Actors dashboard. working means active; permission means waiting for approval; blocked means local readiness failed. Does not probe providers, inspect tasks or change state. Use this instead of shell for Actor status.",
				"parameters", obj("type", "object", "properties", obj(), "required", []any{}, "additionalProperties", false)))
		}
	}
	if s.Items != "" {
		value, e := jsonx.Unmarshal(s.Items)
		if e != nil {
			return next, "", e
		}
		items, msg := itemsOf(value)
		if msg != "" {
			return next, "", errors.New("invalid saved runtime transcript")
		}
		a.items = items
		h.archive = append([]any{}, items...)
		if s.Original != "" {
			v, err := jsonx.Unmarshal(s.Original)
			if err != nil {
				return next, "", err
			}
			full, msg := itemsOf(v)
			if msg != "" {
				return next, "", errors.New("invalid original history")
			}
			h.archive = full
			h.changed = true
		}
		meta, e := jsonx.Unmarshal(s.Meta)
		if e != nil {
			return next, "", e
		}
		a.meta = meta.(*jsonx.Object)
		a.saveTranscript(true)
		a.saveMeta()
	}
	a.SetObserver(func(kind string, data *jsonx.Object) {
		if kind == "stream" && get(data, "event") == "response.output_text.delta" && h.Text != nil {
			v := get(data, "data").(*jsonx.Object)
			if text, ok := get(v, "delta").(string); ok {
				h.Text(text)
			}
		}
		if kind == "compaction_start" && h.Activity != nil {
			h.Activity("Compacting context")
		}
	})
	stop := context.AfterFunc(ctx, a.Cancel)
	defer stop()
	var images []any
	for _, data := range h.Images {
		images = append(images, obj("type", "input_image", "image_url", data))
	}
	status, text, e := a.Submit(prompt, images, false, nil)
	if ctx.Err() != nil {
		return next, "", ctx.Err()
	}
	if h.failure != nil {
		return next, "", h.failure
	}
	if e != nil {
		return next, "", e
	}
	if status != "replied" {
		return next, "", fmt.Errorf("model turn stopped (%s)", status)
	}
	next.Items = jsonx.MustMarshal(a.items, jsonx.Compact)
	next.Meta = jsonx.MustMarshal(a.meta, jsonx.Compact)
	if h.changed {
		next.Original = jsonx.MustMarshal(h.archive, jsonx.Compact)
	}
	return next, text, nil
}
