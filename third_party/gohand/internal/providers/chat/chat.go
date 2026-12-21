// Package chat is the Go port of Freehand's OpenAI-compatible Chat Completions provider (providers.Chat in
// freehand/runtime/providers.py): OpenRouter, Gemini, DeepSeek, Kimi, GLM, Qwen, MiniMax, Mistral, vLLM, Ollama,
// Portkey, ... The transcript is the `messages` list without the system message, which comes from the prompt.
//
// Values are jsonx values throughout (*jsonx.Object, []any, int64, float64, string, bool, nil) so request bodies are
// byte-identical to Python's json.dumps(body). Python mutates the transcript in place; here the methods that do
// (PairCalls, StripImages, StripReasoning) edit the item objects in place and PairCalls returns the new slice.
package chat

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

const (
	Name      = "openai-chat"
	APIBase   = ""
	APIKeyEnv = "OPENAI_API_KEY"
	ImagePart = "an image_url part"
)

// Agent is what the provider needs from the loop (the attributes Python's Chat reads from `agent`).
type Agent interface {
	Cfg() *Object
	Items() []any
	Prompt() string
	Tools() []any // tool specs: objects with name, description, parameters
	SessionID() string
	UserAgent() string
	NoStreamOptions() bool
	SetNoStreamOptions(bool)
	Sending(body *Object, key string)         // agent.sending(body, "messages")
	OnStream(kind string, data *Object) error // agent._on_stream; an error (cancel) aborts the call
	CheckCancel() error                       // agent._check_cancel
	SetAbort(fn func())                       // agent._set_abort (nil clears)
	ResponseStarted()                         // agent._response_started = True
}

// Chat is providers.Chat; it holds no state.
type Chat struct{}

// User is Chat.user: a user message from Responses-style parts.
func (Chat) User(parts []any) *Object {
	allText := true
	for _, p := range parts {
		if getAny(p, "type") != "input_text" {
			allText = false
		}
	}
	if allText {
		var sb strings.Builder
		for _, p := range parts {
			sb.WriteString(textOf(getOr(p.(*Object), "text", "")))
		}
		return obj("role", "user", "content", sb.String())
	}
	content := make([]any, 0, len(parts))
	for _, p := range parts {
		po := p.(*Object)
		if getAny(po, "type") == "input_image" {
			content = append(content, obj("type", "image_url", "image_url", obj("url", getAny(po, "image_url"))))
		} else {
			content = append(content, obj("type", "text", "text", getOr(po, "text", "")))
		}
	}
	return obj("role", "user", "content", content)
}

