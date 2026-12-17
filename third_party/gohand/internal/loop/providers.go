package loop

import (
	"io"
	"os"
	"strings"

	"github.com/SARTHAK2511/GoHand/internal/auth"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/providers/anthropic"
	"github.com/SARTHAK2511/GoHand/internal/providers/chat"
	"github.com/SARTHAK2511/GoHand/internal/providers/common"
	"github.com/SARTHAK2511/GoHand/internal/providers/responses"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
)

const (
	RESPONSES = common.RESPONSES
	CHAT      = common.CHAT
	ANTHROPIC = common.ANTHROPIC
	COPILOT   = common.COPILOT
)

// FormatNames is FORMAT_NAMES.
var FormatNames = map[string]string{RESPONSES: "OpenAI Responses", ANTHROPIC: "Anthropic Messages", CHAT: "Chat Completions"}

// Call is one tool call of a digested response (the dict digest() returns).
type Call struct {
	ID, Name, Arguments, Invalid any
}

// Provider is what the loop needs from a provider; each adapter wraps one of the provider packages, whose own
// Agent interfaces differ.
type Provider interface {
	Name() string
	ImagePart() string
	APIBase() string
	APIKeyEnv() string
	User(parts []any) any
	AddNote(a *Agent, text string)
	ToolResult(callID any, output string) any
	PairCalls(items *[]any, text string) int
	Digest(resp *jsonx.Object, keepReasoning bool) ([]any, []Call, string)
	OpenCalls(items []any) []any
	StripImages(items []any) int
	StripReasoning(items *[]any) int
	Send(v *view, token, kind string) (*jsonx.Object, error)
	ToResponses(items []any) []any
	Close()
}

// GetProvider is providers.get(name).
func GetProvider(name any) (Provider, error) {
	n := RESPONSES
	if truthy(name) {
		s, ok := name.(string)
		if !ok {
			return nil, &ValueError{"unknown provider " + pyx.Repr(name) + "; choose one of openai-responses, openai-chat, anthropic, copilot"}
		}
		n = s
	}
	switch n {
	case RESPONSES:
		return respProvider{}, nil
	case CHAT:
		return chatProvider{}, nil
	case ANTHROPIC:
		return anthProvider{}, nil
	case COPILOT:
		return &copilotProvider{}, nil
	}
	return nil, &ValueError{"unknown provider " + pyx.Repr(n) + "; choose one of openai-responses, openai-chat, anthropic, copilot"}
}

// KeyEnv is key_env(cfg, provider).
func KeyEnv(cfg *jsonx.Object, p Provider) string {
	if named := get(cfg, "api_key_env"); truthy(named) {
		return str(named)
	}
	own := strings.TrimRight(p.APIBase(), "/")
	if own == "" {
		return ""
	}
	cur := own
	if b := get(cfg, "api_base"); truthy(b) {
		cur = str(b)
	}
	if strings.TrimRight(cur, "/") == own {
		return p.APIKeyEnv()
	}
	return ""
}

// APIKey is api_key(env_name): the environment, else the key saved with `freehand login <provider>`.
func APIKey(env string) string {
	if env == "" {
		return ""
	}
	if v := os.Getenv(env); v != "" {
		return v
	}
	return auth.StoredAPIKey(env)
}

func toCalls[T any](in []T, f func(T) Call) []Call {
	out := make([]Call, len(in))
	for i, c := range in {
		out[i] = f(c)
	}
	return out
}

func objCall(c *jsonx.Object) Call {
	inv, _ := c.Get("invalid")
	return Call{get(c, "call_id"), get(c, "name"), get(c, "arguments"), inv}
}

// ---- Responses -------------------------------------------------------------------------------------------------- //

type respProvider struct{ r responses.Responses }

