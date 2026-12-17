package copilot

import (
	"errors"
	"io"
	"math"
	"strings"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/providers/common"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
)

// Provider constants of providers.Copilot (it inherits Chat's message shapes; see internal/loop).
const (
	APIBase   = "https://api.githubcopilot.com"
	APIKeyEnv = "COPILOT_GITHUB_TOKEN"
)

// Agent is what Copilot.send reads and calls on the agent.
type Agent interface {
	Cfg() *jsonx.Object
	Items() []any
	Prompt() string
	Tools() []any
	Sending(body *jsonx.Object, key string)
	OnStream(kind string, data *jsonx.Object) error
	CheckCancel() error
	SetResp(c io.Closer)
	SetLastTransport(s string)
	ResponseStarted()
}

// Provider is providers.Copilot's state: the bridge, created on first send.
type Provider struct{ bridge *Bridge }

// Close is Copilot.close.
func (p *Provider) Close() {
	if p.bridge != nil {
		p.bridge.Close()
	}
}

func cfgGet(cfg *jsonx.Object, k string) any {
	if cfg == nil {
		return nil
	}
	v, _ := cfg.Get(k)
	return v
}

// responseTimeout is providers.response_timeout.
func responseTimeout(cfg *jsonx.Object) float64 {
	ms := 300000.0
	if v := cfgGet(cfg, "stream_idle_timeout_ms"); v != nil {
		if f, err := pyx.Float(v); err == nil {
			ms = f
		}
	}
	return math.Max(0.001, ms/1000)
}

// Send is Copilot.send: one call through the bridge, streaming events to the agent.
func (p *Provider) Send(agent Agent, token, kind string) (*jsonx.Object, error) {
	cfg := agent.Cfg()
	base := APIBase
	if v := cfgGet(cfg, "api_base"); pyx.Truthy(v) {
		s, _ := v.(string)
		base = s
	}
	auth := cfgGet(cfg, "auth")
	if pyx.Truthy(cfgGet(cfg, "gateway")) || strings.TrimRight(base, "/") != APIBase ||
		!(auth == nil || auth == "auto") || pyx.Truthy(cfgGet(cfg, "request_extra")) ||
		pyx.Truthy(cfgGet(cfg, "max_output_tokens")) {
		return nil, &common.HTTPStatusError{Status: 400, Body: "Copilot uses the official SDK sign-in; custom endpoints, " +
			"authentication modes, request_extra and max_output_tokens are not supported."}
	}
	if p.bridge == nil {
		p.bridge = NewBridge()
	}
	body := jsonx.Obj("model", cfgGet(cfg, "model"), "prompt", agent.Prompt(), "items", agent.Items(),
		"tools", agent.Tools(), "effort", cfgGet(cfg, "reasoning_effort"))
	agent.Sending(body, "items")
	agent.SetLastTransport("copilot-sdk")
	agent.SetResp(closer{p.bridge})
	defer agent.SetResp(nil)
	notify := func(m *jsonx.Object) error {
		if ev, _ := m.Get("event"); pyx.Truthy(ev) {
			agent.ResponseStarted()
			d, _ := m.Get("data")
			data, _ := d.(*jsonx.Object)
			if !pyx.Truthy(d) || data == nil {
				data = jsonx.NewObject()
			}
			return agent.OnStream(pyx.Str(ev), data)
		}
		return nil
	}
	res, err := p.bridge.Request("call", body, responseTimeout(cfg), notify, agent.CheckCancel)
	if err != nil {
		var ce *Error
		if errors.As(err, &ce) {
			if cerr := agent.CheckCancel(); cerr != nil {
				return nil, cerr
			}
			return nil, &common.HTTPStatusError{Status: ce.Status, Body: ce.Msg}
		}
		return nil, err
	}
	out, _ := res.(*jsonx.Object)
	if out == nil {
		return nil, &common.HTTPStatusError{Status: 400, Body: "The Copilot adapter sent an invalid response."}
	}
	return out, nil
}

// closer lets the agent's cancel cut the open response: Python stores the bridge in agent._resp and cancel() calls
// its close().
type closer struct{ b *Bridge }

func (c closer) Close() error { c.b.Close(); return nil }