func textOf(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// Note is Chat.note.
func (Chat) Note(text string) *Object { return obj("role", "user", "content", text) }

// ToolResult is Chat.tool_result.
func (Chat) ToolResult(callID any, output string) *Object {
	return obj("role", "tool", "tool_call_id", callID, "content", output)
}

func idKey(v any) string {
	if s, ok := v.(string); ok {
		return "s:" + s
	}
	if v == nil {
		return "n"
	}
	return "j:" + pyStr(v)
}

// OpenCalls is Chat.open_calls: tool-call IDs that have no tool message yet.
func (Chat) OpenCalls(items []any) []any {
	answered := map[string]bool{}
	for _, i := range items {
		if getAny(i, "role") == "tool" {
			answered[idKey(getAny(i, "tool_call_id"))] = true
		}
	}
	out := []any{}
	for _, i := range items {
		if getAny(i, "role") != "assistant" {
			continue
		}
		for _, c := range asList(getAny(i, "tool_calls")) {
			id := getAny(c, "id")
			if !answered[idKey(id)] {
				out = append(out, id)
			}
		}
	}
	return out
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

// PairCalls is Chat.pair_calls: a missing tool message goes right after its assistant message. It returns the new
// item list and the number added.
func (c Chat) PairCalls(items []any, text string) ([]any, int) {
	missing := map[string]bool{}
	for _, id := range c.OpenCalls(items) {
		missing[idKey(id)] = true
	}
	added := 0
	out := make([]any, 0, len(items))
	for _, it := range items {
		out = append(out, it)
		if getAny(it, "role") != "assistant" {
			continue
		}
		for _, tc := range asList(getAny(it, "tool_calls")) {
			id := getAny(tc, "id")
			if missing[idKey(id)] {
				out = append(out, obj("role", "tool", "tool_call_id", id, "content", text))
				added++
			}
		}
	}
	return out, added
}

// Digest is Chat.digest: (items to append, tool calls, reply text) from a normalized response.
func (Chat) Digest(resp *Object, keepReasoning bool) ([]any, []*Object, string) {
	var msg *Object
	if o, ok := getAny(resp, "output").(*Object); ok && truthy(o) {
		msg = copyObj(o)
	} else {
		msg = obj("role", "assistant", "content", "")
	}
	if !keepReasoning {
		for _, k := range []string{"reasoning_content", "reasoning", "reasoning_details"} {
			msg.Delete(k)
		}
	}
	calls := []*Object{}
	for _, c := range asList(getAny(msg, "tool_calls")) {
		fn, _ := orElse(getAny(c, "function"), jsonx.NewObject()).(*Object)
		calls = append(calls, obj("call_id", getAny(c, "id"), "name", getAny(fn, "name"),
			"arguments", orElse(getAny(fn, "arguments"), "{}")))
	}
	return []any{msg}, calls, Text(getAny(msg, "content"))
}

// Text is providers._text.
func Text(parts any) string {
	if s, ok := parts.(string); ok {
		return s
	}
	var sb strings.Builder
	for _, p := range asList(parts) {
		if po, ok := p.(*Object); ok {
			if t := getAny(po, "type"); t == "text" || t == "output_text" {
				sb.WriteString(textOf(getOr(po, "text", "")))
			}
		}
	}
	return sb.String()
}

// Plain is providers._plain.
func Plain(content any) string {
	if s, ok := content.(string); ok {
		return s
	}
	var sb strings.Builder
	for _, p := range asList(content) {
		if po, ok := p.(*Object); ok {
			if t := getAny(po, "type"); t == "text" || t == "input_text" || t == "output_text" {
				sb.WriteString(strOr(getAny(po, "text")))
			}
		}
	}
	return sb.String()
}

// StripImages is Chat.strip_images (edits the items in place).
func (Chat) StripImages(items []any) int {
	removed := 0
	for _, i := range items {
		it, ok := i.(*Object)
		if !ok {
			continue
		}
		content, ok := getAny(it, "content").([]any)
		if !ok {
			continue
		}
		nw := make([]any, 0, len(content))
		for _, part := range content {
			if po, ok := part.(*Object); ok {
				if t := getAny(po, "type"); t == "image_url" || t == "input_image" || t == "image" {
					removed++
					nw = append(nw, obj("type", "text", "text", ImageRemoved))
					continue
				}
			}
			nw = append(nw, part)
		}
		it.Set("content", nw)
	}
	return removed
}

// StripReasoning is Chat.strip_reasoning (edits the items in place).
func (Chat) StripReasoning(items []any) int {
	removed := 0
	for _, i := range items {
		it, ok := i.(*Object)
		if !ok {
			continue
		}
		for _, k := range []string{"reasoning_content", "reasoning", "reasoning_details"} {
			if hasKey(it, k) {
				it.Delete(k)
				removed++
			}
		}
	}
	return removed
}

// Tools is Chat.tools: tool specs in Chat Completions form.
func (Chat) Tools(specs []any) []any {
	out := make([]any, 0, len(specs))
	for _, s := range specs {
		so := s.(*Object)
		out = append(out, obj("type", "function", "function", obj("name", getAny(so, "name"),
			"description", getAny(so, "description"), "parameters", getAny(so, "parameters"))))
	}
	return out
}

func validImageSource(source any) bool {
	s, ok := source.(*Object)
	if !ok {
		return false
	}
	if getAny(s, "type") == "url" {
		u, ok := getAny(s, "url").(string)
		return ok && u != ""
	}
	mt, _ := getAny(s, "media_type").(string)
	d, ok := getAny(s, "data").(string)
	return getAny(s, "type") == "base64" && (mt == "image/png" || mt == "image/jpeg" || mt == "image/gif" || mt == "image/webp") && ok && d != ""
}

// NormalizeParts is Chat.normalize_parts: repair known content-part wrappers on send.
func (Chat) NormalizeParts(items []any) []any {
	part := func(block any) any {
		b, ok := block.(*Object)
		if !ok {
			return block
		}
		kind := getAny(b, "type")
		cache := func(o *Object) *Object {
			if v, ok := b.Get("cache_control"); ok {
				o.Set("cache_control", v)
			}
			return o
		}
		if (kind == "input_text" || kind == "output_text") && isStr(getAny(b, "text")) {
			return cache(obj("type", "text", "text", getAny(b, "text")))
		}
		if kind != "image_url" && kind != "input_image" && kind != "image" {
			return block
		}
		raw := getAny(b, "image_url")
		if kind == "image_url" {
			if r, ok := raw.(*Object); ok {
				if u, ok := getAny(r, "url").(string); ok && u != "" {
					return block
				}
			}
		}
		detail := getAny(b, "detail")
		if kind == "image" {
			source := getAny(b, "source")
			raw = nil
			if validImageSource(source) {
				s := source.(*Object)
				if getAny(s, "type") == "url" {
					raw = getAny(s, "url")
				} else {
					raw = "data:" + pyStr(getAny(s, "media_type")) + ";base64," + pyStr(getAny(s, "data"))
				}
			}
		}
		// Models sometimes paste an entire image block into its own image_url field.
		for {
			r, ok := raw.(*Object)
			if !ok {
				break
			}
			detail = getOr(r, "detail", detail)
			if u, ok := getAny(r, "url").(string); ok && u != "" {
				raw = u
				break
			}
			raw = getAny(r, "image_url")
		}
		if s, ok := raw.(string); ok && s != "" {
			url := obj("url", s)
			if d, ok := detail.(string); ok && (d == "auto" || d == "low" || d == "high") {
				url.Set("detail", d)
			}
			return cache(obj("type", "image_url", "image_url", url))
		}
		return cache(obj("type", "text", "text", "[harness] image not sent: missing or invalid image URL or source."))
	}
	out := make([]any, len(items))
	for i, it := range items {
		m := it.(*Object)
		if content, ok := getAny(m, "content").([]any); ok {
			blocks := make([]any, len(content))
			for j, b := range content {
				blocks[j] = part(b)
			}
			out[i] = merged(m, "content", blocks)
		} else {
			out[i] = m
		}
	}
	return out
}

func isStr(v any) bool { _, ok := v.(string); return ok }

// Body is Chat.body: the request body exactly as it goes out.
func (c Chat) Body(agent Agent) (*Object, error) {
	cfg := agent.Cfg()
	items := agent.Items()
	for _, it := range items {
		if _, ok := it.(*Object); !ok {
			return nil, fmt.Errorf("AttributeError: transcript item is %s, not a dict", pyTypeName(it))
		}
	}
	model, ok := cfg.Get("model")
	if !ok {
		return nil, fmt.Errorf("KeyError: 'model'")
	}
	host, raw, slug, err := Target(getAny(cfg, "api_base"), model)
	if err != nil {
		return nil, err
	}
	sendReasoning, fillEmpty := SendsReasoning(getOr(cfg, "send_reasoning", "auto"), host, slug, items)
	mistral := strings.HasSuffix(host, "mistral.ai") || hasAnyPrefix(slug, mistralModels...)
	idMap := map[string]string{}
	messages := []any{obj("role", "system", "content", agent.Prompt())}
	reasoningKeys := []string{"reasoning_content", "reasoning", "reasoning_details"}
	for _, itAny := range c.NormalizeParts(items) {
		it := itAny.(*Object)
		role, _ := getAny(it, "role").(string)
		switch {
		case role == "assistant":
			var m *Object
			if sendReasoning {
				m = copyObj(it)
			} else {
				m = jsonx.NewObject()
				it.Each(func(k string, v any) bool {
					if k != reasoningKeys[0] && k != reasoningKeys[1] && k != reasoningKeys[2] {
						m.Set(k, v)
					}
					return true
				})
			}
			hasReasoning := truthy(getAny(m, "reasoning_content")) || truthy(getAny(m, "reasoning")) || truthy(getAny(m, "reasoning_details"))
			if !truthy(getAny(m, "content")) && !truthy(getAny(m, "tool_calls")) && !(sendReasoning && hasReasoning) {
				continue // nothing to send (a cut-off reply); most APIs reject it
			}
			if getAny(m, "content") == nil {
				m.Set("content", "") // several OpenAI-compatible gateways reject null assistant content
			}
			if sendReasoning && fillEmpty && truthy(getAny(m, "tool_calls")) && !hasKey(m, "reasoning_content") {
				m.Set("reasoning_content", strOr(getAny(m, "reasoning")))
			}
			if mistral && truthy(getAny(m, "tool_calls")) {
				tcs := asList(getAny(m, "tool_calls"))
				nt := make([]any, len(tcs))
				for i, tc := range tcs {
					tco := tc.(*Object)
					nt[i] = merged(tco, "id", MistralID(getAny(tco, "id"), idMap))
				}
				m.Set("tool_calls", nt)
			}
			messages = append(messages, m)
		case role == "tool" && mistral:
			messages = append(messages, merged(it, "tool_call_id", MistralID(getAny(it, "tool_call_id"), idMap)))
		default:
			if mistral && role == "user" && len(messages) > 0 && getAny(messages[len(messages)-1], "role") == "tool" {
				messages = append(messages, obj("role", "assistant", "content", "Done."))
			}
			// A tool result the model wrote as content parts is refused by a gateway that wants a string there.
			if role == "tool" {
				messages = append(messages, merged(it, "content", Plain(getAny(it, "content"))))
			} else {
				messages = append(messages, it)
			}
		}
	}
	if strings.Contains(host, "openrouter.ai") && (strings.Contains(raw, "anthropic/") || strings.HasPrefix(slug, "claude-")) {
		messages = MarkAnthropicCache(messages)
	}
	stream := truthy(getOr(cfg, "stream", true))
	body := obj("model", Deployment(model, getAny(cfg, "accounts")), "messages", messages,
		"tools", c.Tools(agent.Tools()), "stream", stream)
	if stream && !agent.NoStreamOptions() {
		body.Set("stream_options", obj("include_usage", true))
	}
	if mot := getAny(cfg, "max_output_tokens"); truthy(mot) {
		key := "max_tokens"
		if hasAnyPrefix(slug, "o1", "o3", "o4", "gpt-5", "gpt-6") {
			key = "max_completion_tokens"
		}
		n, ok := toInt(mot)
		if !ok {
			return nil, fmt.Errorf("ValueError: invalid max_output_tokens %s", pyStr(mot))
		}
		body.Set(key, n)
	}
	Effort(getAny(cfg, "reasoning_effort"), host, slug).Each(func(k string, v any) bool { body.Set(k, v); return true })
	if extra, ok := getAny(cfg, "request_extra").(*Object); ok { // explicit user fields always win
		extra.Each(func(k string, v any) bool { body.Set(k, v); return true })
	}
	return body, nil
}

// FromJSON is Chat.from_json: a non-streamed reply as a normalized response.
func (c Chat) FromJSON(data *Object) *Object {
	var choice *Object = jsonx.NewObject()
	if ch := asList(getAny(data, "choices")); len(ch) > 0 {
		if co, ok := ch[0].(*Object); ok {
			choice = co
		}
	}
	msg, ok := orElse(getAny(choice, "message"), jsonx.NewObject()).(*Object)
	if !ok {
		msg = jsonx.NewObject()
	}
	out := obj("role", "assistant", "content", orElse(getAny(msg, "content"), ""))
	if truthy(getAny(msg, "tool_calls")) {
		out.Set("tool_calls", getAny(msg, "tool_calls"))
	}
	if truthy(getAny(msg, "reasoning_content")) || truthy(getAny(msg, "reasoning")) {
		out.Set("reasoning_content", orElse(getAny(msg, "reasoning_content"), getAny(msg, "reasoning")))
	}
	if truthy(getAny(msg, "reasoning_details")) {
		out.Set("reasoning_details", getAny(msg, "reasoning_details"))
	}
	u, _ := orElse(getAny(data, "usage"), jsonx.NewObject()).(*Object)
	finish := getAny(choice, "finish_reason")
	return finalResponse(out, c.Usage(u), getAny(data, "model"), finish,
		truthy(getAny(msg, "refusal")) || finish == "content_filter")
}

func finalResponse(msg *Object, usage *Object, model, finish any, refused bool) *Object {
	r := obj("output", msg, "usage", usage, "model", model)
	if finish == "length" {
		r.Set("status", "incomplete")
	} else {
		r.Set("status", "completed")
	}
	if refused {
		r.Set("refusal", obj("type", "refusal"))
	} else {
		r.Set("refusal", nil)
	}
	if finish == "length" {
		r.Set("incomplete_details", obj("reason", "length"))
	} else {
		r.Set("incomplete_details", nil)
	}
	return r
}

// Usage is Chat.usage: a Chat Completions usage object as the Responses shape.
func (Chat) Usage(u *Object) *Object {
	if u == nil {
		u = jsonx.NewObject()
	}
	details, _ := orElse(getAny(u, "prompt_tokens_details"), jsonx.NewObject()).(*Object)
	cached := intOr0(orElse(getAny(details, "cached_tokens"), orElse(getAny(u, "prompt_cache_hit_tokens"), int64(0))))
	written := intOr0(orElse(getAny(details, "cache_write_tokens"), int64(0)))
	cd, _ := orElse(getAny(u, "completion_tokens_details"), jsonx.NewObject()).(*Object)
	out := obj(
		"input_tokens", intOr0(getAny(u, "prompt_tokens")),
		"input_tokens_details", obj("cached_tokens", cached, "cache_write_tokens", written),
		"output_tokens", intOr0(getAny(u, "completion_tokens")),
		"output_tokens_details", obj("reasoning_tokens", intOr0(getAny(cd, "reasoning_tokens"))),
	)
	switch cost := getAny(u, "cost").(type) {
	case int64, float64, bool, *big.Int:
		f, _ := toFloat(cost)
		out.Set("cost_usd", f)
	}
	return out
}