func (respProvider) Name() string      { return RESPONSES }
func (respProvider) ImagePart() string { return responses.ImagePart }
func (respProvider) APIBase() string   { return responses.APIBase }
func (respProvider) APIKeyEnv() string { return responses.APIKeyEnv }
func (p respProvider) User(parts []any) any {
	return p.r.User(parts)
}
func (p respProvider) AddNote(a *Agent, text string) { a.items = append(a.items, p.r.Note(text)) }
func (p respProvider) ToolResult(id any, out string) any {
	return p.r.ToolResult(id, out)
}
func (p respProvider) PairCalls(items *[]any, text string) int { return p.r.PairCalls(items, text) }
func (p respProvider) Digest(resp *jsonx.Object, keep bool) ([]any, []Call, string) {
	kept, calls, text := p.r.Digest(resp, keep)
	return kept, toCalls(calls, func(c any) Call { return objCall(c.(*jsonx.Object)) }), text
}
func (p respProvider) OpenCalls(items []any) []any     { return p.r.OpenCalls(items) }
func (p respProvider) StripImages(items []any) int     { return p.r.StripImages(items) }
func (p respProvider) StripReasoning(items *[]any) int { return p.r.StripReasoning(items) }
func (p respProvider) ToResponses(items []any) []any   { return items }
func (respProvider) Close()                            {}
func (p respProvider) Send(v *view, token, kind string) (*jsonx.Object, error) {
	return p.r.Send(respAgent{v}, token, kind)
}

type respAgent struct{ v *view }

func (a respAgent) Cfg() *jsonx.Object { return a.v.cfg() }
func (a respAgent) Items() []any       { return a.v.items() }
func (a respAgent) AppendItem(it any)  { a.v.a.items = append(a.v.a.items, it) }
func (a respAgent) Prompt() string     { return a.v.prompt() }
func (a respAgent) Tools() any         { return a.v.tools() }
func (a respAgent) SessionID() string  { return str(get(a.v.a.meta, "session_id")) }
func (a respAgent) UserAgent() string {
	if a.v.a.host != nil && a.v.a.host.ChatGPT != nil {
		return "Manager/1.0 (GoHand)"
	}
	return UserAgent
}
func (a respAgent) Steerable() bool    { return a.v.a.Steerable }
func (a respAgent) WSOff() bool        { return a.v.a.wsOff }
func (a respAgent) Cancelled() bool    { return a.v.a.isCancelled() }
func (a respAgent) CheckCancel() error { return a.v.a.checkCancel() }
func (a respAgent) Sending(body *jsonx.Object, field string) {
	a.v.a.sending(body, field, nil)
}
func (a respAgent) FallbackHTTP(msg string)           { a.v.a.fallbackHTTP(msg) }
func (a respAgent) SetAbort(f func())                 { a.v.a.setAbort(f) }
func (a respAgent) SetLastTransport(s string)         { a.v.a.lastTransport = s }
func (a respAgent) SetResponseStarted(b bool)         { a.v.a.responseStarted = b }
func (a respAgent) SetResp(c io.Closer)               { a.v.a.setResp(c) }
func (a respAgent) SetSteer(f func(text string) bool) { a.v.a.setSteer(f) }
func (a respAgent) OnStream(kind string, d *jsonx.Object) {
	_ = a.v.a.onStream(kind, d)
}
func (a respAgent) Account(resp *jsonx.Object) { a.v.a.account(resp) }

// ---- Chat --------------------------------------------------------------------------------------------------------- //

type chatProvider struct{ c chat.Chat }

func (chatProvider) Name() string      { return CHAT }
func (chatProvider) ImagePart() string { return chat.ImagePart }
func (chatProvider) APIBase() string   { return chat.APIBase }
func (chatProvider) APIKeyEnv() string { return chat.APIKeyEnv }
func (p chatProvider) User(parts []any) any {
	return p.c.User(parts)
}
func (p chatProvider) AddNote(a *Agent, text string) { a.items = append(a.items, p.c.Note(text)) }
func (p chatProvider) ToolResult(id any, out string) any {
	return p.c.ToolResult(id, out)
}
func (p chatProvider) PairCalls(items *[]any, text string) int {
	out, n := p.c.PairCalls(*items, text)
	*items = out
	return n
}
func (p chatProvider) Digest(resp *jsonx.Object, keep bool) ([]any, []Call, string) {
	kept, calls, text := p.c.Digest(resp, keep)
	return kept, toCalls(calls, objCall), text
}
func (p chatProvider) OpenCalls(items []any) []any     { return p.c.OpenCalls(items) }
func (p chatProvider) StripImages(items []any) int     { return p.c.StripImages(items) }
func (p chatProvider) StripReasoning(items *[]any) int { return p.c.StripReasoning(*items) }
func (p chatProvider) ToResponses(items []any) []any   { return chat.ChatToResponses(items) }
func (chatProvider) Close()                            {}
func (p chatProvider) Send(v *view, token, kind string) (*jsonx.Object, error) {
	return p.c.Send(chatAgent{v}, token)
}

