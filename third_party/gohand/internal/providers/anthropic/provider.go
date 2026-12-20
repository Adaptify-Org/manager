package anthropic

import (
	"encoding/base64"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

const (
	Name      = "anthropic"
	APIBase   = "https://api.anthropic.com"
	APIKeyEnv = "ANTHROPIC_API_KEY"
	ImagePart = "an image block"

	MaxTokens        = 128000 // max_output_tokens null = the model's maximum
	CacheBreakpoints = 4      // the API's limit per request, the top-level automatic breakpoint included

	ImageRemoved = "[harness] an attached image was removed because the API rejected it as invalid image data]"
)

// SystemMessages are the models that take mid-conversation system messages.
var SystemMessages = []string{"claude-opus-5-5", "claude-opus-5", "claude-opus-4-8", "claude-sonnet-5-5", "claude-haiku-5-5",
	"claude-fable-5-2", "claude-fable-5-1", "claude-fable-5", "claude-mythos"}

// NoAdaptiveThinking are the model prefixes without adaptive thinking.
var NoAdaptiveThinking = []string{"claude-haiku-4-5", "claude-sonnet-4-5", "claude-opus-4-5", "claude-opus-4-1",
	"claude-opus-4-0", "claude-sonnet-4-0", "claude-3"}

// Agent is what the provider needs from the agent loop (the attributes and hooks Python's Anthropic reads and calls).
type Agent interface {
	Cfg() Obj
	Items() []any
	Prompt() string
	Tools() []any // tool specs: objects with name, description, parameters
	RequestEnds() []int
	SetRequestEnds([]int)
	Sending(body Obj, key string, points []int)
	OnStream(kind string, data Obj)
	CheckCancel() error // non-nil when the call was cancelled
	SetAbort(fn func()) // registers the function that cuts the call's connection; nil clears it
	ResponseStarted()   // agent._response_started = True
}

// Provider is the Anthropic provider (stateless).
type Provider struct{}

// Call is one tool call of a digested response.
type Call struct {
	CallID    any
	Name      any
	Arguments string
	Invalid   *string
}

// ClaudeName is the Claude model name inside a gateway's (my-gateway-claude-opus-5-5 -> claude-opus-5-5).
func ClaudeName(model any) string {
	name := ""
	if truthy(model) {
		name = pyStr(model)
	}
	if i := strings.Index(name, "claude-"); i >= 0 {
		return name[i:]
	}
	return name
}

// Deployment is the name a request carries for model (config "accounts" maps a gateway prefix to an account).
func Deployment(model, accounts any) string {
	name := ""
	if truthy(model) {
		name = pyStr(model)
	}
	if o, ok := asObj(accounts); ok {
		var out string
		found := false
		o.Each(func(prefix string, account any) bool {
			if prefix != "" && truthy(account) && strings.HasPrefix(name, prefix) && len([]rune(name)) > len([]rune(prefix)) {
				out = strings.TrimRight(prefix, "-") + "/" + name[len(prefix):] + "@" + pyStr(account)
				found = true
				return false
			}
			return true
		})
		if found {
			return out
		}
	}
	return name
}

// TakesSystem reports whether the model takes mid-conversation system messages.
func TakesSystem(model string) bool {
	name := strings.ToLower(ClaudeName(model))
	for _, p := range SystemMessages {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	rest, ok := strings.CutPrefix(name, "claude-")
	if !ok {
		return false
	}
	for _, fam := range []string{"opus-", "sonnet-", "haiku-", "fable-"} {
		if r, ok := strings.CutPrefix(rest, fam); ok {
			rs := []rune(r)
			if len(rs) > 0 && rs[0] >= '6' && rs[0] <= '9' {
				return true
			}
			if len(rs) > 1 && unicode.IsDigit(rs[0]) && unicode.IsDigit(rs[1]) {
				return true
			}
			return false
		}
	}
	return false
}

func noAdaptive(model any) bool {
	n := ClaudeName(model)
	for _, p := range NoAdaptiveThinking {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

// KeyEnv is the variable that holds the API key of a session with this config ("" when there is none).
func KeyEnv(cfg Obj, apiBase, apiKeyEnv string) string {
	if named := get(cfg, "api_key_env"); truthy(named) {
		return pyStr(named)
	}
	own := strings.TrimRight(apiBase, "/")
	if own == "" {
		return ""
	}
	cur := own
	if b := get(cfg, "api_base"); truthy(b) {
		cur = pyStr(b)
	}
	if strings.TrimRight(cur, "/") == own {
		return apiKeyEnv
	}
	return ""
}

// ImageMime is the supported image MIME sniffed from the leading bytes, or "".
func ImageMime(data []byte) string {
	switch {
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png"
	case len(data) >= 3 && string(data[:3]) == "\xff\xd8\xff":
		return "image/jpeg"
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "image/gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

func dataURL(url string) (media, data string, ok bool) {
	if !strings.HasPrefix(url, "data:") || !strings.Contains(url, ";base64,") {
		return "", "", false
	}
	head, data, _ := strings.Cut(url[5:], ";base64,")
	return head, data, true
}

// User is a user message from Responses-style parts (input_text / input_image).
func (Provider) User(parts []any) Obj {
	content := []any{}
	for _, p := range parts {
		if isStr(get(p, "type"), "input_image") {
			if u, ok := get(p, "image_url").(string); ok {
				if media, data, ok := dataURL(u); ok {
					content = append(content, jsonx.Obj("type", "image", "source",
						jsonx.Obj("type", "base64", "media_type", media, "data", data)))
					continue
				}
			}
		}
		content = append(content, jsonx.Obj("type", "text", "text", getOr(p, "text", "")))
	}
	return jsonx.Obj("role", "user", "content", content)
}

// Note is a harness note or status line: a text block after the tool results.
func (Provider) Note(text string) Obj {
	return jsonx.Obj("role", "user", "content", []any{jsonx.Obj("type", "text", "text", text)})
}

// AddNote appends a note where the API allows: a mid-conversation system message after a user message (one right
// after a system message is merged into it), user text anywhere else.
func (p Provider) AddNote(model string, items *[]any, text string) {
	var last any = jsonx.NewObject()
	if len(*items) > 0 {
		last = (*items)[len(*items)-1]
	}
	system := TakesSystem(model)
	c, isStrContent := get(last, "content").(string)
	switch {
	case system && isStr(get(last, "role"), "system") && isStrContent:
		last.(Obj).Set("content", c+"\n"+text)
	case system && isStr(get(last, "role"), "user"):
		*items = append(*items, jsonx.Obj("role", "system", "content", text))
	default:
		*items = append(*items, p.Note(text))
	}
}

// OpenCalls are the call IDs that have no result yet.
func (Provider) OpenCalls(items []any) []any {
	answered := map[string]bool{}
	for _, it := range items {
		if c, ok := asList(get(it, "content")); ok && isStr(get(it, "role"), "user") {
			for _, b := range c {
				if _, ok := asObj(b); ok && isStr(get(b, "type"), "tool_result") {
					answered[idKey(get(b, "tool_use_id"))] = true
				}
			}
		}
	}
	out := []any{}
	for _, it := range items {
		if c, ok := asList(get(it, "content")); ok && isStr(get(it, "role"), "assistant") {
			for _, b := range c {
				if _, ok := asObj(b); ok && isStr(get(b, "type"), "tool_use") && !answered[idKey(get(b, "id"))] {
					out = append(out, get(b, "id"))
				}
			}
		}
	}
	return out
}

// PairCalls gives every call without a result an error result in a user message right after its assistant message.
func (p Provider) PairCalls(items *[]any, text string) int {
	missing := map[string]bool{}
	for _, id := range p.OpenCalls(*items) {
		missing[idKey(id)] = true
	}
	added := 0
	for i := 0; i < len(*items); i++ {
		it := (*items)[i]
		var ids []any
		if c, ok := asList(get(it, "content")); ok && isStr(get(it, "role"), "assistant") {
			for _, b := range c {
				if _, ok := asObj(b); ok && isStr(get(b, "type"), "tool_use") {
					ids = append(ids, get(b, "id"))
				}
			}
		}
		blocks := []any{}
		for _, t := range ids {
			if missing[idKey(t)] {
				blocks = append(blocks, jsonx.Obj("type", "tool_result", "tool_use_id", t, "content", text, "is_error", true))
			}
		}
		if len(blocks) > 0 {
			ins := jsonx.Obj("role", "user", "content", blocks)
			l := *items
			l = append(l, nil)
			copy(l[i+2:], l[i+1:])
			l[i+1] = ins
			*items = l
			added += len(blocks)
			i++
		}
	}
	return added
}

func blockIs(b any, types ...string) bool {
	if _, ok := asObj(b); !ok {
		return false
	}
	t, _ := get(b, "type").(string)
	for _, x := range types {
		if t == x {
			return true
		}
	}
	return false
}

func cacheable(m any) bool {
	c, ok := asList(get(m, "content"))
	role, _ := get(m, "role").(string)
	if (role != "user" && role != "assistant") || !ok || len(c) == 0 {
		return false
	}
	last := c[len(c)-1]
	if _, isObj := asObj(last); !isObj {
		return false
	}
	t := get(last, "type")
	return !isStr(t, "thinking") && !isStr(t, "redacted_thinking") &&
		!(isStr(t, "text") && !truthy(get(last, "text"))) && !has(last, "cache_control")
}

// CachePoints are the messages that get an explicit prompt-cache breakpoint: where each of the last three requests
// ended. Breakpoints already in the transcript count against the API's limit.
func CachePoints(ends []int, messages []any) []int {
	used := 0
	for _, m := range messages {
		if c, ok := asList(get(m, "content")); ok {
			for _, b := range c {
				if _, ok := asObj(b); ok && has(b, "cache_control") {
					used++
				}
			}
		}
	}
	set := map[int]bool{}
	var uniq []int
	for _, e := range ends {
		if !set[e] {
			set[e] = true
			uniq = append(uniq, e)
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(uniq)))
	points := []int{}
	for _, end := range uniq {
		if len(points) >= CacheBreakpoints-1-used {
			break
		}
		i := end - 1
		if l := len(messages) - 2; l < i {
			i = l
		}
		for i >= 0 && !cacheable(messages[i]) {
			i--
		}
		if i >= 0 {
			dup := false
			for _, p := range points {
				dup = dup || p == i
			}
			if !dup {
				points = append(points, i)
			}
		}
	}
	sort.Ints(points)
	return points
}

// MarkCachePoints is calltrace.mark_cache_points: items with a cache breakpoint on the last block of each item in points.
func MarkCachePoints(items []any, points []int) []any {
	if len(points) == 0 {
		return items
	}
	out := append([]any(nil), items...)
	for _, i := range points {
		m := out[i].(Obj)
		content := append([]any(nil), get(m, "content").([]any)...)
		content[len(content)-1] = with(content[len(content)-1].(Obj), "cache_control", jsonx.Obj("type", "ephemeral"))
		out[i] = with(m, "content", content)
	}
	return out
}

// ToolResult is the result of one tool call.
func (Provider) ToolResult(callID, output string) Obj {
	return jsonx.Obj("role", "user", "content", []any{jsonx.Obj("type", "tool_result", "tool_use_id", callID, "content", output)})
}

// CleanBlock drops null fields of a block.
func (Provider) CleanBlock(b Obj) Obj {
	c := jsonx.NewObject()
	b.Each(func(k string, v any) bool {
		if v != nil {
			c.Set(k, v)
		}
		return true
	})
	return c
}

// Digest is (items to append, tool calls, reply text) from a normalized response.
func (p Provider) Digest(resp Obj, keepReasoning bool) ([]any, []Call, string) {
	blocks := []any{}
	if out, ok := asList(get(resp, "output")); ok {
		for _, b := range out {
			if keepReasoning || !blockIs(b, "thinking", "redacted_thinking") {
				blocks = append(blocks, p.CleanBlock(b.(Obj)))
			}
		}
	}
	var text strings.Builder
	for _, b := range blocks {
		if isStr(get(b, "type"), "text") {
			if s, ok := getOr(b, "text", "").(string); ok {
				text.WriteString(s)
			}
		}
	}
	calls := []Call{}
	stop := get(resp, "stop_reason")
	cut := isStr(stop, "max_tokens") || isStr(stop, "refusal")
	for _, b := range blocks {
		if isStr(get(b, "type"), "tool_use") {
			c := Call{CallID: get(b, "id"), Name: get(b, "name"), Arguments: dumps(get(b, "input"))}
			if cut {
				s := "the response was cut off before this call was complete; it was not run"
				c.Invalid = &s
			}
			calls = append(calls, c)
		}
	}
	var items []any
	if len(blocks) > 0 {
		items = []any{jsonx.Obj("role", "assistant", "content", blocks)}
	}
	return items, calls, text.String()
}

// StripImages replaces image blocks the API rejected with a text note; returns how many.
func (Provider) StripImages(items []any) int {
	removed := 0
	var clean func(content []any) []any
	clean = func(content []any) []any {
		out := make([]any, 0, len(content))
		for _, b := range content {
			switch {
			case blockIs(b, "image"):
				removed++
				out = append(out, jsonx.Obj("type", "text", "text", ImageRemoved))
			case blockIs(b, "tool_result"):
				if c, ok := asList(get(b, "content")); ok {
					out = append(out, with(b.(Obj), "content", clean(c)))
				} else {
					out = append(out, b)
				}
			default:
				out = append(out, b)
			}
		}
		return out
	}
	for _, it := range items {
		if c, ok := asList(get(it, "content")); ok {
			it.(Obj).Set("content", clean(c))
		}
	}
	return removed
}

// StripReasoning removes thinking blocks; returns how many.
func (Provider) StripReasoning(items []any) int {
	removed := 0
	for _, it := range items {
		if c, ok := asList(get(it, "content")); ok && isStr(get(it, "role"), "assistant") {
			kept := []any{}
			for _, b := range c {
				if !blockIs(b, "thinking", "redacted_thinking") {
					kept = append(kept, b)
				}
			}
			removed += len(c) - len(kept)
			it.(Obj).Set("content", kept)
		}
	}
	return removed
}

// Sendable is what of the transcript can go out; the transcript itself keeps everything.
func (Provider) Sendable(items []any) []any {
	ok := func(b any) bool {
		if _, isObj := asObj(b); !isObj {
			return true
		}
		switch get(b, "type") {
		case "thinking":
			return truthy(get(b, "signature"))
		case "redacted_thinking":
			return truthy(get(b, "data"))
		case "text":
			return truthy(get(b, "text"))
		}
		return true
	}
	out := []any{}
	for _, m := range items {
		c := get(m, "content")
		if l, isList := asList(c); isList {
			kept := []any{}
			for _, b := range l {
				if ok(b) {
					kept = append(kept, b)
				}
			}
			if len(kept) == 0 {
				continue
			}
			if len(kept) != len(l) {
				m = with(m.(Obj), "content", kept)
			}
		} else if !truthy(c) {
			continue
		}
		out = append(out, m)
	}
	return out
}

func onlyResults(m any) bool {
	c, ok := asList(get(m, "content"))
	if !ok || !isStr(get(m, "role"), "user") || len(c) == 0 {
		return false
	}
	for _, b := range c {
		if !blockIs(b, "tool_result") {
			return false
		}
	}
	return true
}

// JoinedResults joins consecutive user messages made only of tool results into one.
func (Provider) JoinedResults(messages []any) []any {
	out := []any{}
	for _, m := range messages {
		if len(out) > 0 && onlyResults(m) && onlyResults(out[len(out)-1]) {
			prev := out[len(out)-1].(Obj)
			joined := append(append([]any(nil), get(prev, "content").([]any)...), get(m, "content").([]any)...)
			out[len(out)-1] = with(prev, "content", joined)
		} else {
			out = append(out, m)
		}
	}
	return out
}

// Tools are the tool specs in the Messages API format.
func (Provider) Tools(specs []any) []any {
	out := make([]any, 0, len(specs))
	for _, t := range specs {
		out = append(out, jsonx.Obj("name", get(t, "name"), "description", get(t, "description"),
			"input_schema", get(t, "parameters"), "eager_input_streaming", true))
	}
	return out
}

// ValidImageSource checks the source schema, not the payload.
func (Provider) ValidImageSource(source any) bool {
	if _, ok := asObj(source); !ok {
		return false
	}
	if isStr(get(source, "type"), "url") {
		u, ok := get(source, "url").(string)
		return ok && u != ""
	}
	mt, _ := get(source, "media_type").(string)
	d, dok := get(source, "data").(string)
	return isStr(get(source, "type"), "base64") &&
		(mt == "image/png" || mt == "image/jpeg" || mt == "image/gif" || mt == "image/webp") && dok && d != ""
}

func expandUser(p string) string {
	if !strings.HasPrefix(p, "~") {
		return p
	}
	i := strings.Index(p, "/")
	if i < 0 {
		i = len(p)
	}
	name := p[1:i]
	var home string
	if name == "" {
		home = os.Getenv("HOME")
		if home == "" {
			if u, err := user.Current(); err == nil {
				home = u.HomeDir
			}
		}
	} else if u, err := user.Lookup(name); err == nil {
		home = u.HomeDir
	}
	if home == "" {
		return p
	}
	return strings.TrimRight(home, "/") + p[i:]
}

// MaterializeImages resolves local image blocks only on the wire, so a bad attachment cannot poison later turns.
func (p Provider) MaterializeImages(items []any, workdir string) []any {
	image := func(block Obj) Obj {
		if p.ValidImageSource(get(block, "source")) {
			return block
		}
		var cache []any
		if has(block, "cache_control") {
			cache = []any{"cache_control", get(block, "cache_control")}
		}
		unavailable := func(reason string) Obj {
			o := jsonx.Obj("type", "text", "text", "[harness] image not sent: "+reason)
			for i := 0; i+1 < len(cache); i += 2 {
				o.Set(cache[i].(string), cache[i+1])
			}
			return o
		}
		raw, _ := get(block, "path").(string)
		if raw == "" {
			return unavailable("missing or invalid source and no local image path.")
		}
		if strings.Contains(raw, "\x00") {
			return unavailable("local image path contains a NUL byte.")
		}
		path := expandUser(raw)
		if !strings.HasPrefix(path, "/") {
			path = filepath.Join(workdir, path)
		}
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() {
			return unavailable(pyRepr(raw) + " does not exist or is not a regular file.")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return unavailable("could not read " + pyRepr(raw) + ": " + osErrText(err))
		}
		head := data
		if len(head) > 12 {
			head = head[:12]
		}
		mime := ImageMime(head)
		if mime == "" {
			return unavailable(pyRepr(raw) + " is not a supported PNG, JPEG, GIF or WEBP image.")
		}
		o := jsonx.Obj("type", "image", "source", jsonx.Obj("type", "base64", "media_type", mime,
			"data", base64.StdEncoding.EncodeToString(data)))
		for i := 0; i+1 < len(cache); i += 2 {
			o.Set(cache[i].(string), cache[i+1])
		}
		return o
	}
	var content func(blocks []any) []any
	content = func(blocks []any) []any {
		out := make([]any, 0, len(blocks))
		for _, b := range blocks {
			switch {
			case blockIs(b, "image"):
				out = append(out, image(b.(Obj)))
			case blockIs(b, "tool_result"):
				if c, ok := asList(get(b, "content")); ok {
					out = append(out, with(b.(Obj), "content", content(c)))
				} else {
					out = append(out, b)
				}
			default:
				out = append(out, b)
			}
		}
		return out
	}
	out := make([]any, 0, len(items))
	for _, m := range items {
		if c, ok := asList(get(m, "content")); ok {
			out = append(out, with(m.(Obj), "content", content(c)))
		} else {
			out = append(out, m)
		}
	}
	return out
}

func osErrText(err error) string {
	if pe, ok := err.(*os.PathError); ok {
		return pe.Err.Error()
	}
	return err.Error()
}

var vertexRe = regexp.MustCompile(`^(https?://[^/]+/v1)/projects/([^/]+)/locations/([^/]+)/?\z`)

// Params is the request, in Python's key order (the wire order is the SDK's, see wireBody).
func (p Provider) Params(a Agent) Obj {
	cfg := a.Cfg()
	model := get(cfg, "model")
	old := noAdaptive(model)
	maxTokens := int64(MaxTokens)
	if old {
		maxTokens = 64000
	}
	if v := get(cfg, "max_output_tokens"); truthy(v) {
		maxTokens, _ = toInt(v)
	}
	workdir := "/app"
	if v := get(cfg, "workdir"); truthy(v) {
		workdir = pyStr(v)
	}
	messages := p.JoinedResults(p.Sendable(a.Items()))
	// Messages requires a user opening. After an edit, only a fixed transport
	// marker may fill this position; all editor prose stays assistant-side.
	if truthy(get(cfg, "manager")) && len(messages) > 0 && !isStr(get(messages[0], "role"), "user") {
		messages = append([]any{p.Note("[harness] Earlier context omitted.")}, messages...)
	}
	if _, managed := cfg.Get("manager"); !managed {
		messages = p.MaterializeImages(messages, workdir)
	}
	modelName := pyStr(model)
	system := TakesSystem(modelName)
	fixed := make([]any, len(messages))
	for i, m := range messages {
		if isStr(get(m, "role"), "system") && !(system && (i+1 == len(messages) || isStr(get(messages[i+1], "role"), "assistant"))) {
			fixed[i] = with(m.(Obj), "role", "user")
		} else {
			fixed[i] = m
		}
	}
	params := jsonx.Obj("model", Deployment(model, get(cfg, "accounts")), "max_tokens", maxTokens, "system", a.Prompt(),
		"messages", fixed, "tools", p.Tools(a.Tools()), "cache_control", jsonx.Obj("type", "ephemeral"))
	effort := "medium"
	if v := get(cfg, "reasoning_effort"); truthy(v) {
		effort = pyStr(v)
	}
	if !old && (effort == "none" || effort == "off") {
		params.Set("thinking", jsonx.Obj("type", "disabled"))
	} else if !old {
		thinking := jsonx.Obj("type", "adaptive")
		if truthy(get(cfg, "reasoning_summary")) {
			thinking.Set("display", "summarized")
		}
		params.Set("thinking", thinking)
		params.Set("output_config", jsonx.Obj("effort", effort))
	}
	if !truthy(getOr(cfg, "parallel_tool_calls", true)) {
		params.Set("tool_choice", jsonx.Obj("type", "auto", "disable_parallel_tool_use", true))
	}
	return params
}
