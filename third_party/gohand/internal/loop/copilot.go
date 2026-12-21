package loop

import (
	"io"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/providers/copilot"
)

// copilotProvider is providers.Copilot(Chat): Chat-shaped editable history, inference through the Copilot bridge.
type copilotProvider struct {
	chatProvider
	p copilot.Provider
}

func (*copilotProvider) Name() string      { return COPILOT }
func (*copilotProvider) APIBase() string   { return copilot.APIBase }
func (*copilotProvider) APIKeyEnv() string { return copilot.APIKeyEnv }
func (c *copilotProvider) Close()          { c.p.Close() }
func (c *copilotProvider) Send(v *view, token, kind string) (*jsonx.Object, error) {
	return c.p.Send(copilotAgent{v}, token, kind)
}

type copilotAgent struct{ v *view }

func (a copilotAgent) Cfg() *jsonx.Object { return a.v.cfg() }
func (a copilotAgent) Items() []any       { return a.v.items() }
func (a copilotAgent) Prompt() string     { return a.v.prompt() }
func (a copilotAgent) Tools() []any       { return a.v.tools() }
func (a copilotAgent) Sending(body *jsonx.Object, key string) {
	a.v.a.sending(body, key, nil)
}
func (a copilotAgent) OnStream(kind string, data *jsonx.Object) error {
	return a.v.a.onStream(kind, data)
}
func (a copilotAgent) CheckCancel() error        { return a.v.a.checkCancel() }
func (a copilotAgent) SetResp(c io.Closer)       { a.v.a.setResp(c) }
func (a copilotAgent) SetLastTransport(s string) { a.v.a.lastTransport = s }
func (a copilotAgent) ResponseStarted()          { a.v.a.responseStarted = true }