type chatAgent struct{ v *view }

func (a chatAgent) Cfg() *jsonx.Object        { return a.v.cfg() }
func (a chatAgent) Items() []any              { return a.v.items() }
func (a chatAgent) Prompt() string            { return a.v.prompt() }
func (a chatAgent) Tools() []any              { return a.v.tools() }
func (a chatAgent) SessionID() string         { return str(get(a.v.a.meta, "session_id")) }
func (a chatAgent) UserAgent() string         { return UserAgent }
func (a chatAgent) NoStreamOptions() bool     { return a.v.a.noStreamOptions }
func (a chatAgent) SetNoStreamOptions(b bool) { a.v.a.noStreamOptions = b }
func (a chatAgent) Sending(body *jsonx.Object, key string) {
	a.v.a.sending(body, key, nil)
}
func (a chatAgent) OnStream(kind string, data *jsonx.Object) error { return a.v.a.onStream(kind, data) }
func (a chatAgent) CheckCancel() error                             { return a.v.a.checkCancel() }
func (a chatAgent) SetAbort(fn func())                             { a.v.a.setAbort(fn) }
func (a chatAgent) ResponseStarted()                               { a.v.a.responseStarted = true }

// ---- Anthropic ---------------------------------------------------------------------------------------------------- //

type anthProvider struct{ p anthropic.Provider }

func (anthProvider) Name() string      { return ANTHROPIC }
func (anthProvider) ImagePart() string { return anthropic.ImagePart }
func (anthProvider) APIBase() string   { return anthropic.APIBase }
func (anthProvider) APIKeyEnv() string { return anthropic.APIKeyEnv }
func (p anthProvider) User(parts []any) any {
	return p.p.User(parts)
}
func (p anthProvider) AddNote(a *Agent, text string) {
	p.p.AddNote(str(get(a.cfg, "model")), &a.items, text)
}
func (p anthProvider) ToolResult(id any, out string) any {
	s, ok := id.(string)
	if !ok {
		s = str(id)
	}
	return p.p.ToolResult(s, out)
}
func (p anthProvider) PairCalls(items *[]any, text string) int { return p.p.PairCalls(items, text) }
func (p anthProvider) Digest(resp *jsonx.Object, keep bool) ([]any, []Call, string) {
	kept, calls, text := p.p.Digest(resp, keep)
	return kept, toCalls(calls, func(c anthropic.Call) Call {
		var inv any
		if c.Invalid != nil {
			inv = *c.Invalid
		}
		return Call{c.CallID, c.Name, c.Arguments, inv}
	}), text
}
func (p anthProvider) OpenCalls(items []any) []any     { return p.p.OpenCalls(items) }
func (p anthProvider) StripImages(items []any) int     { return p.p.StripImages(items) }
func (p anthProvider) StripReasoning(items *[]any) int { return p.p.StripReasoning(*items) }
func (p anthProvider) ToResponses(items []any) []any   { return AnthropicToResponses(items) }
func (anthProvider) Close()                            {}
func (p anthProvider) Send(v *view, token, kind string) (*jsonx.Object, error) {
	return p.p.Send(anthAgent{v}, token, kind)
}

type anthAgent struct{ v *view }

func (a anthAgent) Cfg() *jsonx.Object { return a.v.cfg() }
func (a anthAgent) Items() []any       { return a.v.items() }
func (a anthAgent) Prompt() string     { return a.v.prompt() }
func (a anthAgent) Tools() []any       { return a.v.tools() }
func (a anthAgent) RequestEnds() []int { return a.v.requestEnds() }
func (a anthAgent) SetRequestEnds(e []int) {
	a.v.setRequestEnds(e)
}
func (a anthAgent) Sending(body *jsonx.Object, key string, points []int) {
	a.v.a.sending(body, key, points)
}
func (a anthAgent) OnStream(kind string, data *jsonx.Object) { _ = a.v.a.onStream(kind, data) }
func (a anthAgent) CheckCancel() error                       { return a.v.a.checkCancel() }
func (a anthAgent) SetAbort(fn func())                       { a.v.a.setAbort(fn) }
func (a anthAgent) ResponseStarted()                         { a.v.a.responseStarted = true }
